import Foundation
import ImageIO
import Network
import os
import UIKit
import UnicCore

private final class KeyboardEngineEventBridge: NSObject, MobileEventSinkProtocol, @unchecked Sendable {
  private let onEventCb: (String) -> Void
  private let onResyncCb: (String) -> Void

  init(onEvent: @escaping (String) -> Void, onResync: @escaping (String) -> Void) {
    self.onEventCb = onEvent
    self.onResyncCb = onResync
  }

  func onEvent(_ eventJSON: String?) {
    if let json = eventJSON {
      onEventCb(json)
    }
  }

  func onResyncRequired(_ reason: String?) {
    onResyncCb(reason ?? "overflow")
  }
}

/// Manages the iOS Keyboard Extension's time-sliced Go Engine instance (0035):
/// - Opens the shared App Group DataDir with memory-constrained GC (`GOGC=25, GOMEMLIMIT=18MB`)
///   and `extension_mode: true` (skipping external link preview fetches).
/// - Smoothly degrades to snapshot mode if the main app holds `unic.lock` in the foreground.
/// - Auto-captures system clipboard (text + bounded images) and flushes pre-connect captures
///   as soon as trusted peers transition to `connected`.
/// - Receives remote items in real time, refreshes the keyboard card list, and automatically
///   writes received content to `UIPasteboard.general` with cross-process anti-loopback.
final class KeyboardEngineSession {
  enum ConnectionState: Equatable {
    case idle
    case connecting
    case connected(peerCount: Int)
    case degraded
    case error
  }

  private struct PendingFlush {
    let historyID: String
    var dispatchedDeviceIDs: Set<String>
  }

  private struct ActiveSendBatch {
    let historyID: String
    let clipTitle: String
    let initialOperationID: String?
    var operationIDs: [String]
    var deviceOrder: [String]
    var deviceStates: [String: KeyboardSendDeviceState]
    var failedRelayDeviceIDs: Set<String>
    var retriedDeviceIDs = Set<String>()
    var lastHighlightText: String?
    var graceExpired: Bool
  }

