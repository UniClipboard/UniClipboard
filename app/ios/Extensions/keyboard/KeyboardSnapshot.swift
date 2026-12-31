import Foundation
import ImageIO
import UIKit

enum KeyboardItemKind: String, Codable, Hashable {
  case otp
  case url
  case image
  case text
}

enum KeyboardCategoryFilter: Int, CaseIterable, Hashable {
  case all
  case pinned
  case url
  case image

  func filter(_ items: [KeyboardClipItem]) -> [KeyboardClipItem] {
    switch self {
    case .all: return items
    case .pinned: return KeyboardHistory.pinnedItems(items, where: \.pinned)
    case .url: return items.filter { $0.kind == .url }
    case .image: return items.filter { $0.kind == .image }
    }
  }
}

struct KeyboardClipItem: Hashable, Identifiable {
  let id: String
  let revision: String
  let kind: KeyboardItemKind
  let title: String
  let insertText: String?
  let fullText: String?
  let subtitle: String?
  let domain: String?
  let imageMeta: String?
  let thumbnailFile: String?
  let imageFile: String?
  let deviceName: String
  let createdAtMs: Int64
  var pinned: Bool
}

enum KeyboardSnapshotLoadResult {
  case loaded(items: [KeyboardClipItem], generatedAtMs: Int64, revision: String)
  case empty
  case unavailable
}

/// Shared App Group store for the iOS Keyboard Extension.
/// Holds fast first-paint / degraded-mode snapshots, preferences, cross-process
/// anti-loopback pasteboard state, and locates the shared Engine DataDir (0035).
final class KeyboardSnapshotStore {
  private let fileManager = FileManager.default
  private let thumbnailCache: NSCache<NSString, UIImage> = {
    let cache = NSCache<NSString, UIImage>()
    cache.countLimit = 40
    cache.totalCostLimit = 8 * 1024 * 1024
    return cache
  }()

  var appGroupContainerURL: URL? { mobileSharedAppGroupContainerURL() }

  var sharedEngineCacheDir: URL? { appGroupContainerURL.map(mobileAppGroupCacheDirectory) }

  private var rootURL: URL? {
    appGroupContainerURL?.appendingPathComponent("keyboard-bridge", isDirectory: true)
  }

  private var snapshotURL: URL? { rootURL?.appendingPathComponent("snapshot.json") }
  private var preferencesURL: URL? { rootURL?.appendingPathComponent("preferences.json") }
  private var heartbeatURL: URL? { rootURL?.appendingPathComponent("heartbeat.json") }
  private var pasteboardStateURL: URL? { rootURL?.appendingPathComponent("pasteboard-state.json") }
  private var pinOverridesURL: URL? { rootURL?.appendingPathComponent("pin-overrides.json") }
  var thumbnailsDir: URL? { rootURL?.appendingPathComponent("thumbnails", isDirectory: true) }
  var imagesDir: URL? { rootURL?.appendingPathComponent("images", isDirectory: true) }
  private var actionsDir: URL? { rootURL?.appendingPathComponent("actions", isDirectory: true) }

  func recordHeartbeat(hasFullAccess: Bool) {
    guard hasFullAccess, let root = rootURL, let url = heartbeatURL else { return }
    try? fileManager.createDirectory(at: root, withIntermediateDirectories: true)
    let heartbeat = KeyboardHeartbeat(
      hasFullAccess: hasFullAccess, lastSeenAtMs: Int64(Date().timeIntervalSince1970 * 1000))
    if let data = try? JSONEncoder().encode(heartbeat) {
      try? data.write(to: url, options: [.atomic])
    }
  }

  func loadPreferences() -> KeyboardPreferences {
    guard let url = preferencesURL,
          let data = try? Data(contentsOf: url),
          let prefs = try? JSONDecoder().decode(KeyboardPreferences.self, from: data) else {
      return .defaults
    }
    return prefs
  }

