import Foundation
import SwiftUI
import UnicCore

// The existing picker and startup callbacks complete on the host queue.
struct HostReply {
  let result: CheckedContinuation<String, Error>
  init(_ result: CheckedContinuation<String, Error>) { self.result = result }
  func resolve(_ value: String) { result.resume(returning: value) }
  func reject(_ error: Error) { result.resume(throwing: error) }
}

enum NativeFailure: Error { case malformed, migration, clipboard, camera }

typealias Fields = [String: Any]

func object(_ json: String) throws -> Fields {
  guard let value = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? Fields
  else { throw NativeFailure.malformed }
  return value
}

func request(_ fields: Fields) throws -> String {
  String(bytes: try JSONSerialization.data(withJSONObject: fields), encoding: .utf8) ?? ""
}

func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
  let decoder = JSONDecoder()
  decoder.keyDecodingStrategy = .convertFromSnakeCase
  return try decoder.decode(type, from: Data(json.utf8))
}

@MainActor
final class AppState: ObservableObject {
  enum Stage { case loading, welcome, migration, main, unavailable }
  let host = EngineHost()
  let transfers = Transfers()
  private(set) lazy var previews = HistoryPreview.Cache(host)

  func invalidatePreviews() {
    previews = HistoryPreview.Cache(host)
  }

  var cloudRequest: UInt64 = 0
  @Published var cloudAccount: CloudAccount? {
    didSet { if oldValue != cloudAccount, relayQuota != nil { relayQuota = nil } }
  }
  @Published var relayQuota: RelayQuota?
  @Published var stage = Stage.loading
  @Published var source = SetupSource.none
  @Published var issue: String?
  @Published private(set) var active = false
  @Published private(set) var devices = [Peer]()
  @Published private(set) var connectionPolicy: ConnectionPolicy?
  @Published private(set) var name = ""
  @Published private(set) var runtime = ""
  @Published private(set) var localID = ""
  @Published private(set) var settings = Fields()
  @Published private(set) var capabilities = [String: String]()
  @Published private(set) var hintKind = "clipboardChanged"
  @Published private(set) var sync = [String: Bool]()
  @Published private(set) var telemetry = false
  @Published private(set) var historyVersion = 0
  @Published private(set) var pendingPhotos = [UUID]()
  private var committedPhotos = [UUID: String]()
  @Published var incoming: Clip?
  private var scanNeeded = true
  @Published var hint: Int?
  @Published var received = [Receipt]()
  @Published var capture = false
  @Published var apply = false
  private var applied = Set<String>()
  private var ready = false
  private var instance: String?
  private var revision: String?
  private(set) var generation = 0 {
    didSet {
      if !pendingPhotos.isEmpty { pendingPhotos.removeAll() }
      committedPhotos.removeAll()
    }
  }
  private var refreshTask: Task<Void, Never>?
  private var pendingRefresh = false
  private var booting = false

  init() {
    host.onEvent = { [weak self] name, body in
      Task { @MainActor in self?.event(name, body) }
    }
    UnicShortcutSyncCoordinator.shared.attach(host)
  }

  func activate() {
    // A visible iPad window can lose focus without entering the background.
    // Probe again on focus. The host deduplicates unchanged clipboard metadata.
    if active {
      if ready && stage == .main { host.probeClipboard() }
      return
    }
    active = true
    scanNeeded = true
    generation += 1
    UnicStartup.willEnterForeground()
    host.appBecameActive()
    if stage == .loading && !booting {
      Task { await boot() }
    } else if ready {
      UnicStartup.resumeFocusedHome()
      transfers.observe(self)
      scheduleRefresh()
    }
  }

  func suspend() {
    guard active else { return }
    connectionPolicy = nil
    active = false
    previews = HistoryPreview.Cache(host, keepingDecodedFrom: previews)
    generation += 1
    refreshTask?.cancel()
    refreshTask = nil
    UnicStartup.cancelOnBackground()
    host.appEnteredBackground()
  }

  // Admit pairing only after a clean source check.
  // Clipboard capture and automatic application wait for the main screen.
  func preparePairing() async throws {
    guard stage == .welcome, source == .none else { throw NativeFailure.migration }
    if !ready {
      try await host.start(capture: false)
      ready = true
    }
    scheduleRefresh()
  }

