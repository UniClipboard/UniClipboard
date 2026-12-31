import UIKit
import UnicCore
import os

extension UnicShortcutSyncCoordinator {
  func runBackgroundSync(payload: UnicShortcutSyncPayload, targetDeviceID: String?) -> UnicShortcutSyncOutcome {
    guard closingBackgroundEngine == nil else { return UnicShortcutSyncOutcome(status: .busy) }
    let task = UnicBackgroundTask()
    let startupToken = MobileNewCancelToken()
    let requestBudget: @MainActor () -> TimeInterval = {
      task.begin(name: "unic-shortcut-engine") { startupToken?.cancel() }
      let remaining = UIApplication.shared.backgroundTimeRemaining
      return max(0, min(Self.maxTotalBudgetSeconds, remaining - Self.closeReserveSeconds))
    }
    let workBudget = Thread.isMainThread
      ? MainActor.assumeIsolated { requestBudget() }
      : DispatchQueue.main.sync { requestBudget() }
    defer { task.end() }
    let deadline: DispatchTime = .now() + workBudget
    let isAvailable = { task.isAvailable && .now() < deadline }
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }

    guard let dataDir = mobileDataDirectoryCandidate() else {
      return UnicShortcutSyncOutcome(status: .notInitialized)
    }
    let dbURL = dataDir.appendingPathComponent("unic.db")
    guard FileManager.default.fileExists(atPath: dbURL.path) else {
      return UnicShortcutSyncOutcome(status: .notInitialized)
    }
    guard let cfgJSON = backgroundConfiguration(dataDir) else {
      return UnicShortcutSyncOutcome(status: .failed("invalid_config"))
    }
    let (created, sawInUse) = openBackgroundEngine(cfgJSON, isAvailable: isAvailable)
    guard let eng = created else {
      return UnicShortcutSyncOutcome(status: sawInUse ? .busy : .failed("open_engine_failed"))
    }
    defer { closeBackgroundEngine(eng) }
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }

    if let failure = startBackgroundEngine(
      eng, startupToken: startupToken, deadline: deadline, isAvailable: isAvailable) {
      return failure
    }

    if isAvailable() { self.publishTrustedDevices(engine: eng) }
    return self.commitAndWait(
      engine: eng,
      payload: payload,
      targetDeviceID: targetDeviceID,
      allowP2PConnectGrace: true,
      deadline: deadline,
      isAvailable: isAvailable
    )
  }

  private func backgroundConfiguration(_ dataDir: URL) -> String? {
    _ = Self.configureBackgroundMemoryOnce
    let cacheDir = dataDir.appendingPathComponent("shortcuts-cache", isDirectory: true)
    let attrs: [FileAttributeKey: Any] = [
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
    ]
    try? FileManager.default.createDirectory(at: cacheDir, withIntermediateDirectories: true, attributes: attrs)

    let (deviceName, deviceKind): (String, String) = {
      if Thread.isMainThread {
        return Self.currentDeviceIdentity()
      }
      return DispatchQueue.main.sync { Self.currentDeviceIdentity() }
    }()

    let cfg: [String: Any] = [
      "data_dir": dataDir.resolvingSymlinksInPath().path,
      "cache_dir": cacheDir.resolvingSymlinksInPath().path,
      "device_name": deviceName,
      "device_info": [
        "kind": deviceKind,
        "os": "ios"
      ],
      "extension_mode": true,
      "host_capabilities": [
        "read_formats": IOSClipboardFormats.read,
        "write_formats": IOSClipboardFormats.write,
        "read_files": true,
        "write_files": false,
        "observe": "unavailable",
        "apply": "unavailable"
      ]
    ]
    guard let data = try? JSONSerialization.data(withJSONObject: cfg) else { return nil }
    return String(data: data, encoding: .utf8)
  }

  private func openBackgroundEngine(
    _ cfgJSON: String, isAvailable: () -> Bool
  ) -> (engine: MobileEngine?, busy: Bool) {
    // Retry briefly on `in_use` in case the main app or keyboard extension is finishing close().
    var created: MobileEngine?
    var sawInUse = false
    for attempt in 0..<20 {
      guard isAvailable() else { return (nil, true) }
      var err: NSError?
      if let eng = MobileNewEngine(cfgJSON, &err) {
        created = eng
        break
      }
      let raw = err?.localizedDescription ?? ""
      if raw.contains("\"in_use\"") {
        sawInUse = true
        if attempt + 1 < 20 {
          Thread.sleep(forTimeInterval: 0.1)
          continue
        }
      }
      break
    }
    return (created, sawInUse)
  }

  private func startBackgroundEngine(
    _ eng: MobileEngine, startupToken: MobileCancelToken?, deadline: DispatchTime, isAvailable: () -> Bool
  ) -> UnicShortcutSyncOutcome? {
    let sink = ShortcutEngineEventBridge { _ in }
    var subErr: NSError?
    _ = eng.subscribe(sink, error: &subErr)
    if subErr != nil {
      return UnicShortcutSyncOutcome(status: .failed("subscribe_failed"))
    }
    do {
      let cancelStartup = DispatchWorkItem { startupToken?.cancel() }
      DispatchQueue.global().asyncAfter(deadline: deadline, execute: cancelStartup)
      defer { cancelStartup.cancel() }
      try eng.setRuntimeState("active")
      guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
      try eng.start(startupToken)
    } catch {
      if !isAvailable() { return UnicShortcutSyncOutcome(status: .busy) }
      return UnicShortcutSyncOutcome(status: .failed("start_failed"))
    }
    return nil
  }

  private func closeBackgroundEngine(_ eng: MobileEngine) {
    closingBackgroundEngine = eng
    let started = DispatchTime.now()
    do {
      try eng.close(nil)
      closingBackgroundEngine = nil
      let elapsed = (DispatchTime.now().uptimeNanoseconds - started.uptimeNanoseconds) / 1_000_000
      Self.lifecycleLog.notice("Shortcut Engine released in \(elapsed, privacy: .public) ms")
    } catch {
      Self.lifecycleLog.error("Shortcut Engine release could not be confirmed")
    }
  }

  private static func currentDeviceIdentity() -> (String, String) {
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
}
