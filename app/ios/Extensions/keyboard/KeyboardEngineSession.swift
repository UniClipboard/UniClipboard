import Foundation
import Network
import os
import UIKit
import UnicCore

/// Manages the iOS Keyboard Extension's time-sliced Go Engine instance (0035):
/// - Opens the shared App Group DataDir with memory-constrained GC (`GOGC=25, GOMEMLIMIT=18MB`)
///   and `extension_mode: true` (skipping external link preview fetches).
/// - Smoothly degrades to snapshot mode if the main app holds `unic.lock` in the foreground.
/// - Auto-captures system clipboard (text + bounded images) and flushes pre-connect captures
///   as soon as trusted peers transition to `connected`.
/// - Receives remote items in real time, refreshes the keyboard card list, and automatically
///   writes received content to `UIPasteboard.general` with cross-process anti-loopback.
final class KeyboardEngineSession: ExtensionSendHost {
  enum ConnectionState: Equatable {
    case idle
    case connecting
    case connected(peerCount: Int)
    case degraded
    case error
  }

  struct PendingFlush {
    let historyID: String
    var dispatchedDeviceIDs: Set<String>
  }

  struct ActiveSendBatch {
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

  static let maxTextBytes = 4 * 1024 * 1024
  static let maxCaptureImageBytes = 4 * 1024 * 1024
  static let maxReceiveImageBytes = 8 * 1024 * 1024
  static let maxCaptureImagePixel: CGFloat = 2048
  static let maxPendingFlushItems = 10
  static let sendOfflineGraceSeconds: TimeInterval = 5.5
  private static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "keyboard-lifecycle")

  let store: KeyboardSnapshotStore
  let queue = DispatchQueue(label: "app.uniclipboard.keyboard.engine", qos: .userInitiated)
  private let resourceCollector = KeyboardResourceCollector()
  // View callbacks revoke admission without waiting for work on the Engine queue.
  private let visibilityLock = NSLock()
  private var nextGeneration: UInt64 = 0
  private var visibleGeneration: UInt64?
  private var startupToken: MobileCancelToken?
  private var _isLive = false
  private var ownedEngine: MobileEngine?
  var activeGeneration: UInt64?
  var pathMonitor: NWPathMonitor?
  var lastNetworkPathSignature: String?
  var refreshWorkItem: DispatchWorkItem?
  var sendGraceWorkItem: DispatchWorkItem?
  var autoSyncEnabled = true
  var strings = KeyboardStrings()

  var seenReceiptIDs = Set<String>()
  var pendingFlushes: [PendingFlush] = []
  var activeSendBatch: ActiveSendBatch?
  var sender: ExtensionSender?
  var manualSends: [UUID: Task<Void, Never>] = [:]
  var trustedDeviceOrder: [String] = []
  var clipboardObservation = IOSClipboardObservation()
  var lastClipboardVersion: IOSClipboard.Version?
  var lastFailedClipboardVersion: IOSClipboard.Version?
  var unconfirmedClipboardWrite: IOSClipboard.UnconfirmedWrite?
  var selfDeviceName = "iPhone"
  var deviceNames: [String: String] = [:]

  var onStateChanged: (@MainActor (ConnectionState, [ExtensionDevice]?) -> Void)?
  var onItemsUpdated: (@MainActor ([KeyboardClipItem]) -> Void)?
  var onToast: (@MainActor (String) -> Void)?
  var onSendBatchUpdated: (@MainActor (KeyboardSendBatchState?) -> Void)?

  init(store: KeyboardSnapshotStore) {
    self.store = store
  }

  var isLive: Bool {
    visibilityLock.withLock { _isLive }
  }

  var engine: MobileEngine? {
    guard let activeGeneration, isVisible(activeGeneration) else { return nil }
    return ownedEngine
  }

