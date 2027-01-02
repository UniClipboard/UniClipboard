import CryptoKit
import Foundation

enum KeyboardTextPolicy {
  static let inlineLimit = 64 * 1024
  static let directLimit = 256 * 1024
  static let maximum = 1024 * 1024

  // The size hint only controls the read budget. The returned truncation flag
  // remains authoritative, including when a history row has changed.
  static func readLimit(textBytes: Int?) -> Int {
    guard let textBytes else { return maximum }
    return textBytes > inlineLimit && textBytes <= maximum ? maximum : inlineLimit
  }

  static func preview(_ body: String) -> String {
    guard body.utf8.count > inlineLimit else { return body }
    // Bound the preview without hiding a message behind leading whitespace.
    // Insertion always uses the original untrimmed file.
    let scalars = body.unicodeScalars.drop(while: CharacterSet.whitespacesAndNewlines.contains)
    return String(scalars.prefix(8000))
  }

  enum Action { case insert, confirm, copyInApp }

  static func action(bytes: Int) -> Action {
    if bytes > maximum { return .copyInApp }
    return bytes > directLimit ? .confirm : .insert
  }

  // Only complete, bounded UTF-8 bodies can be loaded from the shared media cache.
  static func filename(_ data: Data) -> String {
    SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined() + ".txt"
  }

  static func load(_ name: String, in directory: URL) -> String? {
    guard name.count == 68, name.hasSuffix(".txt"), name.dropLast(4).allSatisfy({ $0.isHexDigit }),
          let file = try? FileHandle(forReadingFrom: directory.appendingPathComponent(name)) else { return nil }
    defer { try? file.close() }
    guard let data = try? file.read(upToCount: maximum + 1), data.count <= maximum,
          filename(data) == name else { return nil }
    return String(data: data, encoding: .utf8)
  }
}

struct KeyboardPreferences: Equatable, Codable {
  var soundEnabled: Bool
  var hapticEnabled: Bool
  var autoSyncEnabled: Bool
  var updatedAtMs: Int64

  enum CodingKeys: String, CodingKey {
    case soundEnabled = "sound_enabled"
    case hapticEnabled = "haptic_enabled"
    case autoSyncEnabled = "auto_sync_enabled"
    case updatedAtMs = "updated_at_ms"
  }

  init(soundEnabled: Bool, hapticEnabled: Bool, autoSyncEnabled: Bool = true, updatedAtMs: Int64) {
    self.soundEnabled = soundEnabled
    self.hapticEnabled = hapticEnabled
    self.autoSyncEnabled = autoSyncEnabled
    self.updatedAtMs = updatedAtMs
  }

  init(from decoder: Decoder) throws {
    let container = try decoder.container(keyedBy: CodingKeys.self)
    self.soundEnabled = try container.decodeIfPresent(Bool.self, forKey: .soundEnabled) ?? true
    self.hapticEnabled = try container.decodeIfPresent(Bool.self, forKey: .hapticEnabled) ?? true
    self.autoSyncEnabled = try container.decodeIfPresent(Bool.self, forKey: .autoSyncEnabled) ?? true
    self.updatedAtMs = try container.decodeIfPresent(Int64.self, forKey: .updatedAtMs) ?? 0
  }

  static let defaults = KeyboardPreferences(
    soundEnabled: true, hapticEnabled: true, autoSyncEnabled: true, updatedAtMs: 0)
}

struct KeyboardSnapshotData: Codable {
  static let currentVersion = 2
  let version: Int
  let generatedAtMs: Int64
  let historyRevision: String
  let selfDeviceName: String
  let items: [KeyboardSnapshotItem]

  enum CodingKeys: String, CodingKey {
    case version
    case generatedAtMs = "generated_at_ms"
    case historyRevision = "history_revision"
    case selfDeviceName = "self_device_name"
    case items
  }
}

struct KeyboardSnapshotItem: Codable {
  let id: String
  let revision: String
  let kind: String
  let title: String
  let insertText: String?
  let fullText: String?
  var textFile: String? = nil
  var truncated: Bool = false
  let subtitle: String?
  let domain: String?
  let imageMeta: String?
  let thumbnailFile: String?
  let imageFile: String?
  let deviceName: String
  let createdAtMs: Int64
  let pinned: Bool

  enum CodingKeys: String, CodingKey {
    case id, revision, kind, title, subtitle, domain, pinned
    case insertText = "insert_text"
    case fullText = "full_text"
    case textFile = "text_file"
    case truncated
    case imageMeta = "image_meta"
    case thumbnailFile = "thumbnail_file"
    case imageFile = "image_file"
    case deviceName = "device_name"
    case createdAtMs = "created_at_ms"
  }
}

struct KeyboardPendingAction: Codable {
  let id: String
  let kind: String
  let historyID: String
  let pinned: Bool?
  let createdAtMs: Int64

  enum CodingKeys: String, CodingKey {
    case id, kind, pinned
    case historyID = "history_id"
    case createdAtMs = "created_at_ms"
  }
}

struct KeyboardHeartbeat: Codable {
  let hasFullAccess: Bool
  let lastSeenAtMs: Int64

  enum CodingKeys: String, CodingKey {
    case hasFullAccess = "has_full_access"
    case lastSeenAtMs = "last_seen_at_ms"
  }
}

func writeKeyboardFile(data: Data, to url: URL) throws {
  let fileManager = FileManager.default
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
