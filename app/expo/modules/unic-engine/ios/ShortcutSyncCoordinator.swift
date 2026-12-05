import Foundation
import ImageIO
import UIKit
import UnicCore
import UniformTypeIdentifiers
import os

public struct UnicShortcutDevice: Codable, Sendable, Equatable {
  public let id: String
  public let name: String
  public let os: String
  public let kind: String

  public init(id: String, name: String, os: String, kind: String) {
    self.id = id
    self.name = name
    self.os = os
    self.kind = kind
  }
}

public enum UnicShortcutSyncPayload: Sendable {
  case text(String)
  case image(Data, mimeType: String)
  case file(Data, mimeType: String, fileName: String)
}

public struct UnicShortcutSyncOutcome: Sendable {
  public enum Status: Sendable, Equatable {
    case synced
    case savedLocally
    case noDevices
    case targetUnavailable
    case notInitialized
    case busy
    case emptyContent
    case tooLarge
    case failed(String)
  }

  public let status: Status
  public let targetCount: Int
  public let historyID: String?

  public init(status: Status, targetCount: Int = 0, historyID: String? = nil) {
    self.status = status
    self.targetCount = targetCount
    self.historyID = historyID
  }
}

private struct ShortcutPreferences: Codable {
  var defaultTargetDeviceID: String?
  var updatedAtMs: Int64

  enum CodingKeys: String, CodingKey {
    case defaultTargetDeviceID = "default_target_device_id"
    case updatedAtMs = "updated_at_ms"
  }
}

private struct ShortcutDevicesSnapshot: Codable {
  let version: Int
  let updatedAtMs: Int64
  let devices: [UnicShortcutDevice]

  enum CodingKeys: String, CodingKey {
    case version
    case updatedAtMs = "updated_at_ms"
    case devices
  }
}

private final class ShortcutEngineEventBridge: NSObject, MobileEventSinkProtocol, @unchecked Sendable {
  private let onEventCb: (String) -> Void

  init(onEvent: @escaping (String) -> Void) {
    self.onEventCb = onEvent
  }

  func onEvent(_ eventJSON: String?) {
    if let json = eventJSON {
      onEventCb(json)
    }
  }

  func onResyncRequired(_ reason: String?) {}
}

/// Coordinates iOS Shortcuts / App Intents clipboard sync with the shared Go Engine.
///
/// - Reuses the main app's open `MobileEngine` when the app is active in the foreground.
/// - Opens a short-lived, memory-constrained `MobileEngine` (`extension_mode: true`) on the
///   shared App Group `DataDir` when invoked silently in the background (`openAppWhenRun = false`),
///   draining active Hybrid Relay / P2P sends before cleanly releasing `unic.lock`.
public final class UnicShortcutSyncCoordinator: @unchecked Sendable {
  public static let shared = UnicShortcutSyncCoordinator()

  private static let maxTextBytes = 4 * 1024 * 1024
  private static let maxImageBytes = 8 * 1024 * 1024
  private static let maxFileBytes = 25 * 1024 * 1024
  private static let maxImagePixel: CGFloat = 2048
  private static let maxTotalBudgetSeconds: TimeInterval = 14.0
  private static let closeReserveSeconds: TimeInterval = 5.0
  private static let p2pConnectGraceSeconds: TimeInterval = 5.5
  private static let drainPollSeconds: TimeInterval = 0.2

  private static let configureBackgroundMemoryOnce: Void = {
    MobileConfigureRuntimeMemory(25, 18)
  }()

