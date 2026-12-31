import Foundation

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