  func isVisible(_ generation: UInt64) -> Bool {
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
      self.openSession(generation: gen)
    })
  }

  private func openSession(generation gen: UInt64) {
    // A failed close retains the old instance and blocks a new open.
    guard self.ownedEngine == nil else {
      self.emitState(.degraded, generation: gen)
      return
    }

    let eng: MobileEngine
    do {
      eng = try ExtensionEngine.open(for: .keyboard) { self.isVisible(gen) }
    } catch is CancellationError {
      return
    } catch let failure as ExtensionEngine.Failure where failure != .unavailable {
      self.emitState(.degraded, generation: gen)
      return
    } catch {
      self.emitState(.error, generation: gen)
      return
    }
    self.ownedEngine = eng
    guard self.isVisible(gen) else {
      self.closeOwnedEngine()
      return
    }
    resetSession(eng)
    let sink = makeEventSink(generation: gen)
    var subErr: NSError?
    _ = eng.subscribe(sink, error: &subErr)
    if subErr != nil {
      self.resourceCollector.resetOnSuspension()
      self.closeOwnedEngine()
      self.emitState(.error, generation: gen)
      return
    }
    activateSession(eng, sink: sink, generation: gen)
  }

  private func resetSession(_ eng: MobileEngine) {
    // Snapshot already-existing receipts so we only auto-apply items arriving during this active session.
    self.seenReceiptIDs.removeAll()
    self.pendingFlushes.removeAll()
    self.clipboardObservation = IOSClipboardObservation()
    self.lastClipboardVersion = nil
    self.activeSendBatch = nil
    self.sendGraceWorkItem?.cancel()
    self.sendGraceWorkItem = nil
    self.seedExistingReceipts(eng)
  }

  private func makeEventSink(generation gen: UInt64) -> ExtensionSender {
    return ExtensionSender(.keyboard,
      onEvent: { [weak self] eventJSON in
        self?.handleEngineEvent(eventJSON, generation: gen)
      },
      onResync: { [weak self] in
        self?.queue.async(execute: DispatchWorkItem { [weak self] in
          guard let self, self.activeGeneration == gen, self.isVisible(gen) else { return }
          self.scheduleHistoryRefresh(delay: 0.1)
          self.pollActiveSendOperationsLocked()
          self.refreshPeersAndFlush()
        })
      }
    )
  }

  private func activateSession(_ eng: MobileEngine, sink: ExtensionSender, generation gen: UInt64) {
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
    self.sender = sink
    self.activeGeneration = gen
    self.startNetworkMonitor(generation: gen)
    self.emitState(.connecting)

    self.refreshHistoryLocked(eng)
    if self.autoSyncEnabled {
      self.captureSystemClipboardIfNeeded()
    }
    self.refreshPeersAndFlush()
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
      self.sender = nil
      for task in self.manualSends.values { task.cancel() }
      self.manualSends.removeAll()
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
}

extension KeyboardEngineSession {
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

      let destination = ExtensionSender.Destination(history: historyID, device: deviceID)
      let result = try? ExtensionSender.submit(eng, to: destination,
        request: "ios-kb-retry-\(UUID().uuidString)", token: nil, source: .keyboard)
      guard var updated = self.activeSendBatch, updated.historyID == historyID else { return }
      if let opID = result?.operationId, !opID.isEmpty {
        if !updated.operationIDs.contains(opID) {
          updated.operationIDs.append(opID)
        }
        self.activeSendBatch = updated
        self.pollActiveSendOperationsLocked()
      } else if result?.syncDisposition == "no_targets" {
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

  func handleMemoryWarning() {
    queue.async {
      MobileFreeOSMemory()
    }
  }

  // MARK: - MainActor Emitters

  func emitState(_ state: ConnectionState, generation: UInt64? = nil, targets: [ExtensionDevice]? = nil) {
    let gen = generation ?? activeGeneration
    Task { @MainActor [weak self] in
      guard let self, self.visibilityLock.withLock({ self.visibleGeneration == gen }) else { return }
      self.onStateChanged?(state, targets)
    }
  }

  func emitToast(_ text: String) {
    Task { @MainActor [weak self] in
      self?.onToast?(text)
    }
  }

  func emitSendBatch(_ batch: KeyboardSendBatchState?) {
    Task { @MainActor [weak self] in
      self?.onSendBatchUpdated?(batch)
    }
  }
}
