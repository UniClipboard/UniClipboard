import Network
import UIKit
import os
import UnicCore

enum ForegroundEngineOpen: Error {
  case deferred
}

// UIKit may expire the assertion while the Engine queue is busy closing.
final class UnicBackgroundTask: @unchecked Sendable {
  let lock = NSLock()
  var identifier: UIBackgroundTaskIdentifier = .invalid
  private var ended = false

  var isAvailable: Bool {
    lock.withLock { !ended && identifier != .invalid }
  }

  @MainActor
  func begin(name: String, onExpiration: @escaping () -> Void = {}) {
    let taskID = UIApplication.shared.beginBackgroundTask(withName: name) { [weak self] in
      self?.end()
      onExpiration()
    }
    let endImmediately = lock.withLock {
      guard !ended else { return true }
      identifier = taskID
      return false
    }
    if endImmediately && taskID != .invalid {
      UIApplication.shared.endBackgroundTask(taskID)
    }
  }

  func end() {
    let taskID = lock.withLock {
      ended = true
      let taskID = identifier
      identifier = .invalid
      return taskID
    }
    guard taskID != .invalid else { return }
    if Thread.isMainThread {
      MainActor.assumeIsolated { UIApplication.shared.endBackgroundTask(taskID) }
    } else {
      DispatchQueue.main.async {
        UIApplication.shared.endBackgroundTask(taskID)
      }
    }
  }
}

struct UnicModuleException: Error {
  let code: String
  init(_ value: String) {
    code = value.hasPrefix("[unic:") ? String(value.dropFirst(6).prefix(while: { $0 != "]" })) : "internal"
  }
}

func formatGoError(_ error: Error) -> String {
  let raw = error.localizedDescription
  if let data = raw.data(using: .utf8),
     let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
     let code = obj["code"] as? String {
    return "[unic:\(code)] \(raw)"
  }
  let fallback = ["code": "internal", "message": "operation failed"]
  let fallbackData = (try? JSONSerialization.data(withJSONObject: fallback)) ?? Data()
  let fallbackJSON =
    String(data: fallbackData, encoding: .utf8) ?? "{\"code\":\"internal\",\"message\":\"operation failed\"}"
  return "[unic:internal] \(fallbackJSON)"
}

func callGoString(_ body: (NSErrorPointer) -> String) throws -> String {
  var err: NSError?
  let result = body(&err)
  if let err = err {
    throw UnicModuleException(formatGoError(err))
  }
  return result
}

// engineQueue serializes Engine state. foregroundLock protects admission and
// cancellation tokens across queues. AppState installs onEvent before publishing
// the host, and the main actor owns the UIKit coordinators.
public final class EngineHost: NSObject, @unchecked Sendable {
  let engineQueue = DispatchQueue(label: "app.uniclipboard.engine", qos: .userInitiated)
  let keyboardBridge = KeyboardBridge()
  let resourceCollector = ResourcePowerCollector()
  let metricKitSubscriber = MetricKitSubscriber()
  let smoothnessMonitor = SmoothnessMonitor()
  var keyboardSyncWorkItem: DispatchWorkItem?
  var engine: MobileEngine?
  var closingEngine: MobileEngine?
  var pendingEngineInitializations: [(deviceName: String?, promise: HostReply)] = []
  var setupSession: MobileMigrationSession?
  var migrationToken: MobileCancelToken?
  var pathMonitor: NWPathMonitor?
  var lastNetworkPathSignature: String?
  // Touched only on engineQueue.
  var networkChangeWorkItem: DispatchWorkItem?
  var lastNetworkChangeNotifyUptime: TimeInterval?
  // A burst of path updates collapses into one trailing notification, and
  // notifications are spaced out so each full probe/redial can settle.
  static let networkChangeDebounce: TimeInterval = 1.5
  static let networkChangeMinInterval: TimeInterval = 8
  @MainActor var activeMediaPicker: MediaPickerCoordinator?
  var automaticCapture = true
  @MainActor var activePickerCoordinator: DocumentPickerCoordinator?
  var securityScopedSetupURL: URL?

