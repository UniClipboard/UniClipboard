import Foundation
import UIKit
import UnicCore
import UniformTypeIdentifiers
import os

public struct UnicShortcutDevice: Codable, Sendable, Equatable {
  public let id: String
  public let name: String
  public let operatingSystem: String

  private enum CodingKeys: String, CodingKey {
    case id, name, kind
    case operatingSystem = "os"
  }
  public let kind: String

  public init(id: String, name: String, os operatingSystem: String, kind: String) {
    self.id = id
    self.name = name
    self.operatingSystem = operatingSystem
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
    case delivery(stored: Int, unconfirmed: Int, failed: Int)
    case savedLocally
    case noDevices
    case targetUnavailable
    case notInitialized
    case busy
    case emptyContent
    case tooLarge
    case unsupported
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

final class ShortcutEngineEventBridge: NSObject, MobileEventSinkProtocol, @unchecked Sendable {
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
  static let maxImageBytes = 8 * 1024 * 1024
  private static let maxFileBytes = 25 * 1024 * 1024
  static let maxTotalBudgetSeconds: TimeInterval = 14.0
  static let closeReserveSeconds: TimeInterval = 5.0
  static let p2pConnectGraceSeconds: TimeInterval = 5.5
  static let drainPollSeconds: TimeInterval = 0.2

  static let configureBackgroundMemoryOnce: Void = {
    MobileConfigureRuntimeMemory(25, 18)
  }()

  private let stateLock = NSLock()
  private let syncQueue = DispatchQueue(label: "app.uniclipboard.shortcuts.sync", qos: .userInitiated)
  static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "ShortcutEngineLifecycle")
  var closingBackgroundEngine: MobileEngine?
  private weak var activeHost: EngineHost?
  private var pendingForegroundClipboardSync = false

  private init() {}

  func attach(_ host: EngineHost) {
    stateLock.lock()
    activeHost = host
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
    guard let dataDir = mobileSharedDataDirectory() else { return nil }
    return dataDir.appendingPathComponent("shortcuts", isDirectory: true)
  }

  private func ensureShortcutsDirectory() throws -> URL {
    guard let dir = shortcutsDirectoryURL() else { throw CocoaError(.fileWriteUnknown) }
    let attrs: [FileAttributeKey: Any] = [
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
    ]
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: attrs)
    return dir
  }

  func publishTrustedDevices(engine: MobileEngine) {
    guard let directory = try? ensureShortcutsDirectory() else { return }
    let destURL = directory.appendingPathComponent("devices.json")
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
      let operatingSystem = (info?["os"] as? String) ?? ""
      let kind = (info?["kind"] as? String) ?? ""
      devices.append(
        UnicShortcutDevice(
          id: id,
          name: displayName,
          os: operatingSystem,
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
    guard let url = shortcutsDirectoryURL()?.appendingPathComponent("devices.json"),
          let data = try? Data(contentsOf: url),
          let snapshot = try? JSONDecoder().decode(ShortcutDevicesSnapshot.self, from: data) else {
      return []
    }
    return snapshot.devices
  }

  // Only an absent preference file or a saved all-devices selection permits broadcast.
  func defaultTargetDeviceID() throws -> String? {
    guard let dir = shortcutsDirectoryURL() else { throw CocoaError(.fileReadUnknown) }
    let data: Data
    do {
      data = try Data(contentsOf: dir.appendingPathComponent("preferences.json"))
    } catch let error as CocoaError where error.code == .fileReadNoSuchFile {
      return nil
    }
    let prefs = try JSONDecoder().decode(ShortcutPreferences.self, from: data)
    return try prefs.defaultTargetDeviceID.map(Self.validTarget)
  }

  private static func validTarget(_ id: String) throws -> String {
    let trimmed = id.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { throw CocoaError(.fileReadCorruptFile) }
    return trimmed
  }

  func setDefaultTargetDeviceID(_ deviceID: String?) throws {
    let prefs = ShortcutPreferences(
      defaultTargetDeviceID: try deviceID.map(Self.validTarget),
      updatedAtMs: Int64(Date().timeIntervalSince1970 * 1000)
    )
    let url = try ensureShortcutsDirectory().appendingPathComponent("preferences.json")
    try JSONEncoder().encode(prefs).write(
      to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
  }

  // MARK: - Sync Execution

  public func sync(payload: UnicShortcutSyncPayload, targetDeviceID: String?) -> UnicShortcutSyncOutcome {
    return syncQueue.sync {
      let resolvedTarget: String?
      do {
        resolvedTarget = try targetDeviceID.map(Self.validTarget) ?? self.defaultTargetDeviceID()
      } catch {
        return UnicShortcutSyncOutcome(status: .targetUnavailable)
      }

      // Validate payload bounds before opening any engine.
      if let earlyFailure = self.validatePayload(payload) {
        return earlyFailure
      }

      // 1. If the main app already has an active open engine, reuse it directly to avoid unic.lock contention.
      self.stateLock.lock()
      let host = self.activeHost
      self.stateLock.unlock()
      if let host,
         let outcome = host.runShortcutSyncIfEngineOpen(payload: payload, targetDeviceID: resolvedTarget) {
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
    case .image(let data, let mimeType):
      if data.isEmpty {
        return UnicShortcutSyncOutcome(status: .emptyContent)
      }
      if data.count > Self.maxImageBytes {
        return UnicShortcutSyncOutcome(status: .tooLarge)
      }
      if Self.selectedImageMIME(mimeType) == nil {
        return UnicShortcutSyncOutcome(status: .unsupported)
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

}
