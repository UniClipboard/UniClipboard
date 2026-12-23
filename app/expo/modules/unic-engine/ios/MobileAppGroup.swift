import Foundation

// The app and its extensions must agree on both the variant and the lock root.
func mobileSharedAppGroupContainerURL() -> URL? {
  guard var id = Bundle.main.bundleIdentifier, !id.isEmpty else { return nil }
  for suffix in [".Keyboard", ".Share"] where id.hasSuffix(suffix) {
    id.removeLast(suffix.count)
  }
  let groupID = id == "app.uniclipboard.UniClipboard.dev" ? "group.\(id)" : "group.\(id).incoming-share"
  return FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: groupID)
}

func mobileAppGroupDataDirectory(_ group: URL) -> URL {
  group.appendingPathComponent("Library/Application Support/unic-v2", isDirectory: true)
}

func mobileAppGroupCacheDirectory(_ group: URL) -> URL {
  group.appendingPathComponent("Library/Caches/unic-cache", isDirectory: true)
}

private func mobileShareExitVersionURL() throws -> URL {
  guard let group = mobileSharedAppGroupContainerURL() else { throw CocoaError(.fileNoSuchFile) }
  return group.appendingPathComponent("incoming-share/.share-exit-version")
}

// Persist the counter before enabling Send. Atomic replacement at dismissal
// preserves the original counter if the extension stops or the disk fills up.
func recordMobileShareVersion(_ changeCount: Int) throws {
  try Data(String(changeCount).utf8).write(to: mobileShareExitVersionURL(), options: .atomic)
}

func mobileShareRequiresManualCapture(_ changeCount: Int) -> Bool {
  do {
    let raw = try String(contentsOf: mobileShareExitVersionURL(), encoding: .utf8)
    guard let saved = Int(raw), saved >= 0 else { return true }
    return saved == changeCount
  } catch let error as CocoaError where error.code == .fileReadNoSuchFile {
    return false // No native share has created a marker.
  } catch {
    return true // An unreadable marker must never authorize automatic capture.
  }
}