  private static let maxItems = 50
  private static let maxImages = 20
  private static let maxTextBytes = 4 * 1024 * 1024
  private static let maxCaptureImageBytes = 4 * 1024 * 1024
  private static let maxReceiveImageBytes = 8 * 1024 * 1024
  private static let maxCaptureImagePixel: CGFloat = 2048
  private static let maxInsertTextBytes = 64 * 1024
  private static let maxFullTextChars = 8_000
  private static let maxTitleChars = 320
  private static let thumbnailMaxPixel = 260
  private static let maxPendingFlushItems = 10
  private static let sendOfflineGraceSeconds: TimeInterval = 5.5
  private static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "keyboard-lifecycle")

  private static let configureMemoryOnce: Void = {
    MobileConfigureRuntimeMemory(25, 18)
  }()

  private let store: KeyboardSnapshotStore
  private let queue = DispatchQueue(label: "app.uniclipboard.keyboard.engine", qos: .userInitiated)
  private let resourceCollector = KeyboardResourceCollector()
  // View callbacks revoke admission without waiting for work on the Engine queue.
  private let visibilityLock = NSLock()
  private var nextGeneration: UInt64 = 0
  private var visibleGeneration: UInt64?
  private var startupToken: MobileCancelToken?
  private var _isLive = false
  private var ownedEngine: MobileEngine?
  private var activeGeneration: UInt64?
  private var pathMonitor: NWPathMonitor?
  private var lastNetworkPathSignature: String?
  private var refreshWorkItem: DispatchWorkItem?
  private var sendGraceWorkItem: DispatchWorkItem?
  private var autoSyncEnabled = true
  private var strings = KeyboardStrings()

  private var seenReceiptIDs = Set<String>()
  private var pendingFlushes: [PendingFlush] = []
  private var activeSendBatch: ActiveSendBatch?
  private var trustedDeviceOrder: [String] = []
  private var clipboardObservation = IOSClipboardObservation()
  private var lastClipboardVersion: IOSClipboard.Version?
  private var lastFailedClipboardVersion: IOSClipboard.Version?
  private var unconfirmedClipboardWrite: IOSClipboard.UnconfirmedWrite?
  private var selfDeviceName = "iPhone"
  private var deviceNames: [String: String] = [:]

  var onStateChanged: (@MainActor (ConnectionState) -> Void)?
  var onItemsUpdated: (@MainActor ([KeyboardClipItem]) -> Void)?
  var onToast: (@MainActor (String) -> Void)?
  var onSendBatchUpdated: (@MainActor (KeyboardSendBatchState?) -> Void)?

  init(store: KeyboardSnapshotStore) {
    self.store = store
  }

  var isLive: Bool {
    visibilityLock.withLock { _isLive }
  }

  private var engine: MobileEngine? {
    guard let activeGeneration, isVisible(activeGeneration) else { return nil }
    return ownedEngine
  }

  private func isVisible(_ generation: UInt64) -> Bool {
    visibilityLock.withLock { visibleGeneration == generation }
  }

  @MainActor
  func start(autoSyncEnabled: Bool, strings: KeyboardStrings) {
    let gen = visibilityLock.withLock {
      if let visibleGeneration { return visibleGeneration }
      nextGeneration &+= 1
      visibleGeneration = nextGeneration
      return nextGeneration
    }
    queue.async(execute: DispatchWorkItem { [weak self] in
      guard let self, self.isVisible(gen) else { return }
      self.autoSyncEnabled = autoSyncEnabled
      if !autoSyncEnabled { self.pendingFlushes.removeAll() }
      self.strings = strings
      if self.engine != nil {
        if autoSyncEnabled {
          self.captureSystemClipboardIfNeeded()
        }
        return
      }

      // A failed close retains the old instance and blocks a new open.
      guard self.ownedEngine == nil else {
        self.emitState(.degraded, generation: gen)
        return
      }

      guard let dataDir = self.store.sharedEngineDataDir,
            let cacheDir = self.store.sharedEngineCacheDir else {
        self.emitState(.degraded, generation: gen)
        return
      }

      // Do not initialize a brand-new database inside the keyboard extension before
      // the main app completes first-install setup / v1 migration.
      let dbURL = dataDir.appendingPathComponent("unic.db")
      guard FileManager.default.fileExists(atPath: dbURL.path) else {
        self.emitState(.degraded, generation: gen)
        return
      }

      _ = Self.configureMemoryOnce
      let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
      try? FileManager.default.createDirectory(at: cacheDir, withIntermediateDirectories: true, attributes: attrs)

      let (deviceName, deviceKind): (String, String) = DispatchQueue.main.sync {
        let kind: String
        switch UIDevice.current.userInterfaceIdiom {
        case .phone:
          kind = "phone"
        case .pad:
          kind = "tablet"
        default:
          kind = "unknown"
        }
        return (UIDevice.current.name, kind)
      }
      let cfg: [String: Any] = [
        "data_dir": dataDir.resolvingSymlinksInPath().path,
        "cache_dir": cacheDir.resolvingSymlinksInPath().path,
        "device_name": deviceName,
        "device_info": [
          "kind": deviceKind,
          "os": "ios",
        ],
        "extension_mode": true,
        "host_capabilities": [
          "read_formats": ["text/plain", "text/html", "image/png"],
          "write_formats": ["text/plain", "text/html", "image/png"],
          "read_files": false,
          "write_files": false,
          "observe": "available",
          "apply": "available",
        ],
      ]
      guard let cfgData = try? JSONSerialization.data(withJSONObject: cfg),
            let cfgJSON = String(data: cfgData, encoding: .utf8) else {
        self.emitState(.error, generation: gen)
        return
      }

      // Short retry on `in_use` in case the main app just entered background and is finishing its ~10ms close().
      var created: MobileEngine?
      var sawInUse = false
      for attempt in 0..<4 {
        guard self.isVisible(gen) else { return }
        var err: NSError?
        if let eng = MobileNewEngine(cfgJSON, &err) {
          created = eng
          break
        }
        let msg = err?.localizedDescription ?? ""
        if msg.contains("\"in_use\"") {
          sawInUse = true
          if attempt < 3 {
            Thread.sleep(forTimeInterval: 0.05)
            continue
          }
        }
        break
      }

      guard let eng = created else {
        self.emitState(sawInUse ? .degraded : .error, generation: gen)
        return
      }
      self.ownedEngine = eng
      guard self.isVisible(gen) else {
        self.closeOwnedEngine()
        return
      }

      // Snapshot already-existing receipts so we only auto-apply items arriving during this active session.
      self.seenReceiptIDs.removeAll()
      self.pendingFlushes.removeAll()
      self.clipboardObservation = IOSClipboardObservation()
      self.lastClipboardVersion = nil
      self.activeSendBatch = nil
      self.sendGraceWorkItem?.cancel()
      self.sendGraceWorkItem = nil
      self.seedExistingReceipts(eng)

      let sink = KeyboardEngineEventBridge(
        onEvent: { [weak self] eventJSON in
          self?.handleEngineEvent(eventJSON, generation: gen)
        },
        onResync: { [weak self] _ in
          self?.queue.async(execute: DispatchWorkItem { [weak self] in
            guard let self, self.activeGeneration == gen, self.isVisible(gen) else { return }
            self.scheduleHistoryRefresh(delay: 0.1)
            self.pollActiveSendOperationsLocked()
            self.refreshPeersAndFlush()
          })
        }
      )

      var subErr: NSError?
      _ = eng.subscribe(sink, error: &subErr)
      if subErr != nil {
        self.resourceCollector.resetOnSuspension()
        self.closeOwnedEngine()
        self.emitState(.error, generation: gen)
        return
      }

      let token = MobileNewCancelToken()
      let stillVisible = self.visibilityLock.withLock {
        guard self.visibleGeneration == gen else { return false }
        self.startupToken = token
        return true
      }
      guard stillVisible else {
        self.closeOwnedEngine()
        return
      }
      defer { self.visibilityLock.withLock { self.startupToken = nil } }
      do {
        eng.setHostResourceProvider(self.resourceCollector)
        try eng.setRuntimeState("active")
        try eng.start(token)
      } catch {
        self.resourceCollector.resetOnSuspension()
        self.closeOwnedEngine()
        self.emitState(.error, generation: gen)
        return
      }

      let isLive = self.visibilityLock.withLock {
        guard self.visibleGeneration == gen else { return false }
        self._isLive = true
        return true
      }
      guard isLive else {
        self.closeOwnedEngine()
        return
      }
      self.activeGeneration = gen
      self.startNetworkMonitor(generation: gen)
      self.emitState(.connecting)

      self.refreshHistoryLocked(eng)
      if self.autoSyncEnabled {
        self.captureSystemClipboardIfNeeded()
      }
      self.refreshPeersAndFlush()
    })
  }

  @MainActor
  func stop() {
    let (wasVisible, token) = visibilityLock.withLock {
      let wasVisible = visibleGeneration != nil
      visibleGeneration = nil
      _isLive = false
      return (wasVisible, startupToken)
    }
    guard wasVisible else { return }
    let process = ProcessInfo.processInfo
    let activity = process.beginActivity(
      options: .userInitiatedAllowingIdleSystemSleep,
      reason: "Release Unic keyboard storage"
    )
    token?.cancel()

    queue.async(execute: DispatchWorkItem { [self] in
      defer { process.endActivity(activity) }
      let hadActiveEngine = self.activeGeneration != nil
      self.activeGeneration = nil
      self.refreshWorkItem?.cancel()
      self.refreshWorkItem = nil
      self.sendGraceWorkItem?.cancel()
      self.sendGraceWorkItem = nil
      self.stopNetworkMonitor()
      self.pendingFlushes.removeAll()
      self.clipboardObservation = IOSClipboardObservation()
      self.lastClipboardVersion = nil
      self.activeSendBatch = nil
      self.emitSendBatch(nil)

      // The last completed refresh already wrote the snapshot.
      if hadActiveEngine { self.closeOwnedEngine() }
      self.resourceCollector.resetOnSuspension()
      self.emitState(self.ownedEngine == nil ? .idle : .degraded)
    })
  }

  private func closeOwnedEngine() {
    guard let ownedEngine else { return }
    let started = DispatchTime.now()
    do {
      try ownedEngine.close(nil)
      self.ownedEngine = nil
      let elapsed = (DispatchTime.now().uptimeNanoseconds - started.uptimeNanoseconds) / 1_000_000
      Self.lifecycleLog.notice("Keyboard Engine released in \(elapsed, privacy: .public) ms")
    } catch {
      Self.lifecycleLog.error("Engine release unconfirmed")
    }
  }

  func retrySend(historyID: String, deviceID: String) {
    queue.async { [weak self] in
      guard let self, let eng = self.engine else { return }
      guard var batch = self.activeSendBatch, batch.historyID == historyID else { return }
      guard batch.deviceStates[deviceID] == .failed || batch.deviceStates[deviceID] == .offline else { return }

      try? eng.notifyNetworkChanged()
      batch.retriedDeviceIDs.insert(deviceID)
      batch.deviceStates[deviceID] = .sending(progressPercent: nil)
      self.activeSendBatch = batch
      self.emitActiveSendBatchLocked()

      let req: [String: Any] = [
        "request_id": "ios-kb-retry-\(UUID().uuidString)",
        "history_id": historyID,
        "device_ids": [deviceID],
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: req),
            let reqJSON = String(data: reqData, encoding: .utf8) else { return }

      var sendErr: NSError?
      let resJSON = eng.resendHistoryItem(nil, reqJSON: reqJSON, error: &sendErr)
      guard var updated = self.activeSendBatch, updated.historyID == historyID else { return }
      if sendErr != nil {
        updated.deviceStates[deviceID] = .failed
        self.activeSendBatch = updated
        self.emitActiveSendBatchLocked()
        return
      }

      var opID = ""
      var disposition = ""
      if let data = resJSON.data(using: .utf8),
         let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
        opID = (obj["operation_id"] as? String) ?? ""
        disposition = (obj["sync_disposition"] as? String) ?? ""
      }

      if !opID.isEmpty {
        if !updated.operationIDs.contains(opID) {
          updated.operationIDs.append(opID)
        }
        self.activeSendBatch = updated
        self.pollActiveSendOperationsLocked()
      } else if disposition == "no_targets" {
        updated.deviceStates[deviceID] = .offline
        self.activeSendBatch = updated
        self.emitActiveSendBatchLocked()
      } else {
        updated.deviceStates[deviceID] = .failed
        self.activeSendBatch = updated
        self.emitActiveSendBatchLocked()
      }
    }
  }

  func checkClipboardChange() {
    queue.async { [weak self] in
      guard let self, self.autoSyncEnabled, self.engine != nil else { return }
      self.captureSystemClipboardIfNeeded()
    }
  }

  func manualRefresh() {
    queue.async { [weak self] in
      guard let self, let eng = self.engine else { return }
      try? eng.notifyNetworkChanged()
      if self.autoSyncEnabled {
        self.captureSystemClipboardIfNeeded()
      }
      self.refreshHistoryLocked(eng)
      self.refreshPeersAndFlush()
      self.emitToast(self.strings.toastSynced)
    }
  }

  func togglePin(historyID: String, pinned: Bool, completion: @escaping @MainActor (Bool) -> Void) {
    queue.async { [weak self] in
      guard let self, let eng = self.engine else {
        Task { @MainActor in completion(false) }
        return
      }
      var itemErr: NSError?
      let itemJSON = eng.getHistoryItem(historyID, error: &itemErr)
      guard itemErr == nil,
            let data = itemJSON.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            let rev = obj["revision"] else {
        Task { @MainActor in completion(false) }
        return
      }
      var tags = (obj["tags"] as? [String]) ?? []
      if pinned {
        if !tags.contains("pinned") { tags.append("pinned") }
      } else {
        tags.removeAll { $0 == "pinned" }
      }
      let updateReq: [String: Any] = [
        "id": historyID,
        "expected_revision": rev,
        "tags": tags,
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: updateReq),
            let reqStr = String(data: reqData, encoding: .utf8) else {
        Task { @MainActor in completion(false) }
        return
      }
      var updateErr: NSError?
      _ = eng.updateHistoryItem(reqStr, error: &updateErr)
      let ok = (updateErr == nil)
      if ok {
        self.refreshHistoryLocked(eng)
      }
      Task { @MainActor in completion(ok) }
    }
  }

  func handleMemoryWarning() {
    queue.async {
      MobileFreeOSMemory()
    }
  }

  // MARK: - Network Monitor

  private static func networkPathSignature(_ path: NWPath) -> String {
    let status: String
    switch path.status {
    case .satisfied: status = "satisfied"
    case .unsatisfied: status = "unsatisfied"
    case .requiresConnection: status = "requires_connection"
    @unknown default: status = "unknown"
    }
    let ifaces = path.availableInterfaces
      .map { "\($0.name):\($0.type)" }
      .sorted()
      .joined(separator: ",")
    return "\(status)|\(ifaces)|v4:\(path.supportsIPv4)|v6:\(path.supportsIPv6)"
  }

  private func startNetworkMonitor(generation: UInt64) {
    guard pathMonitor == nil else { return }
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      guard let self else { return }
      let sig = Self.networkPathSignature(path)
      self.queue.async {
        guard self.isVisible(generation), let engine = self.engine else { return }
        let prev = self.lastNetworkPathSignature
        self.lastNetworkPathSignature = sig
        guard prev != nil, prev != sig else { return }
        try? engine.notifyNetworkChanged()
      }
    }
    monitor.start(queue: DispatchQueue(label: "app.uniclipboard.keyboard.netmon"))
    pathMonitor = monitor
  }

  private func stopNetworkMonitor() {
    pathMonitor?.cancel()
    pathMonitor = nil
    lastNetworkPathSignature = nil
  }

  // MARK: - System Clipboard Auto-Capture & Pre-Connect Flush

  private func captureSystemClipboardIfNeeded() {
    guard let gen = activeGeneration, let eng = self.engine else { return }
    let snapshot = DispatchQueue.main.sync { () -> IOSClipboard.Snapshot? in
      guard self.isVisible(gen) else { return nil }
      let board = UIPasteboard.general
      guard let version = IOSClipboard.version(of: board),
            version != self.lastClipboardVersion,
            version != self.lastFailedClipboardVersion else { return nil }
      let handling = self.store.pasteboardHandling(for: version)
      guard handling != .applied, handling != .captured else { return nil }
      return IOSClipboard.read(board, expected: version, maxImageBytes: Int64(Self.maxCaptureImageBytes))
    }
    guard let snapshot, isVisible(gen) else { return }
    let localOnly = unconfirmedClipboardWrite?.includes(snapshot.version) == true ||
      store.pasteboardHandling(for: snapshot.version) == .unconfirmed
    captureClipboardSnapshot(eng, snapshot: snapshot, localOnly: localOnly)
  }

  private func captureClipboardSnapshot(_ eng: MobileEngine, snapshot: IOSClipboard.Snapshot, localOnly: Bool) {
    let leaseID: String?
    var title = ""
    do {
      if let failure = snapshot.captureFailure {
        if failure == "limit_exceeded" { emitToast(strings.toastImageTooLarge) }
        lastFailedClipboardVersion = snapshot.version
        return
      }
      if let encoded = snapshot.encodedImage {
        guard encoded.data.count <= Self.maxCaptureImageBytes else {
          emitToast(strings.toastImageTooLarge)
          lastFailedClipboardVersion = snapshot.version
          return
        }
        title = strings.sendClipImageTitle
        guard let stagedLease = try IOSClipboard.stageEncoded(encoded, in: eng, copyID: snapshot.version.copyID) else {
          return
        }
        leaseID = stagedLease
      } else if let content = snapshot.content {
        let staged: IOSClipboard.Content
        switch content {
        case .text(let text):
          let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
          guard !trimmed.isEmpty else { return }
          title = String(trimmed.replacingOccurrences(of: "\n", with: " ").replacingOccurrences(of: "\r", with: " ").prefix(28))
          staged = content
        case .image(let image):
          guard let png = encodeBoundedPNG(from: image) else {
            emitToast(strings.toastImageTooLarge)
            lastFailedClipboardVersion = snapshot.version
            return
          }
          title = strings.sendClipImageTitle
          staged = .png(png)
        case .png(let data):
          guard data.count <= Self.maxCaptureImageBytes else {
            emitToast(strings.toastImageTooLarge)
            lastFailedClipboardVersion = snapshot.version
            return
          }
          staged = content
          title = strings.sendClipImageTitle
        }
        guard let stagedLease = try IOSClipboard.stage(staged, in: eng, copyID: snapshot.version.copyID, maxTextBytes: Self.maxTextBytes) else {
          return
        }
        leaseID = stagedLease
      } else if snapshot.isEmpty {
        leaseID = nil
      } else {
        return
      }
      defer { if let leaseID { try? eng.releaseContent(leaseID) } }
      let observation = try clipboardObservation.observe(eng, leaseID: leaseID, version: snapshot.version, localOnly: localOnly)
      lastClipboardVersion = snapshot.version
      unconfirmedClipboardWrite = nil
      store.recordPasteboardState(snapshot.version, handling: .captured)

      if !localOnly,
         let result = try JSONSerialization.jsonObject(with: Data(observation.utf8)) as? [String: Any],
         let historyID = result["history_id"] as? String, !historyID.isEmpty,
         let disposition = result["disposition"] as? String,
         disposition == "no_targets" || disposition == "submitted" {
        let operationID = result["operation_id"] as? String
        startActiveSendBatchLocked(
          historyID: historyID,
          clipTitle: title,
          initialOperationID: operationID.flatMap { $0.isEmpty ? nil : $0 }
        )
      }

      refreshHistoryLocked(eng)
      refreshPeersAndFlush()
    } catch {
      // A failed version does not advance the observation baseline or spin on
      // every keyboard wake. A new clipboard version can be captured.
      lastFailedClipboardVersion = snapshot.version
    }
  }

  func retainUnconfirmedClipboardWrite(_ snapshot: IOSClipboard.Snapshot?) {
    queue.async { [weak self] in
      self?.retainUnconfirmedClipboardWriteLocked(snapshot)
    }
  }

  private func retainUnconfirmedClipboardWriteLocked(_ readback: IOSClipboard.Snapshot?) {
    let candidate = readback ?? DispatchQueue.main.sync { IOSClipboard.read(UIPasteboard.general) }
    unconfirmedClipboardWrite = IOSClipboard.UnconfirmedWrite(version: candidate?.version)
    guard let snapshot = candidate else { return }
    store.recordPasteboardState(snapshot.version, handling: .unconfirmed)
    if let eng = engine {
      captureClipboardSnapshot(eng, snapshot: snapshot, localOnly: true)
    }
  }

  private func encodeBoundedPNG(from image: UIImage) -> Data? {
    let pixelW = image.size.width * image.scale
    let pixelH = image.size.height * image.scale
    guard pixelW > 0, pixelH > 0 else { return nil }

    let maxDim = max(pixelW, pixelH)
    let candidateCaps: [CGFloat] = [Self.maxCaptureImagePixel, 1280, 960]
    for cap in candidateCaps {
      let scale = min(1.0, cap / maxDim)
      let size = CGSize(width: max(1, (pixelW * scale).rounded()), height: max(1, (pixelH * scale).rounded()))
      let format = UIGraphicsImageRendererFormat()
      format.scale = 1
      let data = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in
        image.draw(in: CGRect(origin: .zero, size: size))
      }
      if !data.isEmpty && data.count <= Self.maxCaptureImageBytes {
        return data
      }
    }
    return nil
  }

  // MARK: - Events, Peer Flush & Live Receive -> System Pasteboard

  private func handleEngineEvent(_ eventJSON: String, generation: UInt64) {
    queue.async { [weak self] in
      guard let self, self.activeGeneration == generation, self.engine != nil else { return }
      if eventJSON.contains("\"settings\""), let eng = self.engine, !self.allowsAutomaticFlush(eng) {
        self.pendingFlushes.removeAll()
      }
      let devicesChanged = eventJSON.contains("\"devices\"")
      let relayFailed = eventJSON.contains("\"operations\"") && self.pollActiveSendOperationsLocked()
      if devicesChanged || relayFailed {
        self.refreshPeersAndFlush()
      }
      if eventJSON.contains("\"received\"") {
        self.handleIncomingReceivedLocked()
      }
      if eventJSON.contains("\"history\"") || eventJSON.contains("\"received\"") || eventJSON.contains("\"devices\"") {
        self.scheduleHistoryRefresh(delay: 0.12)
      }
    }
  }

  private func startActiveSendBatchLocked(
    historyID: String,
    clipTitle: String,
    initialOperationID: String?
  ) {
    var order = trustedDeviceOrder
    var states: [String: KeyboardSendDeviceState] = [:]
    for devID in order {
      states[devID] = .waiting
    }
    var opIDs: [String] = []
    var dispatchedDeviceIDs = Set<String>()
    var failedRelayDeviceIDs = Set<String>()

    if let opID = initialOperationID, !opID.isEmpty {
      opIDs.append(opID)
      if let eng = self.engine {
        for (devID, state, retryableRelayFailure) in parseOperationTargets(eng: eng, opID: opID) {
          if !order.contains(devID) { order.append(devID) }
          states[devID] = state
          dispatchedDeviceIDs.insert(devID)
          if retryableRelayFailure { failedRelayDeviceIDs.insert(devID) }
        }
      }
    }

    // Track in pendingFlushes so any trusted peers that connect a moment later also receive
    // this item and fold into the exact same aggregated send pill.
    pendingFlushes.removeAll { $0.historyID == historyID }
    pendingFlushes.append(PendingFlush(historyID: historyID, dispatchedDeviceIDs: dispatchedDeviceIDs))
    if pendingFlushes.count > Self.maxPendingFlushItems {
      pendingFlushes.removeFirst(pendingFlushes.count - Self.maxPendingFlushItems)
    }

    activeSendBatch = ActiveSendBatch(
      historyID: historyID,
      clipTitle: clipTitle,
      initialOperationID: initialOperationID,
      operationIDs: opIDs,
      deviceOrder: order,
      deviceStates: states,
      failedRelayDeviceIDs: failedRelayDeviceIDs,
      lastHighlightText: nil,
      graceExpired: false
    )
    scheduleSendOfflineGraceLocked(historyID: historyID)
    emitActiveSendBatchLocked()
  }

  private func scheduleSendOfflineGraceLocked(historyID: String) {
    sendGraceWorkItem?.cancel()
    guard let gen = activeGeneration else { return }
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.activeGeneration == gen, self.isVisible(gen) else { return }
      guard var batch = self.activeSendBatch, batch.historyID == historyID else { return }
      batch.graceExpired = true
      var changed = false
      for devID in batch.deviceOrder {
        if batch.deviceStates[devID] == .waiting {
          batch.deviceStates[devID] = .offline
          changed = true
        }
      }
      self.activeSendBatch = batch
      if changed || batch.deviceOrder.isEmpty {
        self.emitActiveSendBatchLocked()
      }
    }
    sendGraceWorkItem = work
    queue.asyncAfter(deadline: .now() + Self.sendOfflineGraceSeconds, execute: work)
  }

  @discardableResult
  private func pollActiveSendOperationsLocked() -> Bool {
    guard let eng = self.engine, var batch = self.activeSendBatch, !batch.operationIDs.isEmpty else { return false }
    var changed = false
    var newRelayFailure = false
    for opID in batch.operationIDs {
      let targets = parseOperationTargets(eng: eng, opID: opID)
      for (devID, newState, retryableRelayFailure) in targets {
        if opID == batch.initialOperationID && retryableRelayFailure &&
            !batch.retriedDeviceIDs.contains(devID) && batch.failedRelayDeviceIDs.insert(devID).inserted {
          newRelayFailure = true
        }
        if !batch.deviceOrder.contains(devID) {
          batch.deviceOrder.append(devID)
          changed = true
        }
        let prev = batch.deviceStates[devID]
        // Do not let an older operation overwrite a newer retry or already-delivered state.
        if prev == .delivered && newState != .delivered {
          continue
        }
        if prev != newState {
          batch.deviceStates[devID] = newState
          changed = true
          if newState == .delivered {
            let name = deviceNames[devID] ?? String(devID.prefix(8))
            batch.lastHighlightText = "\(name) ✓"
          }
        }
      }
    }
    if changed || newRelayFailure {
      self.activeSendBatch = batch
    }
    if changed {
      self.emitActiveSendBatchLocked()
    }
    return newRelayFailure
  }

  private typealias OperationTarget = (deviceID: String, state: KeyboardSendDeviceState, retryableRelayFailure: Bool)

  private func parseOperationTargets(eng: MobileEngine, opID: String) -> [OperationTarget] {
    var err: NSError?
    let raw = eng.getOperation(opID, error: &err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let targets = obj["targets"] as? [[String: Any]] else { return [] }

    var result: [OperationTarget] = []
    for t in targets {
      let devID = (t["target_id"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        ?? (t["peer_id"] as? String)
      guard let devID, !devID.isEmpty else { continue }
      let rawState = (t["state"] as? String) ?? ""
      switch rawState {
      case "queued":
        result.append((devID, .sending(progressPercent: nil), false))
      case "sending":
        var pct: Int? = nil
        if let prog = t["progress"] as? [String: Any],
           let sent = (prog["bytes_sent"] as? NSNumber)?.int64Value,
           let total = (prog["total_bytes"] as? NSNumber)?.int64Value,
           total > 0 {
          pct = max(1, min(99, Int((Double(sent) / Double(total)) * 100.0)))
        }
        result.append((devID, .sending(progressPercent: pct), false))
      case "sent", "discarded":
        result.append((devID, .delivered, false))
      case "failed":
        let error = t["error"] as? [String: Any]
        let retryableRelayFailure = (t["transport_route"] as? String) == "relay" && error?["retryable"] as? Bool == true
        result.append((devID, .failed, retryableRelayFailure))
      default:
        break
      }
    }
    return result
  }

  private func emitActiveSendBatchLocked() {
    guard let batch = self.activeSendBatch else {
      emitSendBatch(nil)
      return
    }
    let devices: [KeyboardSendDeviceStatus] = batch.deviceOrder.map { devID in
      let name = deviceNames[devID] ?? String(devID.prefix(8))
      let state = batch.deviceStates[devID] ?? (batch.graceExpired ? .offline : .waiting)
      return KeyboardSendDeviceStatus(id: devID, name: name, state: state)
    }
    let isConnectingOnly = devices.isEmpty && !batch.graceExpired
    let dto = KeyboardSendBatchState(
      historyID: batch.historyID,
      clipTitle: batch.clipTitle,
      devices: devices,
      lastHighlightText: batch.lastHighlightText,
      isConnectingOnly: isConnectingOnly
    )
    emitSendBatch(dto)
  }

  private func seedExistingReceipts(_ eng: MobileEngine) {
    var err: NSError?
    let raw = eng.listReceived(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return }
    for entry in list {
      if let rid = entry["receipt_id"] as? String {
        seenReceiptIDs.insert(rid)
      }
    }
  }

  private func refreshPeersAndFlush() {
    guard let eng = self.engine else { return }
    var err: NSError?
    let raw = eng.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let devs = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return }

    var trustedIDs: [String] = []
    var connectedIDs: [String] = []
    for d in devs {
      guard let id = d["id"] as? String else { continue }
      let name = (d["name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        ?? (d["reported_name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        ?? String(id.prefix(8))
      deviceNames[id] = name
      if (d["trust"] as? String) == "trusted" {
        trustedIDs.append(id)
        if let bindings = d["bindings"] as? [[String: Any]],
           bindings.contains(where: { ($0["connection"] as? String) == "connected" }) {
          connectedIDs.append(id)
        }
      }
    }
    trustedDeviceOrder = trustedIDs

    // Ensure active batch reflects newly discovered trusted devices.
    if var batch = self.activeSendBatch {
      var batchChanged = false
      for id in trustedIDs where !batch.deviceOrder.contains(id) {
        batch.deviceOrder.append(id)
        batch.deviceStates[id] = batch.graceExpired ? .offline : .waiting
        batchChanged = true
      }
      if batchChanged {
        self.activeSendBatch = batch
        self.emitActiveSendBatchLocked()
      }
    }

    if connectedIDs.isEmpty {
      emitState(.connecting)
      return
    }
    emitState(.connected(peerCount: connectedIDs.count))

    guard !pendingFlushes.isEmpty else { return }
    guard allowsAutomaticFlush(eng) else {
      pendingFlushes.removeAll()
      return
    }
    let connectedSet = Set(connectedIDs)
    var updatedActiveBatch = false
    for idx in pendingFlushes.indices {
      guard engine === eng else { return }
      let historyID = pendingFlushes[idx].historyID
      var unsent = connectedSet.subtracting(pendingFlushes[idx].dispatchedDeviceIDs)
      if var batch = activeSendBatch, batch.historyID == historyID {
        // A relay job can fail before the peer finishes connecting. Give the
        // current capture one more attempt once that peer has a live session.
        let recovery = connectedSet.intersection(batch.failedRelayDeviceIDs)
          .subtracting(batch.retriedDeviceIDs)
          .filter { batch.deviceStates[$0] == .failed }
        unsent.formUnion(recovery)
        batch.retriedDeviceIDs.formUnion(recovery)
        activeSendBatch = batch
      }
      guard !unsent.isEmpty else { continue }
      let req: [String: Any] = [
        "request_id": "ios-kb-flush-\(UUID().uuidString)",
        "history_id": historyID,
        "device_ids": unsent.sorted(),
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: req),
            let reqJSON = String(data: reqData, encoding: .utf8) else { continue }
      var sendErr: NSError?
      let resJSON = eng.resendHistoryItem(nil, reqJSON: reqJSON, error: &sendErr)
      guard sendErr == nil,
            let data = resJSON.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            let opID = obj["operation_id"] as? String, !opID.isEmpty else { continue }
      pendingFlushes[idx].dispatchedDeviceIDs.formUnion(unsent)
      if var batch = self.activeSendBatch, batch.historyID == historyID {
        if !batch.operationIDs.contains(opID) {
          batch.operationIDs.append(opID)
        }
        self.activeSendBatch = batch
        updatedActiveBatch = true
      }
    }
    if updatedActiveBatch {
      pollActiveSendOperationsLocked()
    }
  }

  private func allowsAutomaticFlush(_ eng: MobileEngine) -> Bool {
    guard autoSyncEnabled, store.loadPreferences().autoSyncEnabled else { return false }
    var error: NSError?
    let state = eng.getState(&error)
    guard error == nil, let data = state.data(using: .utf8),
          let result = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let settings = result["settings"] as? [String: Any],
          let value = settings["value"] as? [String: Any],
          let sync = value["sync"] as? [String: Any] else { return false }
    return sync["enabled"] as? Bool == true && sync["automatic"] as? Bool == true
  }

  private func handleIncomingReceivedLocked() {
    guard let eng = self.engine, let cacheDir = store.sharedEngineCacheDir else { return }
    var err: NSError?
    let raw = eng.listReceived(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return }

    for entry in list.reversed() {
      guard engine === eng else { return }
      if entry["auto_apply_superseded"] as? Bool == true { continue }
      guard let rid = entry["receipt_id"] as? String, !seenReceiptIDs.contains(rid) else { continue }
      seenReceiptIDs.insert(rid)
      guard let content = entry["content"] as? [String: Any],
            let parts = content["parts"] as? [[String: Any]],
            let expectedVersion = knownClipboardVersion() else { continue }

      do {
        try clipboardObservation.begin(eng)
        let begin: [String: Any] = [
          "receipt_id": rid,
          "expected_epoch": clipboardObservation.epoch,
          "expected_sequence": String(clipboardObservation.sequence),
          "automatic": true,
        ]
        let beginData = try JSONSerialization.data(withJSONObject: begin)
        var beginError: NSError?
        let ticketJSON = eng.beginApply(String(decoding: beginData, as: UTF8.self), error: &beginError)
        guard beginError == nil, let data = ticketJSON.data(using: .utf8),
              let ticket = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let token = ticket["token"] as? String, let leaseID = ticket["lease_id"] as? String else { continue }

        if let appliedImage = applyReceived(eng, token: token, leaseID: leaseID, parts: parts, cacheDir: cacheDir, expectedVersion: expectedVersion) {
          let name = (entry["peer_id"] as? String) ?? (entry["device_id"] as? String) ?? ""
          let sender = name.isEmpty ? strings.remoteDeviceFallback : deviceNames[name] ?? String(name.prefix(8))
          emitToast(strings.toastReceivedAndCopied(from: sender, isImage: appliedImage))
        }
      } catch {
        // The receipt remains visible in history if observation cannot start.
      }
    }
  }

  private func knownClipboardVersion() -> IOSClipboard.Version? {
    return DispatchQueue.main.sync {
      let board = UIPasteboard.general
      guard let version = IOSClipboard.version(of: board),
            unconfirmedClipboardWrite?.includes(version) != true else { return nil }
      let handling = store.pasteboardHandling(for: version)
      guard handling != .unconfirmed, board.numberOfItems == 0 || version == lastClipboardVersion || handling == .captured || handling == .applied else {
        return nil
      }
      return version
    }
  }

  private func receivedClipboardContent(_ eng: MobileEngine, leaseID: String, parts: [[String: Any]], cacheDir: URL) throws -> IOSClipboard.Content? {
    let image = parts.first(where: {
      ($0["kind"] as? String) == "representation" && (($0["mime"] as? String)?.hasPrefix("image/") == true)
    }) ?? (parts.count == 1 ? parts.first(where: {
      ($0["kind"] as? String) == "file" && (($0["mime"] as? String)?.hasPrefix("image/") == true)
    }) : nil)

    if let image {
      guard let partID = image["id"] as? String else { return nil }
      guard image["mime"] as? String == "image/png" else { return nil }
      guard let size = image["size"] as? NSNumber, size.int64Value <= Int64(Self.maxReceiveImageBytes) else { return nil }
      let dest = cacheDir.appendingPathComponent("kb-recv-\(UUID().uuidString).img")
      defer { try? FileManager.default.removeItem(at: dest) }
      var written: Int64 = 0
      try eng.exportPart(toFile: leaseID, partID: partID, destPath: dest.path, ret0_: &written)
      guard written <= Int64(Self.maxReceiveImageBytes) else { return nil }
      return IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
    }
    guard let text = parts.first(where: {
      ($0["kind"] as? String) == "representation" && (($0["mime"] as? String) == "text/plain" || ($0["mime"] as? String) == "text/html")
    }), let partID = text["id"] as? String else { return nil }
    var error: NSError?
    let textJSON = eng.readLeasedText(leaseID, partID: partID, maxBytes: Self.maxTextBytes, error: &error)
    if let error { throw error }
    guard let data = textJSON.data(using: .utf8),
          let result = try JSONSerialization.jsonObject(with: data) as? [String: Any],
          let text = result["text"] as? String, !text.isEmpty else { return nil }
    return .text(text)
  }

  private func applyReceived(_ eng: MobileEngine, token: String, leaseID: String, parts: [[String: Any]], cacheDir: URL, expectedVersion: IOSClipboard.Version) -> Bool? {
    defer { try? eng.releaseContent(leaseID) }
    guard let gen = activeGeneration, isVisible(gen) else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      return nil
    }
    do {
      guard let content = try receivedClipboardContent(eng, leaseID: leaseID, parts: parts, cacheDir: cacheDir) else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        return nil
      }
      let result = DispatchQueue.main.sync { () -> IOSClipboard.WriteResult? in
        guard self.isVisible(gen) else { return .unavailable }
        let board = UIPasteboard.general
        guard IOSClipboard.version(of: board) == expectedVersion else { return nil }
        return IOSClipboard.write(content, to: board, expected: expectedVersion)
      }
      switch result {
      case nil:
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        if autoSyncEnabled { captureSystemClipboardIfNeeded() }
      case .unavailable:
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      case .unconfirmed(let readback):
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        retainUnconfirmedClipboardWriteLocked(readback)
      case .applied(let snapshot):
        store.recordPasteboardState(snapshot.version, handling: .applied)
        guard let content = snapshot.content,
              let baseline = try IOSClipboard.stage(content, in: eng, copyID: snapshot.version.copyID, maxTextBytes: Self.maxTextBytes) else {
          IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
          return nil
        }
        defer { try? eng.releaseContent(baseline) }
        let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
        guard current == snapshot.version else {
          IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
          if current != nil {
            if autoSyncEnabled { captureSystemClipboardIfNeeded() }
          } else {
            retainUnconfirmedClipboardWriteLocked(nil)
          }
          return nil
        }
        try clipboardObservation.reportApplied(eng, token: token, leaseID: baseline, version: snapshot.version)
        lastClipboardVersion = snapshot.version
        unconfirmedClipboardWrite = nil
        if case .text = content { return false }
        return true
      }
    } catch {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "internal", outcome: "failed")
    }
    return nil
  }

  // MARK: - Live History Loading & Snapshot Mirroring

  private func scheduleHistoryRefresh(delay: TimeInterval) {
    refreshWorkItem?.cancel()
    guard let gen = activeGeneration else { return }
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.activeGeneration == gen, let eng = self.engine else { return }
      self.refreshHistoryLocked(eng)
    }
    refreshWorkItem = work
    queue.asyncAfter(deadline: .now() + delay, execute: work)
  }

  private func refreshHistoryLocked(_ eng: MobileEngine) {
    guard engine === eng else { return }
    store.ensureMediaDirs()
    guard let thumbsDir = store.thumbnailsDir, let imgsDir = store.imagesDir else { return }

    // Refresh device name map from Engine state.
    var stateErr: NSError?
    let stateJSON = eng.getState(&stateErr)
    if stateErr == nil,
       let data = stateJSON.data(using: .utf8),
       let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
      if let selfObj = obj["self"] as? [String: Any],
         let name = selfObj["name"] as? String, !name.isEmpty {
        selfDeviceName = name
      }
      if let devices = obj["devices"] as? [[String: Any]] {
        for d in devices {
          if let id = d["id"] as? String {
            let name = (d["name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
              ?? (d["reported_name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
              ?? String(id.prefix(8))
            deviceNames[id] = name
          }
        }
      }
    }

    var listErr: NSError?
    let recentJSON = eng.listKeyboardHistory(Self.maxItems, pinned: false, error: &listErr)
    guard listErr == nil,
          let recentData = recentJSON.data(using: .utf8),
          let recentObj = try? JSONSerialization.jsonObject(with: recentData) as? [String: Any] else { return }

    let historyRevision = (recentObj["history_revision"] as? String) ?? "0"
    let recentItems = (recentObj["items"] as? [[String: Any]]) ?? []

    var pinErr: NSError?
    let pinnedJSON = eng.listKeyboardHistory(25, pinned: true, error: &pinErr)
    let pinnedItems: [[String: Any]] = {
      guard pinErr == nil,
            let d = pinnedJSON.data(using: .utf8),
            let o = try? JSONSerialization.jsonObject(with: d) as? [String: Any],
            let arr = o["items"] as? [[String: Any]] else { return [] }
      return arr
    }()

    var seen = Set<String>()
    var merged: [[String: Any]] = []
    for raw in recentItems {
      if let id = raw["id"] as? String, !seen.contains(id) {
        seen.insert(id)
        merged.append(raw)
      }
    }
    for raw in pinnedItems where merged.count < Self.maxItems + 15 {
      if let id = raw["id"] as? String, !seen.contains(id) {
        seen.insert(id)
        merged.append(raw)
      }
    }

    let nowMs = Int64(Date().timeIntervalSince1970 * 1000)
    var items: [KeyboardClipItem] = []
    var keepThumbs = Set<String>()
    var keepImages = Set<String>()
    var imageCount = 0
    let fm = FileManager.default

    for raw in merged {
      guard engine === eng else { return }
      guard items.count < Self.maxItems,
            let id = raw["id"] as? String,
            let kind = raw["kind"] as? String else { continue }

      if let expiresAt = (raw["expires_at_ms"] as? NSNumber)?.int64Value, expiresAt > 0, expiresAt < nowMs {
        continue
      }

      let revision = String(describing: raw["revision"] ?? "1")
      let lastSeenAtMs = (raw["last_seen_at_ms"] as? NSNumber)?.int64Value
        ?? (raw["created_at_ms"] as? NSNumber)?.int64Value ?? nowMs
      let tags = (raw["tags"] as? [String]) ?? []
      let pinned = tags.contains("pinned")
      let deviceName = resolveDeviceName(raw: raw)

      if kind == "image" || kind == "files" {
        guard imageCount < Self.maxImages else { continue }
        var expErr: NSError?
        let expJSON = eng.exportHistoryImagePreview(id, error: &expErr)
        guard expErr == nil,
              let expData = expJSON.data(using: .utf8),
              let expObj = try? JSONSerialization.jsonObject(with: expData) as? [String: Any],
              let srcPath = expObj["path"] as? String else { continue }

        let srcURL = URL(fileURLWithPath: srcPath)
        let partObj = expObj["part"] as? [String: Any]
        let mime = (partObj?["mime"] as? String) ?? "image/png"
        let rawName = (partObj?["name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        let safeID = safeFileStem(id)
        let ext = imageExtension(for: mime, fallbackName: rawName)
        let displayName = rawName ?? "图片.\(ext)"

        let thumbName = "\(safeID).jpg"
        let thumbDest = thumbsDir.appendingPathComponent(thumbName)
        let dims = generateThumbnailIfNeeded(from: srcURL, to: thumbDest, maxPixel: Self.thumbnailMaxPixel)
        guard fm.fileExists(atPath: thumbDest.path) else { continue }
        keepThumbs.insert(thumbName)

        let imgName = "\(safeID).\(ext)"
        let imgDest = imgsDir.appendingPathComponent(imgName)
        var copiedImageName: String? = nil
        if let sizeVal = (try? srcURL.resourceValues(forKeys: [.fileSizeKey]))?.fileSize,
           Int64(sizeVal) <= Int64(Self.maxCaptureImageBytes) {
          if !fm.fileExists(atPath: imgDest.path) {
            try? fm.copyItem(at: srcURL, to: imgDest)
            try? fm.setAttributes([.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: imgDest.path)
          }
          if fm.fileExists(atPath: imgDest.path) {
            copiedImageName = imgName
            keepImages.insert(imgName)
          }
        }

        let formatLabel = ext.uppercased()
        let metaText = dims.map { "\($0.width) × \($0.height) · \(formatLabel)" } ?? formatLabel
        items.append(KeyboardClipItem(
          id: id,
          revision: revision,
          kind: .image,
          title: displayName,
          insertText: nil,
          fullText: nil,
          subtitle: nil,
          domain: nil,
          imageMeta: metaText,
          thumbnailFile: thumbName,
          imageFile: copiedImageName,
          deviceName: deviceName,
          createdAtMs: lastSeenAtMs,
          pinned: pinned
        ))
        imageCount += 1
        continue
      }

      var textErr: NSError?
      let prevJSON = eng.readHistoryTextPreview(id, maxBytes: Self.maxInsertTextBytes, error: &textErr)
      guard textErr == nil,
            let prevData = prevJSON.data(using: .utf8),
            let prevObj = try? JSONSerialization.jsonObject(with: prevData) as? [String: Any],
            let rawText = prevObj["text"] as? String else { continue }

      let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
      guard !trimmed.isEmpty, !trimmed.hasPrefix("unic-pair:") else { continue }

      let classified = classifyText(rawText: rawText, trimmed: trimmed)
      items.append(KeyboardClipItem(
        id: id,
        revision: revision,
        kind: classified.kind,
        title: classified.title,
        insertText: classified.insertText,
        fullText: String(rawText.prefix(Self.maxFullTextChars)),
        subtitle: classified.subtitle,
        domain: classified.domain,
        imageMeta: nil,
        thumbnailFile: nil,
        imageFile: nil,
        deviceName: deviceName,
        createdAtMs: lastSeenAtMs,
        pinned: pinned
      ))
    }

    guard engine === eng else { return }
    store.saveSnapshot(
      items: items,
      historyRevision: historyRevision,
      selfDeviceName: selfDeviceName,
      keepThumbs: keepThumbs,
      keepImages: keepImages
    )

    let captured = items
    Task { @MainActor [weak self] in
      self?.onItemsUpdated?(captured)
    }
  }

  // MARK: - Classification & Media Helpers

  private struct ClassifiedText {
    let kind: KeyboardItemKind
    let title: String
    let insertText: String
    let subtitle: String?
    let domain: String?
  }

  private func classifyText(rawText: String, trimmed: String) -> ClassifiedText {
    if let otp = extractOTP(from: trimmed) {
      let hint = (trimmed == otp.code || trimmed.replacingOccurrences(of: " ", with: "") == otp.code)
        ? "验证码 · 点按填入"
        : otp.hint
      return ClassifiedText(kind: .otp, title: otp.code, insertText: otp.code, subtitle: hint, domain: nil)
    }
    if !trimmed.contains("\n"),
       (trimmed.hasPrefix("http://") || trimmed.hasPrefix("https://")),
       let url = URL(string: trimmed),
       let host = url.host, !host.isEmpty {
      let cleanDomain = host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
      let pathSummary = url.path.isEmpty || url.path == "/" ? cleanDomain : "\(cleanDomain)\(url.path)"
      return ClassifiedText(
        kind: .url,
        title: String(pathSummary.prefix(Self.maxTitleChars)),
        insertText: trimmed,
        subtitle: trimmed,
        domain: cleanDomain
      )
    }
    let compactTitle = trimmed.replacingOccurrences(of: "\r\n", with: "\n").prefix(Self.maxTitleChars)
    return ClassifiedText(kind: .text, title: String(compactTitle), insertText: rawText, subtitle: nil, domain: nil)
  }

  private func extractOTP(from trimmed: String) -> (code: String, hint: String)? {
    guard trimmed.count <= 240 else { return nil }
    let stripped = trimmed.replacingOccurrences(of: " ", with: "").replacingOccurrences(of: "-", with: "")
    if stripped.count == 6, stripped.allSatisfy({ $0.isASCII && $0.isNumber }), trimmed.count <= 7 {
      return (stripped, "6 位验证码")
    }
    let lower = trimmed.lowercased()
    let keywords = [
      "验证码", "认证码", "校验码", "动态码", "安全码", "取件码", "确认码",
      "verification code", "security code", "passcode", "one-time",
      "otp", "2fa", "auth code", "login code", "sign-in code", "signin code"
    ]
    guard keywords.contains(where: { lower.contains($0) }) else { return nil }
    let pattern = "(?<![0-9A-Za-z])([0-9]{4,8})(?![0-9A-Za-z])"
    guard let regex = try? NSRegularExpression(pattern: pattern) else { return nil }
    let matches = regex.matches(in: trimmed, range: NSRange(trimmed.startIndex..., in: trimmed))
    var chosen: String?
    for match in matches {
      guard let r = Range(match.range(at: 1), in: trimmed) else { continue }
      let candidate = String(trimmed[r])
      if candidate.count == 6 { chosen = candidate; break }
      if chosen == nil { chosen = candidate }
    }
    guard let code = chosen else { return nil }
    var senderPrefix = ""
    if let open = trimmed.firstIndex(of: "【"), let close = trimmed.firstIndex(of: "】"), open < close {
      let inner = trimmed[trimmed.index(after: open)..<close]
      if !inner.isEmpty && inner.count <= 24 { senderPrefix = "\(inner) " }
    }
    return (code, "\(senderPrefix)验证码 · 自动提取")
  }

  private func resolveDeviceName(raw: [String: Any]) -> String {
    if let origin = raw["origin"] as? [String: Any],
       let originKind = origin["kind"] as? String {
      if originKind == "remote_device", let devID = origin["device_id"] as? String {
        return deviceNames[devID] ?? String(devID.prefix(8))
      }
      if originKind == "external" { return "外部渠道" }
      if originKind == "migration" { return "v1 迁移" }
    }
    if let srcApp = raw["source_application"] as? [String: Any],
       let appName = srcApp["name"] as? String, !appName.isEmpty {
      return appName
    }
    return selfDeviceName
  }

  private func safeFileStem(_ id: String) -> String {
    let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_"))
    return String(id.unicodeScalars.map { allowed.contains($0) ? Character($0) : "_" }.prefix(80))
  }

  private func imageExtension(for mime: String, fallbackName: String?) -> String {
    switch mime.lowercased() {
    case "image/jpeg", "image/jpg": return "jpg"
    case "image/heic": return "heic"
    case "image/heif": return "heif"
    case "image/tiff": return "tiff"
    case "image/webp": return "webp"
    case "image/gif": return "gif"
    case "image/png": return "png"
    default:
      if let name = fallbackName {
        let ext = URL(fileURLWithPath: name).pathExtension.lowercased()
        if !ext.isEmpty && ext.count <= 5 { return ext }
      }
      return "png"
    }
  }

  private func generateThumbnailIfNeeded(from srcURL: URL, to destURL: URL, maxPixel: Int) -> (width: Int, height: Int)? {
    guard let source = CGImageSourceCreateWithURL(srcURL as CFURL, nil) else { return nil }
    var dims: (width: Int, height: Int)?
    if let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
       let w = props[kCGImagePropertyPixelWidth] as? Int,
       let h = props[kCGImagePropertyPixelHeight] as? Int,
       w > 0, h > 0 {
      dims = (w, h)
    }
    if !FileManager.default.fileExists(atPath: destURL.path) {
      let options: [CFString: Any] = [
        kCGImageSourceCreateThumbnailFromImageAlways: true,
        kCGImageSourceCreateThumbnailWithTransform: true,
        kCGImageSourceThumbnailMaxPixelSize: maxPixel,
        kCGImageSourceShouldCacheImmediately: true,
      ]
      if let cgThumb = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) {
        let uiImg = UIImage(cgImage: cgThumb)
        if let jpeg = uiImg.jpegData(compressionQuality: 0.78) {
          try? store.writeAtomic(data: jpeg, to: destURL)
        }
      }
    }
    return dims
  }

  // MARK: - MainActor Emitters

  private func emitState(_ state: ConnectionState, generation: UInt64? = nil) {
    let gen = generation ?? activeGeneration
    Task { @MainActor [weak self] in
      guard let self, self.visibilityLock.withLock({ self.visibleGeneration == gen }) else { return }
      self.onStateChanged?(state)
    }
  }

  private func emitToast(_ text: String) {
    Task { @MainActor [weak self] in
      self?.onToast?(text)
    }
  }

  private func emitSendBatch(_ batch: KeyboardSendBatchState?) {
    Task { @MainActor [weak self] in
      self?.onSendBatchUpdated?(batch)
    }
  }
}
