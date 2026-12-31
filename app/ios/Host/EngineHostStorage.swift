import UIKit
import UnicCore

extension EngineHost {
  private func resolveDirectory(
    overrideEnv: String, fallbackSubdir: String, searchPath: FileManager.SearchPathDirectory
  ) throws -> String {
    let fileManager = FileManager.default
    let url: URL
    if let raw = mobileLaunchOverride(overrideEnv) {
      url = URL(fileURLWithPath: raw, isDirectory: true)
    } else {
      guard let base = fileManager.urls(for: searchPath, in: .userDomainMask).first else {
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"unavailable app container\"}")
      }
      url = base.appendingPathComponent(fallbackSubdir, isDirectory: true)
    }
    try fileManager.createDirectory(at: url, withIntermediateDirectories: true)
    return url.resolvingSymlinksInPath().path
  }

  func defaultV1SourceDirectory() -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_V1_DIR") {
      return URL(fileURLWithPath: raw, isDirectory: true).resolvingSymlinksInPath().path
    }
    let fileManager = FileManager.default
    if let appSupport = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask).first {
      return appSupport.appendingPathComponent("UniClipboard", isDirectory: true).resolvingSymlinksInPath().path
    }
    return ""
  }

  func legacyMobileConfigJSON() -> String {
    let fileManager = FileManager.default
    var databaseCandidates: [String] = []
    var attachmentRoots: [String] = []

    if let rawDB = mobileLaunchOverride("UNIC_MOBILE_LEGACY_DB") {
      databaseCandidates.append(URL(fileURLWithPath: rawDB).resolvingSymlinksInPath().path)
    }
    if let rawAttachments = mobileLaunchOverride("UNIC_MOBILE_LEGACY_ATTACHMENTS") {
      for segment in rawAttachments.split(separator: ":") {
        let trimmed = segment.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
          attachmentRoots.append(URL(fileURLWithPath: trimmed, isDirectory: true).resolvingSymlinksInPath().path)
        }
      }
    }

    let groupIDs = legacyGroupIDs()
    for groupID in groupIDs {
      if let container = fileManager.containerURL(forSecurityApplicationGroupIdentifier: groupID) {
        let dbURL = container
          .appendingPathComponent("Databases", isDirectory: true)
          .appendingPathComponent("uniclipboard.db")
        databaseCandidates.append(dbURL.resolvingSymlinksInPath().path)
        let payloadsURL = container.appendingPathComponent("payloads", isDirectory: true)
        attachmentRoots.append(payloadsURL.resolvingSymlinksInPath().path)
      }
    }

    if let docs = fileManager.urls(for: .documentDirectory, in: .userDomainMask).first {
      let sandboxDB = docs
        .appendingPathComponent("SQLite", isDirectory: true)
        .appendingPathComponent("uniclipboard.db")
      databaseCandidates.append(sandboxDB.resolvingSymlinksInPath().path)
      let clipboardsDir = docs.appendingPathComponent("clipboards", isDirectory: true)
      attachmentRoots.append(clipboardsDir.resolvingSymlinksInPath().path)
    }
    if let caches = fileManager.urls(for: .cachesDirectory, in: .userDomainMask).first {
      let tempFilesDir = caches.appendingPathComponent("temp_files", isDirectory: true)
      attachmentRoots.append(tempFilesDir.resolvingSymlinksInPath().path)
    }

    let payload: [String: Any] = [
      "database_candidates": databaseCandidates,
      "attachment_roots": attachmentRoots
    ]
    guard let data = try? JSONSerialization.data(withJSONObject: payload),
          let text = String(data: data, encoding: .utf8) else {
      return "{}"
    }
    return text
  }

  private func legacyGroupIDs() -> [String] {
    var groupIDs: [String] = []
    if let bundleID = Bundle.main.bundleIdentifier, !bundleID.isEmpty {
      groupIDs.append("group.\(bundleID)")
      if bundleID == "app.uniclipboard.UniClipboard" {
        groupIDs.append("group.app.uniclipboard.ios")
      }
    }
    return groupIDs
  }

  private func applyExtensionReadableProtection(at rootURL: URL) {
    let fileManager = FileManager.default
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    try? fileManager.setAttributes(attrs, ofItemAtPath: rootURL.path)
    if let enumerator = fileManager.enumerator(at: rootURL, includingPropertiesForKeys: nil) {
      for case let itemURL as URL in enumerator {
        try? fileManager.setAttributes(attrs, ofItemAtPath: itemURL.path)
      }
    }
  }

  /// One-time migration of existing v2 Engine data from private Application Support
  /// into the shared App Group container so the iOS Keyboard Extension can share the
  /// same DataDir via time-sliced exclusive locking (0035).
  private func migrateLegacyPrivateDataDirIfNeeded(to targetURL: URL) {
    guard !legacyDataMigrated else { return }
    legacyDataMigrated = true
    let fileManager = FileManager.default
    let targetDB = targetURL.appendingPathComponent("unic.db")
    let targetSetup = targetURL.appendingPathComponent("mobile-setup.json")
    if fileManager.fileExists(atPath: targetDB.path) || fileManager.fileExists(atPath: targetSetup.path) {
      return
    }
    guard let privateBase = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
      return
    }
    let legacyURL = privateBase.appendingPathComponent("unic-v2", isDirectory: true)
    let legacyDB = legacyURL.appendingPathComponent("unic.db")
    let legacySetup = legacyURL.appendingPathComponent("mobile-setup.json")
    guard fileManager.fileExists(atPath: legacyDB.path) || fileManager.fileExists(atPath: legacySetup.path) else {
      return
    }
    let parent = targetURL.deletingLastPathComponent()
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    do {
      try fileManager.createDirectory(at: parent, withIntermediateDirectories: true, attributes: attrs)
      let stagingURL = parent.appendingPathComponent(".unic-v2-migrate-\(UUID().uuidString)", isDirectory: true)
      defer { try? fileManager.removeItem(at: stagingURL) }
      try fileManager.copyItem(at: legacyURL, to: stagingURL)
      // Remove any transient lock file copied from legacy dir before activating target.
      try? fileManager.removeItem(at: stagingURL.appendingPathComponent("unic.lock"))
      applyExtensionReadableProtection(at: stagingURL)
      if fileManager.fileExists(atPath: targetURL.path) {
        try fileManager.removeItem(at: targetURL)
      }
      try fileManager.moveItem(at: stagingURL, to: targetURL)
      // Remove legacy copy only after target DB/setup is verified in place.
      if fileManager.fileExists(atPath: targetDB.path) || fileManager.fileExists(atPath: targetSetup.path) {
        try? fileManager.removeItem(at: legacyURL)
      }
    } catch {
      // Preserve legacy directory intact on any migration error.
    }
  }

  func dataDirectoryPath() throws -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_DATA_DIR") {
      let url = URL(fileURLWithPath: raw, isDirectory: true)
      try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
      return url.resolvingSymlinksInPath().path
    }
    if let group = mobileSharedAppGroupContainerURL() {
      let fileManager = FileManager.default
      let target = mobileAppGroupDataDirectory(group)
      migrateLegacyPrivateDataDirIfNeeded(to: target)
      let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
      try fileManager.createDirectory(at: target, withIntermediateDirectories: true, attributes: attrs)
      return target.resolvingSymlinksInPath().path
    }
    return try resolveDirectory(
      overrideEnv: "UNIC_MOBILE_DATA_DIR", fallbackSubdir: "unic-v2", searchPath: .applicationSupportDirectory)
  }

  func cacheDirectoryPath() throws -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_CACHE_DIR") {
      let url = URL(fileURLWithPath: raw, isDirectory: true)
      try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
      return url.resolvingSymlinksInPath().path
    }
    if let group = mobileSharedAppGroupContainerURL() {
      let fileManager = FileManager.default
      let target = mobileAppGroupCacheDirectory(group)
      let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
      try fileManager.createDirectory(at: target, withIntermediateDirectories: true, attributes: attrs)
      return target.resolvingSymlinksInPath().path
    }
    return try resolveDirectory(
      overrideEnv: "UNIC_MOBILE_CACHE_DIR", fallbackSubdir: "unic-cache", searchPath: .cachesDirectory)
  }

  // Count only the app's own containers. Directory enumeration does not follow
  // symlinks. Count each file resource only once.
  private func appStorageUsage(_ json: String) throws -> String {
    guard var usage = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Int] else {
      return json
    }
    let fileManager = FileManager.default
    let keys: Set<URLResourceKey> = [.isRegularFileKey, .fileSizeKey, .fileResourceIdentifierKey]
    var cachedBytesByID: [AnyHashable: Int] = [:]
    var total = 0
    var cache = 0
    let home = URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true)
    let bundle = Bundle.main.bundleURL
    for root in [bundle, home, mobileSharedAppGroupContainerURL()].compactMap({ $0 }) {
      guard let files = fileManager.enumerator(at: root, includingPropertiesForKeys: Array(keys)) else { return json }
      let caches = root.appendingPathComponent("Library/Caches").path + "/"
      for case let file as URL in files {
        guard let values = try? file.resourceValues(forKeys: keys), values.isRegularFile == true,
              let bytes = values.fileSize else { continue }
        let isCache = file.path.hasPrefix(caches)
        if let id = values.fileResourceIdentifier as? AnyHashable {
          if let counted = cachedBytesByID[id] {
            // The picker link can appear before its original in the inbox.
            if !isCache && counted > 0 {
              cache -= counted
              cachedBytesByID[id] = 0
            }
            continue
          }
          cachedBytesByID[id] = isCache ? bytes : 0
        }
        total += bytes
        if isCache { cache += bytes }
      }
      if root == bundle { usage["app_bytes"] = total }
    }
    usage["total_bytes"] = total
    usage["cache_bytes"] = cache
    return String(bytes: try JSONSerialization.data(withJSONObject: usage), encoding: .utf8) ?? ""
  }

  func storageUsage() async throws -> String {
    try await withEngine { engine in
      try self.appStorageUsage(callGoString { engine.getStorageUsage($0) })
    }
  }
}