  func importBackup() async {
    guard stage == .main else { return }
    transfers.reset()
    invalidatePreviews()
    ready = false
    generation += 1
    refreshTask?.cancel()
    refreshTask = nil
    stage = .loading
    do {
      try await host.beginLaterMigration()
      source = try await host.setupState().source
      stage = .migration
    } catch { stage = .unavailable }
  }

  func enterHistory() async {
    guard stage == .migration else { return }
    stage = .loading
    do {
      try await host.completeSetup()
      await boot()
    } catch { stage = .unavailable }
  }

  func boot(consent: Bool? = nil) async {
    guard !booting else { return }
    booting = true
    defer { booting = false }
    stage = .loading
    do {
      try await restorePreferences()
      let state = try await host.setupState()
      if !state.complete {
        source = state.source
        guard consent != nil else {
          UnicStartup.kind("setup")
          stage = source == .none ? .welcome : .migration
          return
        }
        try await host.completeSetup()
      }
      if !ready { try await host.start(capture: capture) }
      if let consent { try await host.setTelemetry(consent) }
      ready = true
      instance = nil
      stage = .main
      scheduleRefresh()
    } catch {
      UnicStartup.finish("unavailable")
      stage = .unavailable
    }
  }

  private func event(_ name: String, _ body: Fields) {
    guard ready, active else { return }
    if name == "onIncomingShare" { scanNeeded = true }
    if name == "onSendSubmitted" { transfers.observe(self); return }
    if name == "onEngineResync" { transfers.observe(self) }
    if name == "onClipboardChanged" {
      guard stage == .main, capture, let count = body["changeCount"] as? Int else { return }
      let text = body["hasStrings"] as? Bool == true
      let image = body["hasImages"] as? Bool == true
      hintKind = text == image ? "clipboardChanged" : image ? "clipboardChangedImage" : "clipboardChangedText"
      hint = count
      if sync["automatic"] == true, body["manualOnly"] as? Bool != true {
        readPasteboard(automatically: true)
      }
      return
    }
    if name == "onEngineEvent", let json = body["event"] as? String, let event = try? object(json) {
      if let instance, event["instance_id"] as? String != instance { return }
      if event["kind"] as? String == "operations" {
        transfers.observe(self)
        return
      }
    }
    scheduleRefresh()
  }

  func readPasteboard(automatically: Bool = false, current: Bool = false) {
    // A prompt refers to the observed change. The Add menu requests the
    // current version, which the host pins across the entire snapshot read.
    let shown = hint
    let expected = current ? nil : shown
    let ticket = generation
    Task {
      do {
        try await host.capture(expected: expected, automatic: automatically)
        if generation == ticket && shown == hint { hint = nil }
        scheduleRefresh()
      } catch {
        if !automatically && generation == ticket { issue = String(localized: "Couldn’t read the clipboard.") }
      }
    }
  }

  func shareDismissed() {
    scanNeeded = true
    scheduleRefresh()
  }

  func scheduleRefresh() {
    guard active, ready else { return }
    pendingRefresh = true
    guard refreshTask == nil else { return }
    let epoch = generation
    refreshTask = Task {
      defer { if epoch == generation { refreshTask = nil } }
      while pendingRefresh && !Task.isCancelled {
        pendingRefresh = false
        do {
          try await refresh(epoch: epoch)
          try await Task.sleep(nanoseconds: 120_000_000)
        } catch {
          if !Task.isCancelled && epoch == generation { report(error) }
          break
        }
      }
    }
  }
}

extension AppState {
#if UNIC_UI_GATE && targetEnvironment(simulator)
  func refreshGateSnapshot() async throws { try await refresh(epoch: generation) }
#endif
  // @Published notifies every observer even when the snapshot hasn't changed.
  private func update<Value: Equatable>(_ path: ReferenceWritableKeyPath<AppState, Value>, _ value: Value) {
    if self[keyPath: path] != value { self[keyPath: path] = value }
  }

