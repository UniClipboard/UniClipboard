import SwiftUI

@MainActor
final class ShareModel: ObservableObject {
  enum Phase { case picking, sending, stopping, finished, opening, closing }
  enum Problem { case unreadable, limit, uninitialized, busy, unavailable, trustChanged }

  @Published private(set) var phase = Phase.picking {
    didSet { setLocked?(locked) }
  }
  @Published private(set) var devices = [ShareDevice]()
  @Published private(set) var selection = Set<String>()
  @Published private(set) var preparingDevices = true
  @Published private(set) var problem: Problem?
  @Published private(set) var items = [ShareItem]()
  @Published private(set) var openFailed = false
  @Published private(set) var results = [String: [String: ShareDelivery]]()
  private var history = [String: String]()
  private var draft: ShareDraft?
  private var staging: Task<Void, Never>?
  private var watching: Task<Void, Never>?
  private var work: Task<Void, Never>?
  private var engine = ShareEngine()
  // If Close throws, this process must not forget the previous profile owner.
  private static var unreleased: ShareEngine?
  var setLocked: ((Bool) -> Void)?
  var openHost: (() async -> Bool)?
  var finish: ((Bool) -> Void)?

  var locked: Bool { [.sending, .stopping, .opening, .closing].contains(phase) }
  var ready: Bool { !selection.isEmpty && !preparingDevices && problem == nil && draft != nil }
  var canRetryStart: Bool { phase == .picking && (problem == .busy || problem == .unavailable) }
  var canRetrySend: Bool { phase == .finished && results.values.contains { $0.values.contains(where: \.retryable) } }
  var received: Int { results.values.reduce(0) { $0 + $1.values.filter { $0 == .received }.count } }
  var total: Int { items.count * selection.count }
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
    watching = Task {
      do {
        guard Self.unreleased == nil else { throw ExtensionEngine.Failure.busy }
        let updates = try await engine.start()
        for await _ in updates {
          guard phase == .picking else { continue }
          let list = try await engine.devices()
          guard !Task.isCancelled, phase == .picking else { continue }
          refresh(list)
          preparingDevices = false
        }
      } catch {
        guard phase == .picking else { return }
        await releaseEngine()
        guard !Task.isCancelled, phase == .picking else { return }
        preparingDevices = false
        guard problem != .limit && problem != .unreadable else { return }
        switch error {
        case ExtensionEngine.Failure.notInitialized: problem = .uninitialized
        case ExtensionEngine.Failure.busy: problem = .busy
        default: problem = .unavailable
        }
      }
    }
  }

  private func refresh(_ list: [ShareDevice]) {
    if !selection.isSubset(of: Set(list.map(\.id))) {
      selection.removeAll()
      problem = .trustChanged
    }
    let old = devices.map(\.id)
    devices = old.compactMap { id in list.first { $0.id == id } } + list.filter { !old.contains($0.id) }
  }

  func toggle(_ device: ShareDevice) {
    guard phase == .picking, !preparingDevices, devices.contains(device) else { return }
    if problem == .trustChanged { problem = nil }
    if !selection.insert(device.id).inserted { selection.remove(device.id) }
  }

  func send() {
    guard (phase == .picking && ready) || canRetrySend else { return }
    let retry = phase == .finished
    let tasks = items.compactMap { item -> (ShareItem, Set<String>)? in
      let targets = selection.filter { !retry || results[item.id]?[$0]?.retryable == true }
      return targets.isEmpty ? nil : (item, targets)
    }
    guard !tasks.isEmpty else { return }
    openFailed = false
    phase = .sending
    work = Task {
      for (item, targets) in tasks {
        guard !Task.isCancelled else { break }
        do {
          try await engine.validate(targets)
          mark(item, targets, .preparing)
          if history[item.id] == nil {
            history[item.id] = try await engine.commit(item)
          }
          try Task.checkCancellation()
          guard let saved = history[item.id] else { throw ShareEngine.Failure.notSaved }
          mark(item, targets, .queued)
          try await engine.send(history: saved, to: targets) { [weak self] update in
            self?.results[item.id, default: [:]].merge(update) { _, new in new }
          }
        } catch is CancellationError {
          mark(item, targets, .stopped)
          break
        } catch ShareEngine.Failure.notRetained {
          mark(item, targets, .notSaved)
          break
        } catch ShareEngine.Failure.notSaved {
          mark(item, targets, .notSaved)
          break
        } catch {
          if history.isEmpty && !retry {
            selection.removeAll()
            results.removeAll()
            if let list = try? await engine.devices() { refresh(list) }
            guard !Task.isCancelled else { break }
            problem = .trustChanged
            phase = .picking
            return
          }
          mark(item, targets, .unavailable)
        }
      }
      for (item, targets) in tasks {
        for id in targets where results[item.id]?[id] == nil { mark(item, [id], .stopped) }
      }
      if phase != .closing { phase = .finished }
    }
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
    phase = .opening
    openFailed = false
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
      if Self.unreleased == nil { engine = ShareEngine() }
      if previous == .finished && canRetrySend && Self.unreleased == nil {
        do { _ = try await engine.start() }
        catch { await releaseEngine() }
        guard phase == .opening else { return }
      }
      phase = previous
      if previous == .picking && problem != .unreadable && problem != .limit {
        connect()
      }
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
