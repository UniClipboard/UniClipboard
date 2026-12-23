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

// A native share can end while the containing app is stopped. Keep only the
// system change counter. A later copy must still take the normal capture path.
func mobileShareExitVersionURL() -> URL? {
  mobileSharedAppGroupContainerURL()?.appendingPathComponent("incoming-share/.share-exit-version")
}