  var clipboardObservation = IOSClipboardObservation()
  var clipboardReadAvailable = false
  var unconfirmedClipboardWrite: IOSClipboard.UnconfirmedWrite?
  var lastProbedPasteboardMetadata: IOSClipboard.Metadata?
  var lastObservedPasteboardVersion: IOSClipboard.Version?
  var localClipboardChanged = false
  var shareSessionActive = false
  var deferredShareIDs = Set<String>()
  var offeredShareIDs = Set<String>()
  var shareReceipts = Set<String>()
  var manualClipboardChangeCount: Int?
  var shareExitProbePending = false
  var initialClipboardProbeReady: Bool = false
  let foregroundLock = NSLock()
  var foregroundGeneration: UInt64 = 0
  var foregroundActive = false
  var startupToken: MobileCancelToken?
  var foregroundAdmission: UInt64? {
    foregroundLock.withLock { foregroundActive ? foregroundGeneration : nil }
  }
  var isForeground: Bool { foregroundAdmission != nil }
  var outgoingShareActive = false
  var pasteboardObserver: NSObjectProtocol?
  var engineShouldResumeOnForeground: Bool = false
  var lastInitDeviceName: String?
  var legacyDataMigrated: Bool = false
  var backgroundTask: UnicBackgroundTask?
  var bgDrainWorkItem: DispatchWorkItem?
  struct SendSubmission: Decodable {
    let operationId: String
    let requestId, historyId: String?
  }
  struct TrackedSend {
    let submission: SendSubmission
    let resend: Bool
    var operation: SendOperation?
    var released = false
    var id: String { submission.operationId }
    var ended: Bool { released || operation?.done == true }
  }
  var trackedSends: [TrackedSend] = []
  private static let bgDrainMaxSeconds: TimeInterval = 25
  static let bgDrainPollSeconds: TimeInterval = 0.35
  private static let bgCloseReserveSeconds: TimeInterval = 5
  private static let bgSnapshotBudgetSeconds: TimeInterval = 0.25
  static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "EngineLifecycle")

  struct PendingCloudLogin {
    let request: String
    let promise: HostReply
    let deadline: DispatchTime
    let timeout: DispatchWorkItem
  }

  var cloudRevision: UInt64 = 0
  var pendingCloudLogin: PendingCloudLogin?
  static let cloudLoginForegroundWaitSeconds: TimeInterval = 10
  static let cloudLoginForegroundTimeoutError =
    "[unic:timeout] {\"code\":\"timeout\",\"message\":\"timed out waiting for the app to return to the foreground\"}"

  // One host owns the profile, queue and lifecycle for the lifetime of the app.
  var onEvent: ((String, [String: Any]) -> Void)?

  func sendEvent(_ name: String, _ body: [String: Any]) {
    onEvent?(name, body)
  }

  func queued<T>(_ operation: @escaping () throws -> T) async throws -> T {
    try await withCheckedThrowingContinuation { result in
      engineQueue.async { result.resume(with: Result { try operation() }) }
    }
  }

  func withEngine<T>(_ operation: @escaping (MobileEngine) throws -> T) async throws -> T {
    try await queued { try operation(self.requireEngine()) }
  }

  private func setForegroundAdmission(_ active: Bool) -> UInt64? {
    let transition: (UInt64, MobileCancelToken?)? = foregroundLock.withLock {
      guard foregroundActive != active else { return nil }
      foregroundGeneration &+= 1
      foregroundActive = active
      return (foregroundGeneration, active ? nil : startupToken)
    }
    transition?.1?.cancel()
    return transition?.0
  }

  func checkForegroundAdmission(_ generation: UInt64) throws {
    guard foregroundAdmission == generation else { throw ForegroundEngineOpen.deferred }
  }

  func resolvePendingEngineInitializationsLocked() {
    while isForeground, let pending = pendingEngineInitializations.first {
      UnicStartup.phase("engine")
      do {
        let snapshot = try openEngineInternal(deviceName: pending.deviceName, retryOnInUse: true)
        pendingEngineInitializations.removeFirst()
        UnicStartup.phase("history")
        pending.promise.resolve(snapshot)
      } catch ForegroundEngineOpen.deferred {
        // Leave startup pending for the next active lifecycle callback.
        return
      } catch {
        pendingEngineInitializations.removeFirst()
        pending.promise.reject(error)
      }
    }
  }

  func appBecameActive() {
    guard let generation = setForegroundAdmission(true) else { return }
    engineQueue.async { [self] in
      guard foregroundAdmission == generation else { return }
      deferredShareIDs.removeAll()
      _ = isShareSessionActiveLocked()
      endBackgroundTaskLocked()
      resolvePendingEngineInitializationsLocked()
      guard foregroundAdmission == generation else { return }
      let eng: MobileEngine
      do {
        eng = try requireEngine()
      } catch {
        settlePendingCloudLogin(.failure(error))
        return
      }
      guard foregroundAdmission == generation else { return }
      resourceCollector.notifyLifecycleTransition(appState: "foreground", engine: eng)
      startNetworkMonitor()
      startPasteboardObserver()
      updateHostCapabilities(eng, foreground: true)
      try? eng.setRuntimeState("active")
      if keyboardBridge.drainPendingActions(engine: eng) > 0 {
        scheduleKeyboardSnapshotPublish(delay: 0.1)
      } else {
        scheduleKeyboardSnapshotPublish(delay: 0.4)
      }
      probePasteboardIfNeededLocked(consumeShortcutRequest: true)
      settlePendingCloudLogin(.success(eng))
      sendEvent("onIncomingShare", [:])
    }
  }

  @MainActor
  func appEnteredBackground() {
    guard setForegroundAdmission(false) != nil else { return }
    let task = UnicBackgroundTask()
    task.begin(name: "unic-engine-release") { [weak self, weak task] in
      guard let self, let task else { return }
      self.engineQueue.async { [self] in
        guard self.backgroundTask === task else { return }
        if self.isForeground {
          self.endBackgroundTaskLocked()
        } else {
          self.finishBackgroundReleaseLocked()
        }
      }
    }
    let remaining = UIApplication.shared.backgroundTimeRemaining
    let grace = min(Self.bgDrainMaxSeconds, max(0, remaining - Self.bgCloseReserveSeconds))
    let deadline: DispatchTime = .now() + grace
    engineQueue.async { [self] in
      self.endBackgroundTaskLocked()
      self.localClipboardChanged = false
      guard !self.isForeground else {
        task.end()
        return
      }
      self.backgroundTask = task
      self.resourceCollector.notifyLifecycleTransition(appState: "background", engine: nil)
      self.clipboardObservation = IOSClipboardObservation()
      self.stopPasteboardObserver()
      self.stopNetworkMonitor()
      let snapshotPending = self.keyboardSyncWorkItem != nil
      self.keyboardSyncWorkItem?.cancel()
      self.keyboardSyncWorkItem = nil
      if snapshotPending, let eng = self.engine {
        let snapshotDeadline = min(deadline, .now() + Self.bgSnapshotBudgetSeconds)
        // Preserve the last complete snapshot if the short refresh cannot finish.
        _ = try? self.keyboardBridge.publishSnapshot(engine: eng, includeMaintenance: false) {
          task.isAvailable && !self.isForeground && .now() < snapshotDeadline
        }
      }
      if let eng = self.engine, task.isAvailable, .now() < deadline, eng.hasActiveSends() {
        self.updateHostCapabilities(eng, foreground: false)
        self.refreshBackgroundSendsLocked(eng)
        self.scheduleBackgroundDrainPollLocked(eng: eng, deadline: deadline)
        return
      }
      self.finishBackgroundReleaseLocked()
    }
  }
}