  private func refresh(epoch: Int) async throws {
    var appliedDevices = false
    defer {
      if !appliedDevices && !Task.isCancelled && epoch == generation {
        update(\.connectionPolicy, nil)
      }
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    PixelScenes.shared.reads += 1
#endif
    let (state, diagnostics) = try await host.withEngine { engine in
      let snapshot = try object(callGoString { engine.getState($0) })
      let telemetry = try object(callGoString { engine.getTelemetryState($0) })
      return (snapshot, telemetry)
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    if let route = PixelScenes.pendingRoute { try await PixelScenes.shared.beforeApply(route) }
#endif
    guard epoch == generation else { return }
    guard let id = state["instance_id"] as? String, let settings = state["settings"] as? Fields,
      let values = settings["value"] as? Fields, let policy = values["sync"] as? Fields
    else { throw NativeFailure.malformed }
    let first = instance != id
    instance = id
    let identity = state["self"] as? Fields
    let effective = (state["capabilities"] as? Fields)?["effective"] as? Fields
    update(\.telemetry, diagnostics["configured_enabled"] as? Bool == true)
    update(\.name, identity?["name"] as? String ?? "")
    update(\.localID, identity?["id"] as? String ?? "")
    update(\.runtime, state["runtime"] as? String ?? "")
    if !(self.settings as NSDictionary).isEqual(to: values) { self.settings = values }
    update(\.capabilities, effective?.compactMapValues { $0 as? String } ?? [:])
    update(\.sync, policy.compactMapValues { $0 as? Bool })
    var ids = Set<String>()
    let peers = try decode([Peer].self, requestArray(state["devices"]))
    update(\.devices, peers.filter { !$0.id.isEmpty && $0.id != localID && ids.insert($0.id).inserted })
    update(\.connectionPolicy, ConnectionPolicy(sync: policy))
    appliedDevices = true
    update(\.received, try decode([Receipt].self, requestArray(state["received"])))
    let current = state["history_revision"] as? String
    if first || current != revision || current == nil {
      previews = HistoryPreview.Cache(host, keepingDecodedFrom: previews)
      revision = current
      historyVersion += 1
    }
    guard stage == .main else { return }
    if first {
      transfers.observe(self)
      try await host.enableProbe(capture)
    }
    guard epoch == generation else { return }
    if scanNeeded && incoming == nil { await scanShares(epoch: epoch) }
    guard epoch == generation else { return }
    applied.formIntersection(received.map(\.receiptId))
    if incoming == nil, apply, effective?["apply"] as? String == "available",
       let next = received.first(where: { $0.autoApplySuperseded != true }),
       next.applyState == "available", applied.insert(next.receiptId).inserted {
      try? await host.applyReceipt(next.receiptId, automatic: true)
    }
  }

  private func scanShares(epoch: Int) async {
    scanNeeded = false
    do {
      if let saved = try await host.nextIncomingShare(), epoch == generation {
        incoming = saved.clip
        host.acceptedShare(saved.id)
      }
    } catch {
      guard epoch == generation else { return }
      scanNeeded = true
      report(error)
    }
  }

  func pickImage(camera: Bool, isCurrent: @escaping @MainActor () -> Bool) {
    let id = UUID()
    perform {
      do {
        let historyID = try await self.host.pickImage(camera: camera, photoSelected: {
          if isCurrent() { self.pendingPhotos.insert(id, at: 0) }
        }, isCurrent: isCurrent)
        guard self.pendingPhotos.contains(id) else { return }
        guard let historyID, !historyID.isEmpty else {
          self.pendingPhotos.removeAll { $0 == id }
          return
        }
        self.committedPhotos[id] = historyID
        self.historyVersion += 1
      } catch {
        if self.pendingPhotos.contains(id) { self.pendingPhotos.removeAll { $0 == id } }
        throw error
      }
    }
  }

  func historyPageFinished() -> Set<String> {
    guard !committedPhotos.isEmpty else { return [] }
    let ids = Set(committedPhotos.values)
    pendingPhotos.removeAll { committedPhotos[$0] != nil }
    committedPhotos.removeAll()
    return ids
  }

  func perform(_ work: @escaping () async throws -> Void) {
    let epoch = generation
    Task {
      do {
        try await work()
        scheduleRefresh()
      } catch {
        if epoch == generation { report(error) }
      }
    }
  }

  func report(_ error: Error) {
    guard active, !(error is CancellationError) else { return }
    if case NativeFailure.camera = error {
      issue = String(localized: "Camera access is unavailable.")
    } else {
      issue = String(localized: "Couldn’t complete the action. Please try again.")
    }
  }
}

private func requestArray(_ value: Any?) throws -> String {
  String(bytes: try JSONSerialization.data(withJSONObject: value as? [Fields] ?? []), encoding: .utf8) ?? ""
}

struct Receipt: Decodable, Equatable {
  let receiptId: String
  let peerId: String?
  let autoApplySuperseded: Bool?
  let applyState: String
}
