import Foundation

struct IncomingShare {
  private static let handoffLock = NSLock()
  private static var pendingHandoff = false
  private let fileManager = FileManager.default

  static func noteHandoff(_ url: URL?) {
    guard let url, url.scheme?.lowercased() == Bundle.main.bundleIdentifier?.lowercased(),
          url.host?.lowercased() == "share" else { return }
    handoffLock.lock()
    pendingHandoff = true
    handoffLock.unlock()
  }

  static func hasHandoff(consume: Bool = false) -> Bool {
    handoffLock.lock()
    defer { handoffLock.unlock() }
    let pending = pendingHandoff
    if consume { pendingHandoff = false }
    return pending
  }

  private var root: URL? {
    guard let bundleID = Bundle.main.bundleIdentifier else { return nil }
    return fileManager.containerURL(forSecurityApplicationGroupIdentifier: "group.\(bundleID).incoming-share")?
      .appendingPathComponent("incoming-share", isDirectory: true)
  }

  func item(_ id: String) -> URL? {
    guard UUID(uuidString: id)?.uuidString.lowercased() == id, let root else { return nil }
    let url = root.appendingPathComponent(id, isDirectory: true)
    guard let info = try? url.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey]),
          info.isDirectory == true, info.isSymbolicLink != true else { return nil }
    return url
  }

  func ids() -> [String] {
    guard let root else { return [] }
    let entries = (try? fileManager.contentsOfDirectory(at: root, includingPropertiesForKeys: [.creationDateKey])) ?? []
    let ordered = entries.sorted { lhs, rhs in
      let left = (try? lhs.resourceValues(forKeys: [.creationDateKey]))?.creationDate ?? .distantPast
      let right = (try? rhs.resourceValues(forKeys: [.creationDateKey]))?.creationDate ?? .distantPast
      return left == right ? lhs.lastPathComponent < rhs.lastPathComponent : left < right
    }
    return ordered.compactMap { url -> String? in
      let id = url.lastPathComponent
      return item(id) == nil ? nil : id
    }
  }

  func remove(_ id: String) throws {
    guard let dir = item(id), let root else { return }
    let trash = root.appendingPathComponent("removed-\(id)", isDirectory: true)
    try fileManager.moveItem(at: dir, to: trash)
    try? fileManager.removeItem(at: trash)
  }
}
