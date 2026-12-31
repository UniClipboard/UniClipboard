import UIKit
import UnicCore

extension EngineHost {
  func openEngineInternal(deviceName: String?, retryOnInUse: Bool) throws -> String {
    guard let generation = foregroundAdmission else { throw ForegroundEngineOpen.deferred }
    try checkEngineReleased()
    if let existing = self.engine {
      return try callGoString { existing.getState($0) }
    }
    let token = MobileNewCancelToken()
    try foregroundLock.withLock {
      guard foregroundActive && foregroundGeneration == generation else {
        throw ForegroundEngineOpen.deferred
      }
      startupToken = token
    }
    defer { foregroundLock.withLock { startupToken = nil } }

    let dataDir = try self.dataDirectoryPath()
    let cacheDir = try self.cacheDirectoryPath()

    let (resolvedName, deviceKind) = deviceIdentity(deviceName)
    let cfgJSON = try engineConfiguration(
      dataDir: dataDir, cacheDir: cacheDir, resolvedName: resolvedName, deviceKind: deviceKind)
    let eng = try createEngine(cfgJSON, generation: generation, retryOnInUse: retryOnInUse)
    let sink = EngineEventBridge(self)
    do {
      try checkForegroundAdmission(generation)
      let snapshotJSON = try callGoString { eng.subscribeHost(sink, error: $0) }
      eng.setHostResourceProvider(self.resourceCollector)
      try eng.setRuntimeState("active")
      try checkForegroundAdmission(generation)
      try eng.start(token)
      try foregroundLock.withLock {
        guard foregroundActive && foregroundGeneration == generation else {
          throw ForegroundEngineOpen.deferred
        }
        self.engine = eng
        self.lastInitDeviceName = resolvedName
        self.engineShouldResumeOnForeground = true
      }
      startObservers(eng, cacheDir: cacheDir)
      let latest = try callGoString { eng.getState($0) }
      return latest.isEmpty ? snapshotJSON : latest
    } catch {
      if self.engine === eng {
        self.shutdownEngineInternal(keepResumeIntent: true)
      } else {
        self.closeOwnedEngineLocked(eng)
      }
      try checkForegroundAdmission(generation)
      if let error = error as? UnicModuleException { throw error }
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func deviceIdentity(_ deviceName: String?) -> (String, String) {
    DispatchQueue.main.sync {
      let candidate = deviceName?.trimmingCharacters(in: .whitespacesAndNewlines)
      let name = (candidate?.isEmpty == false) ? candidate! : UIDevice.current.name
      let kind: String
      switch UIDevice.current.userInterfaceIdiom {
      case .phone:
        kind = "phone"
      case .pad:
        kind = "tablet"
      default:
        kind = "unknown"
      }
      return (name, kind)
    }
  }

  private func engineConfiguration(
    dataDir: String, cacheDir: String, resolvedName: String, deviceKind: String
  ) throws -> String {
    var cfg: [String: Any] = [
      "data_dir": dataDir,
      "cache_dir": cacheDir,
      "device_name": resolvedName,
      "device_info": [
        "kind": deviceKind,
        "os": "ios"
      ],
      "foreground": isForeground,
      "host_capabilities": hostCapabilities(foreground: true)
    ]
    if let rawDerp = mobileLaunchOverride("UNIC_TAILCAT_DERP_MAP_URL"),
       let url = URL(string: rawDerp),
       let scheme = url.scheme?.lowercased(),
       scheme == "http" || scheme == "https",
       let host = url.host?.lowercased(),
      host == "localhost" || host == "127.0.0.1" || host.hasPrefix("10.") || host.hasPrefix("192.168.")
        || host.hasPrefix("172.") {
      cfg["derp_map_url"] = rawDerp
    }
    let cfgData = try JSONSerialization.data(withJSONObject: cfg)
    let cfgJSON = String(data: cfgData, encoding: .utf8) ?? "{}"
    return cfgJSON
  }

  private func createEngine(_ cfgJSON: String, generation: UInt64, retryOnInUse: Bool) throws -> MobileEngine {
    var created: MobileEngine?
    var lastErr: NSError?
    let maxAttempts = retryOnInUse ? 30 : 1
    for attempt in 0..<maxAttempts {
      try checkForegroundAdmission(generation)
      var newErr: NSError?
      MobileRegisterLANBrowser(LANBrowserHost())
      if let eng = MobileNewEngine(cfgJSON, &newErr) {
        created = eng
        break
      }
      lastErr = newErr
      let raw = newErr?.localizedDescription ?? ""
      if retryOnInUse && raw.contains("\"in_use\"") && attempt + 1 < maxAttempts {
        Thread.sleep(forTimeInterval: 0.05)
        continue
      }
      break
    }
    guard let eng = created else {
      try checkForegroundAdmission(generation)
      if let lastErr = lastErr {
        throw UnicModuleException(formatGoError(lastErr))
      }
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"new engine failed\"}")
    }
    return eng
  }

  private func startObservers(_ eng: MobileEngine, cacheDir: String) {
    self.resourceCollector.notifyLifecycleTransition(appState: "foreground", engine: nil)
    var telemetryEnabled = false
    if let tJSON = try? callGoString({ eng.getTelemetryState($0) }),
       let tData = tJSON.data(using: .utf8),
       let tObj = try? JSONSerialization.jsonObject(with: tData) as? [String: Any],
       let cfgEnabled = tObj["configured_enabled"] as? Bool {
      telemetryEnabled = cfgEnabled
    }
    self.metricKitSubscriber.attach(
      engine: eng, queue: self.engineQueue, cacheDir: cacheDir, telemetryEnabled: telemetryEnabled)
    self.clipboardObservation = IOSClipboardObservation()
    self.startNetworkMonitor()
    self.startPasteboardObserver()
    if self.keyboardBridge.drainPendingActions(engine: eng) > 0 {
      self.scheduleKeyboardSnapshotPublish(delay: 0.1)
    } else {
      self.scheduleKeyboardSnapshotPublish(delay: 0.25)
    }
  }

  func requireEngine() throws -> MobileEngine {
    guard isForeground else {
      throw UnicModuleException(
        "[unic:suspended] {\"code\":\"suspended\",\"message\":\"engine is unavailable in the background\"}")
    }
    if let eng = engine {
      return eng
    }
    if engineShouldResumeOnForeground {
      do {
        _ = try openEngineInternal(deviceName: lastInitDeviceName, retryOnInUse: true)
      } catch ForegroundEngineOpen.deferred {
        throw UnicModuleException(
          "[unic:suspended] {\"code\":\"suspended\",\"message\":\"engine is unavailable in the background\"}")
      }
      self.sendEvent("onEngineResync", ["reason": "reopened"])
      if let reopened = engine {
        return reopened
      }
    }
    throw UnicModuleException(
      "[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"engine is not initialized\"}")
  }
}
