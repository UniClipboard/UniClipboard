import SwiftUI

@MainActor
final class ShareModel: ObservableObject {
  enum Phase { case picking, sending, stopping, finished, opening, closing }
  enum Problem { case unreadable, limit, uninitialized, busy, unavailable, trustChanged }

  @Published private(set) var phase = Phase.picking {
    didSet { setLocked?(locked) }
  }
  @Published private(set) var devices = [ExtensionDevice]()
  @Published private(set) var selection = Set<String>()
  @Published private(set) var preparingDevices = true
  @Published private(set) var problem: Problem?
  @Published private(set) var items = [ShareItem]()
  @Published private(set) var openFailed = false
  @Published private(set) var results = [String: [String: ShareDelivery]]()
  private var history = [String: String]()
  private var draft: ShareDraft?
  private var staging: Task<Void, Never>?
  private var startup: Task<AsyncStream<Void>?, Never>?
  private var watching: Task<Void, Never>?
  private var work: Task<Void, Never>?
  private var engine = ShareEngine()
  private var needsRestart = false
  // If Close throws, this process must not forget the previous profile owner.
  private static var unreleased: ShareEngine?
  var setLocked: ((Bool) -> Void)?
  var openHost: (() async -> Bool)?
  var finish: ((Bool) -> Void)?

  var locked: Bool { [.sending, .stopping, .opening, .closing].contains(phase) }
  var ready: Bool { !selection.isEmpty && !preparingDevices && problem == nil }
  var canRetryStart: Bool { phase == .picking && (problem == .busy || problem == .unavailable) }
  var canRetrySend: Bool { phase == .finished && results.values.contains { $0.values.contains(where: \.retryable) } }
  var received: Int { results.values.reduce(0) { $0 + $1.values.filter { $0 == .received }.count } }
  var total: Int { items.count * selection.count }
  var connecting: Bool { results.values.contains { $0.values.contains(.connecting) } }
  var confirming: Bool { results.values.contains { $0.values.contains(.confirming) } }

  func prepare(_ providers: [NSItemProvider]) {
    guard staging == nil else { return }
    staging = Task {
      do {
        let loaded = try await Self.stage(providers)
        try Task.checkCancellation()
        draft = loaded
        items = loaded.items
      } catch {
        guard !Task.isCancelled else { return }
        problem = (error as? CocoaError)?.code == .fileWriteOutOfSpace ? .limit : .unreadable
      }
    }
    connect()
  }

  private nonisolated static func stage(_ providers: [NSItemProvider]) async throws -> ShareDraft {
    let draft = try ShareDraft()
    // Serialize both marker writes with dismissal, without waiting for providers.
    try await MainActor.run {
      try Task.checkCancellation()
      try recordMobileShareVersion(UIPasteboard.general.changeCount)
    }
    try await draft.stage(providers)
    return draft
  }

  func connect() {
    guard phase == .picking else { return }
    preparingDevices = true
    problem = nil
    let startup = Task<AsyncStream<Void>?, Never> { [self] in
      do {
        guard Self.unreleased == nil else { throw ExtensionEngine.Failure.busy }
        return try await engine.start { [weak self] list in
          guard let self, self.phase == .picking else { return }
          self.refresh(list)
          self.preparingDevices = false
        }
      } catch {
        guard !Task.isCancelled else { return nil }
        await connectionFailed(error)
        return nil
      }
    }
    self.startup = startup
    watching = Task {
      await watchChanges(from: startup)
    }
  }

  private func watchChanges(from startup: Task<AsyncStream<Void>?, Never>) async {
    guard let updates = await startup.value else { return }
    for await _ in updates {
      guard phase == .picking else { continue }
      do {
        let list = try await engine.devices()
        guard !Task.isCancelled, phase == .picking else { continue }
        refresh(list)
        preparingDevices = false
      } catch {
        guard phase == .picking else { continue }
        await connectionFailed(error)
        return
      }
    }
  }

  private func connectionFailed(_ error: Error) async {
    preparingDevices = true
    devices.removeAll()
    await releaseEngine()
    guard !Task.isCancelled, phase != .closing, phase != .opening else { return }
    preparingDevices = false
    phase = .picking
    guard problem != .limit && problem != .unreadable else { return }
    switch error {
    case ExtensionEngine.Failure.notInitialized: problem = .uninitialized
    case ExtensionEngine.Failure.busy: problem = .busy
    default: problem = .unavailable
    }
  }

  private func refresh(_ list: [ExtensionDevice]) {
    if !selection.isSubset(of: Set(list.map(\.id))) {
      selection.removeAll()
      problem = .trustChanged
    }
    let old = devices.map(\.id)
    devices = old.compactMap { id in list.first { $0.id == id } } + list.filter { !old.contains($0.id) }
  }

  func toggle(_ device: ExtensionDevice) {
    guard phase == .picking, !preparingDevices, devices.contains(where: { $0.id == device.id }) else { return }
    if problem == .trustChanged { problem = nil }
    if !selection.insert(device.id).inserted { selection.remove(device.id) }
  }

  private func prepareSend(retry: Bool) async -> Bool {
    if retry {
      if needsRestart { await restartForRetry() }
      guard phase != .closing else { return false }
      guard !needsRestart, !Task.isCancelled else { phase = .finished; return false }
    } else {
      guard await startup?.value != nil else { return false }
      await staging?.value
      guard phase != .closing else { return false }
      guard draft != nil, !Task.isCancelled else { phase = .picking; return false }
    }
    return true
  }

