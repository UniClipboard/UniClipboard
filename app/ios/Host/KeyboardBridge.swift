import Foundation
import UIKit
import UnicCore
import UniformTypeIdentifiers

/// Coordinates shared App Group state between the main app and the iOS Keyboard Extension:
/// - Fast first-paint & degraded-mode snapshot (`snapshot.json` + thumbnails/images)
/// - Keyboard preferences (`preferences.json`, including `auto_sync_enabled`)
/// - Cross-process pasteboard anti-loopback state (`pasteboard-state.json`)
/// - Pending lightweight actions (`actions/`) when keyboard runs in degraded snapshot mode.
final class KeyboardBridge {
  typealias Preferences = KeyboardPreferences

  private let fileManager = FileManager.default

  private var rootURL: URL? {
    return mobileSharedAppGroupContainerURL()?
      .appendingPathComponent("keyboard-bridge", isDirectory: true)
  }

  private var snapshotURL: URL? { rootURL?.appendingPathComponent("snapshot.json") }
  private var preferencesURL: URL? { rootURL?.appendingPathComponent("preferences.json") }
  private var heartbeatURL: URL? { rootURL?.appendingPathComponent("heartbeat.json") }
  private var pasteboardStateURL: URL? { rootURL?.appendingPathComponent("pasteboard-state.json") }
  private var thumbnailsDir: URL? { rootURL?.appendingPathComponent("thumbnails", isDirectory: true) }
  private var imagesDir: URL? { rootURL?.appendingPathComponent("images", isDirectory: true) }
  private var actionsDir: URL? { rootURL?.appendingPathComponent("actions", isDirectory: true) }

  private func ensureDirectories() throws -> URL {
    guard let root = rootURL, let thumbs = thumbnailsDir, let imgs = imagesDir, let actions = actionsDir else {
      throw NSError(
        domain: "app.uniclipboard.keyboard", code: -1,
        userInfo: [NSLocalizedDescriptionKey: "app group unavailable"])
    }
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    for dir in [root, thumbs, imgs, actions] where !fileManager.fileExists(atPath: dir.path) {
      try fileManager.createDirectory(at: dir, withIntermediateDirectories: true, attributes: attrs)
    }
    return root
  }

  // MARK: - Status & Preferences

  // The system list is only an installation hint. Absence of the list
  // tells us nothing about this keyboard or its Full Access setting.
  static var added: Bool? {
    guard let bundle = Bundle.main.bundleIdentifier,
          let keyboards = UserDefaults.standard.stringArray(forKey: "AppleKeyboards") else { return nil }
    return keyboards.contains(bundle + ".Keyboard")
  }

  enum Observation {
    case waiting, unconfirmed, recent(until: Date)
  }

  // Only the input controller can check current Full Access. Never use
  // this observation to enable an operation or to complete a setup step.
  func observation(since start: Date) -> Observation {
    guard Self.added == true, let root = rootURL, let url = heartbeatURL,
          fileManager.isWritableFile(atPath: root.path) else { return .unconfirmed }
    guard fileManager.fileExists(atPath: url.path) else { return .waiting }
    guard let data = try? Data(contentsOf: url),
          let heartbeat = try? JSONDecoder().decode(KeyboardHeartbeat.self, from: data),
          heartbeat.hasFullAccess, heartbeat.lastSeenAtMs > 0 else { return .unconfirmed }
    let seen = Date(timeIntervalSince1970: Double(heartbeat.lastSeenAtMs) / 1000)
    let now = Date.now
    guard seen <= now else { return .unconfirmed }
    let expiry = seen.addingTimeInterval(60)
    guard seen >= start, expiry > now else { return .waiting }
    return .recent(until: expiry)
  }

  func loadPreferences() -> Preferences {
    if let url = preferencesURL,
       let data = try? Data(contentsOf: url),
       let prefs = try? JSONDecoder().decode(Preferences.self, from: data) {
      return prefs
    }
    return Preferences(soundEnabled: true, hapticEnabled: true, autoSyncEnabled: true, updatedAtMs: 0)
  }

  func savePreferences(soundEnabled: Bool, hapticEnabled: Bool, autoSyncEnabled: Bool? = nil) throws {
    _ = try ensureDirectories()
    guard let url = preferencesURL else { return }
    let existing = loadPreferences()
    let prefs = Preferences(
      soundEnabled: soundEnabled,
      hapticEnabled: hapticEnabled,
      autoSyncEnabled: autoSyncEnabled ?? existing.autoSyncEnabled,
      updatedAtMs: Int64(Date().timeIntervalSince1970 * 1000)
    )
    let data = try JSONEncoder().encode(prefs)
    try writeKeyboardFile(data: data, to: url)
  }

  // MARK: - Cross-Process Anti-Loopback Pasteboard State