  func loadSnapshot(hasFullAccess: Bool) -> KeyboardSnapshotLoadResult {
    guard let url = snapshotURL else { return .unavailable }
    guard fileManager.fileExists(atPath: url.path) else { return .empty }
    guard let data = try? Data(contentsOf: url),
          let raw = try? JSONDecoder().decode(KeyboardSnapshotData.self, from: data) else {
      return .unavailable
    }

    var overrides = loadPinOverrides()
    var pruned = false
    for (id, entry) in overrides where entry.atMs <= raw.generatedAtMs {
      overrides.removeValue(forKey: id)
      pruned = true
    }
    if pruned && hasFullAccess {
      savePinOverrides(overrides)
    }

    let items: [KeyboardClipItem] = raw.items.compactMap { item in
      let kind = KeyboardItemKind(rawValue: item.kind) ?? .text
      guard hasFullAccess || kind != .image else { return nil }
      let effectivePinned = overrides[item.id]?.pinned ?? item.pinned
      return KeyboardClipItem(
        id: item.id,
        revision: item.revision,
        kind: kind,
        title: item.title,
        insertText: item.insertText,
        fullText: item.fullText,
        subtitle: item.subtitle,
        domain: item.domain,
        imageMeta: item.imageMeta,
        thumbnailFile: item.thumbnailFile,
        imageFile: item.imageFile,
        deviceName: item.deviceName,
        createdAtMs: item.createdAtMs,
        pinned: effectivePinned
      )
    }
    if items.isEmpty {
      return .empty
    }
    return .loaded(items: items, generatedAtMs: raw.generatedAtMs, revision: raw.historyRevision)
  }

  func enqueuePinChange(historyID: String, pinned: Bool) {
    let nowMs = Int64(Date().timeIntervalSince1970 * 1000)

    var overrides = loadPinOverrides()
    overrides[historyID] = PinOverrideEntry(pinned: pinned, atMs: nowMs)
    savePinOverrides(overrides)

    guard let actions = actionsDir else { return }
    try? fileManager.createDirectory(at: actions, withIntermediateDirectories: true)
    let actionID = UUID().uuidString.lowercased()
    let action = KeyboardPendingAction(
      id: actionID,
      kind: "set_pin",
      historyID: historyID,
      pinned: pinned,
      createdAtMs: nowMs
    )
    let dest = actions.appendingPathComponent("\(nowMs)-\(actionID).json")
    if let data = try? JSONEncoder().encode(action) {
      try? data.write(to: dest, options: [.atomic])
    }
  }

  func thumbnailImage(named fileName: String) -> UIImage? {
    let key = fileName as NSString
    if let cached = thumbnailCache.object(forKey: key) {
      return cached
    }
    guard let dir = thumbnailsDir else { return nil }
    let fileURL = dir.appendingPathComponent(fileName)
    guard let data = try? Data(contentsOf: fileURL),
          let image = UIImage(data: data) else {
      return nil
    }
    thumbnailCache.setObject(image, forKey: key, cost: data.count)
    return image
  }

  func copyableImage(for item: KeyboardClipItem) -> UIImage? {
    if let imageFile = item.imageFile, let dir = imagesDir {
      let url = dir.appendingPathComponent(imageFile)
      if let data = try? Data(contentsOf: url), let image = UIImage(data: data) {
        return image
      }
    }
    if let thumbFile = item.thumbnailFile {
      return thumbnailImage(named: thumbFile)
    }
    return nil
  }

  func clearImageMemoryCache() {
    thumbnailCache.removeAllObjects()
  }
}

extension KeyboardSnapshotStore {
  // MARK: - Cross-Process Anti-Loopback Pasteboard State

  func pasteboardHandling(for version: IOSClipboard.Version) -> IOSClipboard.Handling? {
    let state = pasteboardStateURL.flatMap { url in
      (try? Data(contentsOf: url)).flatMap { try? JSONDecoder().decode(IOSClipboard.State.self, from: $0) }
    }
    return IOSClipboard.State.classify(version, using: state)
  }

