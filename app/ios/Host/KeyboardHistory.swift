import Foundation

/// Shared by the app's snapshot writer and the keyboard's live refresh.
struct KeyboardHistory {
  private static let recentLimit = 50
  private static let pinnedLimit = 25

  let revision: String
  let items: [[String: Any]]

  static func load(_ list: (Int, Bool) throws -> String?) rethrows -> KeyboardHistory? {
    func decode(_ json: String?) -> [String: Any]? {
      guard let json else { return nil }
      return try? JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any]
    }

    guard let recent = decode(try list(recentLimit, false)) else { return nil }
    // A failed pin lookup must not discard a usable recent page.
    let pinned = decode(try? list(pinnedLimit, true))
    var seen = Set<String>()
    var items: [[String: Any]] = []
    for (page, limit) in [(recent, recentLimit), (pinned ?? [:], pinnedLimit)] {
      guard let rows = page["items"] as? [[String: Any]] else { continue }
      for row in rows.prefix(limit) {
        guard let id = row["id"] as? String, seen.insert(id).inserted else { continue }
        items.append(row)
      }
    }
    return KeyboardHistory(revision: recent["history_revision"] as? String ?? "0", items: items)
  }

  // Recent rows can themselves contain more than a full page of pins.
  static func pinnedItems<Item>(_ items: [Item], where isPinned: (Item) -> Bool) -> [Item] {
    Array(items.filter(isPinned).prefix(pinnedLimit))
  }
}