  private let stateLock = NSLock()
  private let syncQueue = DispatchQueue(label: "app.uniclipboard.shortcuts.sync", qos: .userInitiated)
  private static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "ShortcutEngineLifecycle")
  private var closingBackgroundEngine: MobileEngine?
  private weak var activeModule: UnicEngineModule?
  private var pendingForegroundClipboardSync = false

  private init() {}

  func attachModule(_ module: UnicEngineModule) {
    stateLock.lock()
    activeModule = module
    stateLock.unlock()
  }

  func detachModule(_ module: UnicEngineModule) {
    stateLock.lock()
    if activeModule === module {
      activeModule = nil
    }
    stateLock.unlock()
  }

  public func markPendingForegroundClipboardSync() {
    stateLock.lock()
    pendingForegroundClipboardSync = true
    stateLock.unlock()
  }

  public func consumePendingForegroundClipboardSync() -> Bool {
    stateLock.lock()
    let pending = pendingForegroundClipboardSync
    pendingForegroundClipboardSync = false
    stateLock.unlock()
    return pending
  }

  // MARK: - Shared App Group Metadata (Devices & Preferences)

  private func shortcutsDirectoryURL() -> URL? {
    guard let dataDir = mobileDataDirectoryCandidate() else { return nil }
    return dataDir.appendingPathComponent("shortcuts", isDirectory: true)
  }

  private func devicesSnapshotURL() -> URL? {
    shortcutsDirectoryURL()?.appendingPathComponent("devices.json", isDirectory: false)
  }

  private func preferencesURL() -> URL? {
    shortcutsDirectoryURL()?.appendingPathComponent("preferences.json", isDirectory: false)
  }

  private func ensureShortcutsDirectory() -> URL? {
    guard let dir = shortcutsDirectoryURL() else { return nil }
    let attrs: [FileAttributeKey: Any] = [
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
    ]
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: attrs)
    return dir
  }

  func publishTrustedDevices(engine: MobileEngine) {
    guard ensureShortcutsDirectory() != nil,
          let destURL = devicesSnapshotURL() else { return }
    var err: NSError?
    let raw = engine.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
      return
    }
    var devices: [UnicShortcutDevice] = []
    for item in list {
      guard let id = item["id"] as? String, !id.isEmpty else { continue }
      let trust = (item["trust"] as? String) ?? ""
      if trust != "trusted" { continue }
      let rawName = ((item["name"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
      let reportedName = ((item["reported_name"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
      let displayName = !rawName.isEmpty ? rawName : (!reportedName.isEmpty ? reportedName : id)
      let info = item["device_info"] as? [String: Any]
      let os = (info?["os"] as? String) ?? ""
      let kind = (info?["kind"] as? String) ?? ""
      devices.append(
        UnicShortcutDevice(
          id: id,
          name: displayName,
          os: os,
          kind: kind
        )
      )
    }
    let snapshot = ShortcutDevicesSnapshot(
      version: 1,
      updatedAtMs: Int64(Date().timeIntervalSince1970 * 1000),
      devices: devices
    )
    if let encoded = try? JSONEncoder().encode(snapshot) {
      try? encoded.write(to: destURL, options: .atomic)
      try? FileManager.default.setAttributes(
        [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication],
        ofItemAtPath: destURL.path
      )
    }
  }

  public func loadTrustedDevices() -> [UnicShortcutDevice] {
    guard let url = devicesSnapshotURL(),
          let data = try? Data(contentsOf: url),
          let snapshot = try? JSONDecoder().decode(ShortcutDevicesSnapshot.self, from: data) else {
      return []
    }
    return snapshot.devices
  }

  public func defaultTargetDeviceID() -> String? {
    guard let url = preferencesURL(),
          let data = try? Data(contentsOf: url),
          let prefs = try? JSONDecoder().decode(ShortcutPreferences.self, from: data) else {
      return nil
    }
    let trimmed = prefs.defaultTargetDeviceID?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return trimmed.isEmpty ? nil : trimmed
  }

  public func setDefaultTargetDeviceID(_ deviceID: String?) {
    guard ensureShortcutsDirectory() != nil,
          let destURL = preferencesURL() else { return }
    let trimmed = deviceID?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let prefs = ShortcutPreferences(
      defaultTargetDeviceID: trimmed.isEmpty ? nil : trimmed,
      updatedAtMs: Int64(Date().timeIntervalSince1970 * 1000)
    )
    if let encoded = try? JSONEncoder().encode(prefs) {
      try? encoded.write(to: destURL, options: .atomic)
      try? FileManager.default.setAttributes(
        [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication],
        ofItemAtPath: destURL.path
      )
    }
  }

  // MARK: - Sync Execution

  public func sync(payload: UnicShortcutSyncPayload, targetDeviceID: String?) -> UnicShortcutSyncOutcome {
    return syncQueue.sync {
      let resolvedTarget: String? = {
        if let explicit = targetDeviceID?.trimmingCharacters(in: .whitespacesAndNewlines), !explicit.isEmpty {
          return explicit
        }
        return self.defaultTargetDeviceID()
      }()

      // Validate payload bounds before opening any engine.
      if let earlyFailure = self.validatePayload(payload) {
        return earlyFailure
      }

      // 1. If the main app already has an active open engine, reuse it directly to avoid unic.lock contention.
      self.stateLock.lock()
      let module = self.activeModule
      self.stateLock.unlock()
      if let module,
         let outcome = module.runShortcutSyncIfEngineOpen(payload: payload, targetDeviceID: resolvedTarget) {
        return outcome
      }

      // 2. Otherwise open a short-lived background MobileEngine on the shared App Group DataDir.
      return self.runBackgroundSync(payload: payload, targetDeviceID: resolvedTarget)
    }
  }

  private func validatePayload(_ payload: UnicShortcutSyncPayload) -> UnicShortcutSyncOutcome? {
    switch payload {
    case .text(let text):
      if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return UnicShortcutSyncOutcome(status: .emptyContent)
      }
      if text.utf8.count > Self.maxTextBytes {
        return UnicShortcutSyncOutcome(status: .tooLarge)
      }
      return nil
    case .image(let data, _):
      if data.isEmpty {
        return UnicShortcutSyncOutcome(status: .emptyContent)
      }
      if data.count > Self.maxImageBytes * 2 {
        return UnicShortcutSyncOutcome(status: .tooLarge)
      }
      return nil
    case .file(let data, _, _):
      if data.isEmpty {
        return UnicShortcutSyncOutcome(status: .emptyContent)
      }
      if data.count > Self.maxFileBytes {
        return UnicShortcutSyncOutcome(status: .tooLarge)
      }
      return nil
    }
  }

  func commitAndWait(
    engine: MobileEngine,
    payload: UnicShortcutSyncPayload,
    targetDeviceID: String?,
    allowP2PConnectGrace: Bool,
    deadline: DispatchTime,
    isAvailable: () -> Bool = { true }
  ) -> UnicShortcutSyncOutcome {
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
    let trustedDevices = self.readTrustedDeviceIDs(engine: engine)
    let explicitIDs: [String]?
    if let requestedID = targetDeviceID?.trimmingCharacters(in: .whitespacesAndNewlines), !requestedID.isEmpty {
      guard trustedDevices.contains(requestedID) else {
        return UnicShortcutSyncOutcome(status: .targetUnavailable)
      }
      explicitIDs = [requestedID]
    } else {
      if trustedDevices.isEmpty {
        guard let leaseID = self.importPayload(engine: engine, payload: payload) else {
          return UnicShortcutSyncOutcome(status: .failed("import_failed"))
        }
        defer { try? engine.releaseContent(leaseID) }
        guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
        _ = self.commitLease(engine: engine, leaseID: leaseID, deviceIDs: nil)
        return UnicShortcutSyncOutcome(status: .noDevices)
      }
      explicitIDs = nil
    }

    guard let leaseID = self.importPayload(engine: engine, payload: payload) else {
      return UnicShortcutSyncOutcome(status: .failed("import_failed"))
    }
    defer { try? engine.releaseContent(leaseID) }

    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
    guard let commitResult = self.commitLease(engine: engine, leaseID: leaseID, deviceIDs: explicitIDs) else {
      return UnicShortcutSyncOutcome(status: .failed("commit_failed"))
    }

    let historyID = commitResult.historyID
    var disposition = commitResult.syncDisposition
    var dispatchedTargets = commitResult.targetCount

    // If neither P2P nor Hybrid Relay dispatched immediately (e.g., relay disabled & P2P cold-starting),
    // wait briefly for P2P peer connection and issue a single resend.
    if allowP2PConnectGrace && disposition == "no_targets" && !historyID.isEmpty {
      let graceDeadline = min(deadline, .now() + Self.p2pConnectGraceSeconds)
      while isAvailable() && .now() < graceDeadline {
        let connected = self.connectedTrustedDeviceIDs(engine: engine, filter: explicitIDs)
        if !connected.isEmpty {
          if let resend = self.resendHistory(engine: engine, historyID: historyID, deviceIDs: explicitIDs ?? connected) {
            disposition = resend.syncDisposition
            dispatchedTargets = max(dispatchedTargets, resend.targetCount)
          }
          break
        }
        Thread.sleep(forTimeInterval: Self.drainPollSeconds)
      }
    }

    // Drain active sends (Hybrid Relay HTTPS upload or P2P stream) until completion or deadline.
    while isAvailable() && .now() < deadline && engine.hasActiveSends() {
      Thread.sleep(forTimeInterval: Self.drainPollSeconds)
    }

    if !isAvailable() && disposition == "queued" {
      return UnicShortcutSyncOutcome(status: .savedLocally, historyID: historyID.isEmpty ? nil : historyID)
    }
    if disposition == "queued" || disposition == "sent" || dispatchedTargets > 0 {
      return UnicShortcutSyncOutcome(
        status: .synced,
        targetCount: max(dispatchedTargets, explicitIDs?.count ?? trustedDevices.count),
        historyID: historyID.isEmpty ? nil : historyID
      )
    }

    return UnicShortcutSyncOutcome(
      status: .savedLocally,
      targetCount: 0,
      historyID: historyID.isEmpty ? nil : historyID
    )
  }

  private func runBackgroundSync(payload: UnicShortcutSyncPayload, targetDeviceID: String?) -> UnicShortcutSyncOutcome {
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
        "os": "ios",
      ],
      "extension_mode": true,
      "host_capabilities": [
        "read_formats": ["text/plain", "text/html", "image/png"],
        "write_formats": ["text/plain", "text/html", "image/png"],
        "read_files": true,
        "write_files": false,
        "observe": "unavailable",
        "apply": "unavailable",
      ],
    ]
    guard let cfgData = try? JSONSerialization.data(withJSONObject: cfg),
          let cfgJSON = String(data: cfgData, encoding: .utf8) else {
      return UnicShortcutSyncOutcome(status: .failed("invalid_config"))
    }

    // Retry briefly on `in_use` in case the main app or keyboard extension is finishing close().
    var created: MobileEngine?
    var sawInUse = false
    for attempt in 0..<20 {
      guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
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

    guard let eng = created else {
      return UnicShortcutSyncOutcome(status: sawInUse ? .busy : .failed("open_engine_failed"))
    }
    defer { closeBackgroundEngine(eng) }
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }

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

  // MARK: - Engine Helpers

  private func importPayload(engine: MobileEngine, payload: UnicShortcutSyncPayload) -> String? {
    var err: NSError?
    let hJSON: String
    switch payload {
    case .text(let text):
      hJSON = engine.importText(text, html: "", obsKey: "", error: &err)
    case .image(let data, let mimeType):
      guard let encoded = self.encodeBoundedImage(data: data, mimeType: mimeType) else {
        return nil
      }
      // fileName MUST be empty so Engine stores as clipboard image representation.
      hJSON = engine.importBytes(encoded.mime, fileName: "", data: encoded.data, error: &err)
    case .file(let data, let mimeType, let fileName):
      let safeName = fileName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "clipboard-item" : fileName
      let safeMime = mimeType.isEmpty ? "application/octet-stream" : mimeType
      hJSON = engine.importBytes(safeMime, fileName: safeName, data: data, error: &err)
    }
    guard err == nil,
          let data = hJSON.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let leaseID = obj["lease_id"] as? String,
          !leaseID.isEmpty else {
      return nil
    }
    return leaseID
  }

  private func encodeBoundedImage(data: Data, mimeType: String) -> (data: Data, mime: String)? {
    if data.count <= Self.maxImageBytes,
       (mimeType == "image/png" || mimeType == "image/jpeg") {
      return (data, mimeType)
    }
    guard let image = UIImage(data: data) else {
      return data.count <= Self.maxImageBytes ? (data, mimeType.isEmpty ? "image/png" : mimeType) : nil
    }
    let scale = max(image.scale, 1)
    let pxW = image.size.width * scale
    let pxH = image.size.height * scale
    let maxDim = max(pxW, pxH)
    let rendered: UIImage
    if maxDim > Self.maxImagePixel && maxDim > 0 {
      let ratio = Self.maxImagePixel / maxDim
      let newSize = CGSize(width: floor(pxW * ratio), height: floor(pxH * ratio))
      let format = UIGraphicsImageRendererFormat()
      format.scale = 1
      let renderer = UIGraphicsImageRenderer(size: newSize, format: format)
      rendered = renderer.image { _ in
        image.draw(in: CGRect(origin: .zero, size: newSize))
      }
    } else {
      rendered = image
    }
    if let png = rendered.pngData(), png.count <= Self.maxImageBytes {
      return (png, "image/png")
    }
    if let jpeg = rendered.jpegData(compressionQuality: 0.85), jpeg.count <= Self.maxImageBytes {
      return (jpeg, "image/jpeg")
    }
    return nil
  }

  private struct CommitOutcome {
    let historyID: String
    let syncDisposition: String
    let targetCount: Int
  }

  private func commitLease(engine: MobileEngine, leaseID: String, deviceIDs: [String]?) -> CommitOutcome? {
    var req: [String: Any] = [
      "request_id": "ios-shortcut-\(UUID().uuidString)",
      "lease_id": leaseID,
    ]
    if let ids = deviceIDs, !ids.isEmpty {
      req["device_ids"] = ids
    }
    guard let reqData = try? JSONSerialization.data(withJSONObject: req),
          let reqJSON = String(data: reqData, encoding: .utf8) else {
      return nil
    }
    var err: NSError?
    let subJSON = engine.commitContent(nil, reqJSON: reqJSON, error: &err)
    guard err == nil else { return nil }
    return Self.parseSubmission(subJSON)
  }

  private func resendHistory(engine: MobileEngine, historyID: String, deviceIDs: [String]) -> CommitOutcome? {
    let req: [String: Any] = [
      "request_id": "ios-shortcut-resend-\(UUID().uuidString)",
      "history_id": historyID,
      "device_ids": deviceIDs,
    ]
    guard let reqData = try? JSONSerialization.data(withJSONObject: req),
          let reqJSON = String(data: reqData, encoding: .utf8) else {
      return nil
    }
    var err: NSError?
    let subJSON = engine.resendHistoryItem(nil, reqJSON: reqJSON, error: &err)
    guard err == nil else { return nil }
    return Self.parseSubmission(subJSON)
  }

  private static func parseSubmission(_ subJSON: String) -> CommitOutcome {
    guard let data = subJSON.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
      return CommitOutcome(historyID: "", syncDisposition: "", targetCount: 0)
    }
    let historyID = (obj["history_id"] as? String) ?? ""
    let syncDisposition = (obj["sync_disposition"] as? String) ?? ""
    let targets = (obj["targets"] as? [[String: Any]]) ?? []
    return CommitOutcome(
      historyID: historyID,
      syncDisposition: syncDisposition,
      targetCount: targets.count
    )
  }

  private func readTrustedDeviceIDs(engine: MobileEngine) -> [String] {
    var err: NSError?
    let raw = engine.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
      return []
    }
    return list.compactMap { item in
      guard let id = item["id"] as? String, !id.isEmpty,
            (item["trust"] as? String) == "trusted" else {
        return nil
      }
      return id
    }
  }

  private func connectedTrustedDeviceIDs(engine: MobileEngine, filter: [String]?) -> [String] {
    var err: NSError?
    let raw = engine.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
      return []
    }
    let allowed = filter.map(Set.init)
    var connected: [String] = []
    for item in list {
      guard let id = item["id"] as? String, !id.isEmpty,
            (item["trust"] as? String) == "trusted" else {
        continue
      }
      if let allowed, !allowed.contains(id) {
        continue
      }
      if let bindings = item["bindings"] as? [[String: Any]] {
        let isConnected = bindings.contains { b in
          (b["connection"] as? String) == "connected" && (b["sync_enabled"] as? Bool ?? true)
        }
        if isConnected {
          connected.append(id)
        }
      }
    }
    return connected
  }
}