  func recordPasteboardState(_ version: IOSClipboard.Version, handling: IOSClipboard.Handling) {
    guard let url = pasteboardStateURL else { return }
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    try? fileManager.createDirectory(
      at: url.deletingLastPathComponent(), withIntermediateDirectories: true, attributes: attrs)
    let state = IOSClipboard.State(version: version, handling: handling)
    if let data = try? JSONEncoder().encode(state) {
      try? writeAtomic(data: data, to: url)
    }
  }

  // MARK: - Snapshot Writeback (for Fast First Paint & Degraded Mode)

  func saveSnapshot(
    items: [KeyboardClipItem],
    historyRevision: String,
    selfDeviceName: String,
    keepThumbs: Set<String>,
    keepImages: Set<String>
  ) {
    guard let root = rootURL, let url = snapshotURL, let thumbs = thumbnailsDir, let imgs = imagesDir else { return }
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    for dir in [root, thumbs, imgs] where !fileManager.fileExists(atPath: dir.path) {
      try? fileManager.createDirectory(at: dir, withIntermediateDirectories: true, attributes: attrs)
    }
    let rawItems = items.map { item in
      KeyboardSnapshotItem(
        id: item.id,
        revision: item.revision,
        kind: item.kind.rawValue,
        title: item.title,
        insertText: item.insertText,
        fullText: item.fullText,
        subtitle: item.subtitle,
        domain: item.domain,
        imageMeta: item.imageMeta,
        thumbnailFile: item.thumbnailFile,
        imageFile: item.imageFile,
        deviceName: item.deviceName,
        createdAtMs: item.createdAtMs,
        pinned: item.pinned
      )
    }
    let raw = KeyboardSnapshotData(
      version: 1,
      generatedAtMs: Int64(Date().timeIntervalSince1970 * 1000),
      historyRevision: historyRevision,
      selfDeviceName: selfDeviceName,
      items: rawItems
    )
    if let data = try? JSONEncoder().encode(raw) {
      try? writeAtomic(data: data, to: url)
    }
    pruneOrphans(in: thumbs, keeping: keepThumbs)
    pruneOrphans(in: imgs, keeping: keepImages)
  }

  func ensureMediaDirs() {
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    for dir in [rootURL, thumbnailsDir, imagesDir].compactMap({ $0 }) where !fileManager.fileExists(atPath: dir.path) {
      try? fileManager.createDirectory(at: dir, withIntermediateDirectories: true, attributes: attrs)
    }
  }

  func writeAtomic(data: Data, to url: URL) throws {
    let tmp = url.deletingLastPathComponent().appendingPathComponent(
      ".\(url.lastPathComponent).tmp-\(UUID().uuidString)")
    try data.write(to: tmp, options: [.atomic])
    try? fileManager.setAttributes(
      [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: tmp.path)
    if fileManager.fileExists(atPath: url.path) {
      _ = try fileManager.replaceItemAt(url, withItemAt: tmp)
    } else {
      try fileManager.moveItem(at: tmp, to: url)
    }
  }

  private func pruneOrphans(in dir: URL, keeping: Set<String>) {
    let entries = (try? fileManager.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? []
    for url in entries where !keeping.contains(url.lastPathComponent) {
      try? fileManager.removeItem(at: url)
    }
  }

  private func loadPinOverrides() -> [String: PinOverrideEntry] {
    guard let url = pinOverridesURL,
          let data = try? Data(contentsOf: url),
          let file = try? JSONDecoder().decode(PinOverridesFile.self, from: data) else {
      return [:]
    }
    return file.overrides
  }

  private func savePinOverrides(_ overrides: [String: PinOverrideEntry]) {
    guard let root = rootURL, let url = pinOverridesURL else { return }
    try? fileManager.createDirectory(at: root, withIntermediateDirectories: true)
    let file = PinOverridesFile(overrides: overrides)
    if let data = try? JSONEncoder().encode(file) {
      try? data.write(to: url, options: [.atomic])
    }
  }
}

private struct PinOverrideEntry: Codable {
  let pinned: Bool
  let atMs: Int64

  enum CodingKeys: String, CodingKey {
    case pinned
    case atMs = "at_ms"
  }
}

private struct PinOverridesFile: Codable {
  var overrides: [String: PinOverrideEntry]
}