  func send() {
    guard (phase == .picking && ready) || canRetrySend else { return }
    let retry = phase == .finished
    openFailed = false
    phase = .sending
    work = Task {
      guard await prepareSend(retry: retry) else { return }
      let tasks = items.compactMap { item -> (ShareItem, Set<String>)? in
        let targets = selection.filter { !retry || results[item.id]?[$0]?.retryable == true }
        return targets.isEmpty ? nil : (item, targets)
      }
      let recipients = Set(tasks.flatMap { $0.1 })
      guard !recipients.isEmpty else { phase = .finished; return }
      guard await validate(recipients) else { return }
      for (item, targets) in tasks { mark(item, targets, .preparing) }
      await sendItems(tasks, recipients: recipients)
      for (item, targets) in tasks {
        for id in targets where results[item.id]?[id]?.active == true { mark(item, [id], .stopped) }
      }
      if phase != .closing { phase = .finished }
    }
  }
}

extension ShareModel {
  private typealias Job = (item: ShareItem, history: String)

  private func validate(_ recipients: Set<String>) async -> Bool {
    do {
      try await engine.validate(recipients)
    } catch {
      guard phase != .closing else { return false }
      selection.removeAll()
      results.removeAll()
      refresh((try? await engine.devices()) ?? [])
      guard phase != .closing else { return false }
      problem = .trustChanged
      phase = .picking
      return false
    }
    return true
  }

  private func sendItems(_ tasks: [(ShareItem, Set<String>)], recipients: Set<String>) async {
    // Commit each item once. A slow peer can only delay its own next item.
    await withTaskGroup(of: Void.self) { group in
      var queues = [String: AsyncStream<Job>.Continuation]()
      for device in recipients {
        let (jobs, queue) = AsyncStream<Job>.makeStream()
        queues[device] = queue
        group.addTask { [self] in
          var timedOut = false
          for await job in jobs {
            if Task.isCancelled { return }
            if timedOut {
              await mark(job.item, [device], .timedOut)
            } else {
              let result = await deliver(job.item, history: job.history, to: device)
              timedOut = result == .timedOut
            }
          }
        }
      }
      defer { for queue in queues.values { queue.finish() } }
      await enqueue(tasks, into: queues)
    }
  }

  private func enqueue(
    _ tasks: [(ShareItem, Set<String>)], into queues: [String: AsyncStream<Job>.Continuation]
  ) async {
    for (item, targets) in tasks {
      guard !Task.isCancelled else { break }
      do {
        if history[item.id] == nil {
          history[item.id] = try await engine.commit(item)
        }
        guard let saved = history[item.id] else { break }
        mark(item, targets, .queued)
        for device in targets { queues[device]?.yield((item, saved)) }
      } catch is CancellationError {
        break
      } catch {
        mark(item, targets, .notSaved)
        break
      }
    }
  }

  private func deliver(_ item: ShareItem, history: String, to device: String) async -> ShareDelivery {
    let result: ShareDelivery
    do {
      result = try await engine.send(history: history, to: device) { [weak self] state in
        self?.mark(item, [device], state)
      }
    } catch is CancellationError {
      result = .stopped
    } catch ExtensionSender.Failure.trustChanged {
      result = .blocked
    } catch {
      result = .unavailable
    }
    mark(item, [device], result)
    return result
  }

  private func mark(_ item: ShareItem, _ targets: Set<String>, _ delivery: ShareDelivery) {
    for id in targets { results[item.id, default: [:]][id] = delivery }
  }

  func deliveries(_ id: String) -> [ShareDelivery] {
    items.compactMap { results[$0.id]?[id] }
  }

  func stop() {
    guard phase == .sending else { return }
    phase = .stopping
    work?.cancel()
  }

  func openApp() {
    guard !locked, let openHost else { return }
    let previous = phase
    let restoreRetry = canRetrySend
    phase = .opening
    openFailed = false
    startup?.cancel()
    watching?.cancel()
    work = Task {
      // Release the shared profile before the app starts its own Engine.
      await watching?.value
      await releaseEngine()
      guard phase == .opening else { return }
      if await openHost() {
        close()
        return
      }
      guard phase == .opening else { return }
      openFailed = true
      // Cancelling the old device watcher terminates its event stream.
      if restoreRetry {
        needsRestart = true
        await restartForRetry()
        guard phase == .opening else { return }
      } else if Self.unreleased == nil {
        engine = ShareEngine()
      }
      phase = previous
      if previous == .picking && problem != .unreadable && problem != .limit {
        connect()
      }
    }
  }

  // Keep the completed batch intact if the profile is temporarily busy.
  // A later retry can reacquire it without committing or resending successes.
  private func restartForRetry() async {
    guard Self.unreleased == nil, !Task.isCancelled else { return }
    engine = ShareEngine()
    do {
      _ = try await engine.start()
      let trusted = try await engine.devices()
      try Task.checkCancellation()
      devices = devices.map { old in trusted.first { $0.id == old.id } ?? old }
      for id in selection.subtracting(trusted.map(\.id)) {
        for item in items where results[item.id]?[id]?.retryable == true {
          mark(item, [id], .blocked)
        }
      }
      needsRestart = false
    } catch {
      await releaseEngine()
    }
  }

  private func releaseEngine() async {
    do {
      try await engine.close()
      if Self.unreleased === engine { Self.unreleased = nil }
    } catch {
      Self.unreleased = engine
    }
  }

  func close() {
    guard phase != .closing else { return }
    let completed = !history.isEmpty || phase == .opening
    phase = .closing
    staging?.cancel()
    startup?.cancel()
    watching?.cancel()
    work?.cancel()
    Task {
      await work?.value
      await watching?.value
      await releaseEngine()
      draft = nil
      finish?(completed)
      finish = nil
    }
  }
}
