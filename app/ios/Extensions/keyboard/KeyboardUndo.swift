import Foundation

struct KeyboardUndo {
  struct Cursor: Equatable {
    let document: UUID
    let before: String?
    let after: String?
    let selected: String?
  }

  // Keep only process-local fingerprints, never a history of the host's text.
  private struct Entry {
    let document: UUID
    let beforeHash: Int
    let afterHash: Int?
    let count: Int

    func matches(_ cursor: Cursor) -> Bool {
      cursor.document == document && cursor.selected?.isEmpty != false &&
        cursor.before?.hashValue == beforeHash && cursor.after?.hashValue == afterHash
    }
  }

  private var entries: [Entry] = []
  var isEmpty: Bool { entries.isEmpty }

  mutating func removeAll() {
    entries.removeAll()
  }

  mutating func validate(at cursor: Cursor) {
    if let last = entries.last, !last.matches(cursor) { removeAll() }
  }

  mutating func record(_ text: String, at cursor: Cursor) {
    // Undo issues one proxy deletion per character. Never replay a bulk insert this way.
    guard text.utf8.count <= 4096 else { removeAll(); return }
    validate(at: cursor)
    let before = cursor.before ?? ""
    let expected = before + text
    let count = text.count
    // A combining mark can join the preceding character. Backspace would
    // then remove text that was already present before the insertion.
    guard cursor.selected?.isEmpty != false, count > 0,
          expected.count == before.count + count else {
      removeAll()
      return
    }
    entries.append(Entry(document: cursor.document, beforeHash: expected.hashValue,
                         afterHash: cursor.after?.hashValue, count: count))
  }

  mutating func pop(at cursor: Cursor) -> Int? {
    validate(at: cursor)
    return entries.popLast()?.count
  }
}