  func pasteboardState() -> IOSClipboard.State? {
    pasteboardStateURL.flatMap { url in
      (try? Data(contentsOf: url)).flatMap { try? JSONDecoder().decode(IOSClipboard.State.self, from: $0) }
    }
  }

  func pasteboardHandling(for version: IOSClipboard.Version) -> IOSClipboard.Handling? {
    IOSClipboard.State.classify(version, using: pasteboardState())
  }

  func recordPasteboardState(_ version: IOSClipboard.Version, handling: IOSClipboard.Handling) {
    guard let url = pasteboardStateURL else { return }
    _ = try? ensureDirectories()
    let state = IOSClipboard.State(version: version, handling: handling)
    if let data = try? JSONEncoder().encode(state) {
      try? writeKeyboardFile(data: data, to: url)
    }
  }

  // MARK: - Pending Keyboard Actions Reconciliation

  @discardableResult
  func drainPendingActions(engine: MobileEngine) -> Int {
    guard let actions = actionsDir else { return 0 }
    let files = (try? fileManager.contentsOfDirectory(
      at: actions,
      includingPropertiesForKeys: [.creationDateKey],
      options: [.skipsHiddenFiles]
    )) ?? []
    guard !files.isEmpty else { return 0 }

    let sorted = files.filter { $0.pathExtension == "json" }.sorted { $0.lastPathComponent < $1.lastPathComponent }
    var applied = 0
    for file in sorted {
      defer { try? fileManager.removeItem(at: file) }
      guard let data = try? Data(contentsOf: file),
            let action = try? JSONDecoder().decode(KeyboardPendingAction.self, from: data),
            action.kind == "set_pin",
            let targetPinned = action.pinned else { continue }

      var itemErr: NSError?
      let itemJSON = engine.getHistoryItem(action.historyID, error: &itemErr)
      guard itemErr == nil,
            let itemData = itemJSON.data(using: .utf8),
            let itemObj = try? JSONSerialization.jsonObject(with: itemData) as? [String: Any],
            let rev = itemObj["revision"] else { continue }

      var tags = (itemObj["tags"] as? [String]) ?? []
      if targetPinned {
        if !tags.contains("pinned") { tags.append("pinned") }
      } else {
        tags.removeAll { $0 == "pinned" }
      }

      let updateReq: [String: Any] = [
        "id": action.historyID,
        "expected_revision": rev,
        "tags": tags
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: updateReq),
            let reqStr = String(data: reqData, encoding: .utf8) else { continue }
      var updateErr: NSError?
      _ = engine.updateHistoryItem(reqStr, error: &updateErr)
      if updateErr == nil {
        applied += 1
      }
    }
    return applied
  }

  // MARK: - Snapshot Publisher

  @discardableResult
  func publishSnapshot(
    engine: MobileEngine,
    includeMaintenance: Bool = true,
    hasTime: () -> Bool = { true }
  ) throws -> Int {
    guard hasTime() else { return 0 }
    _ = try ensureDirectories()
    guard let snapURL = snapshotURL, let thumbsDir = thumbnailsDir, let imgsDir = imagesDir else {
      return 0
    }

    if includeMaintenance { _ = drainPendingActions(engine: engine) }

    var names = KeyboardDeviceNames()
    names.refresh(engine)
    // 2. Fetch recent items + pinned items (deduplicated, preserving recency order).
    let page = try KeyboardHistory.load { limit, pinned in
      var error: NSError?
      let json = engine.listKeyboardHistory(limit, pinned: pinned, error: &error)
      if let error { throw error }
      return json
    }
    guard let page else { return 0 }
    var builder = KeyboardSnapshotBuilder(engine: engine, thumbs: thumbsDir, images: imgsDir, names: names)
    for raw in page.items {
      guard hasTime() else { return 0 }
      builder.append(raw)
    }

    // 4. Write snapshot atomically and prune orphaned media files.
    let snapshot = KeyboardSnapshotData(
      version: KeyboardSnapshotData.currentVersion,
      generatedAtMs: builder.nowMs,
      historyRevision: page.revision,
      selfDeviceName: names.local,
      items: builder.items
    )
    guard hasTime() else { return 0 }
    let encoded = try JSONEncoder().encode(snapshot)
    guard hasTime() else { return 0 }
    try writeKeyboardFile(data: encoded, to: snapURL)
    if includeMaintenance {
      pruneOrphans(in: thumbsDir, keeping: builder.keepThumbs)
      pruneOrphans(in: imgsDir, keeping: builder.keepImages)
    }
    return builder.items.count
  }

  private func pruneOrphans(in dir: URL, keeping: Set<String>) {
    let entries = (try? fileManager.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? []
    for url in entries where !keeping.contains(url.lastPathComponent) {
      try? fileManager.removeItem(at: url)
    }
  }
}
