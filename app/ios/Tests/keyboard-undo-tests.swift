// From app/ios:
// swiftc Extensions/keyboard/KeyboardUndo.swift Tests/keyboard-undo-tests.swift -o /tmp/keyboard-undo
// /tmp/keyboard-undo
import Foundation

@main
enum KeyboardUndoTests {
  static func main() {
    let document = UUID()
    func cursor(_ before: String?, _ after: String? = nil, selected: String? = nil,
                id: UUID? = nil) -> KeyboardUndo.Cursor {
      KeyboardUndo.Cursor(document: id ?? document, before: before, after: after, selected: selected)
    }

    let pending = cursor("A", "B")
    precondition(pending == cursor("A", "B"))
    precondition(pending != cursor("A", "B", id: UUID()))
    precondition(pending != cursor("A", "B", selected: "x"))
    precondition(pending != cursor("AB", ""))
    var undo = KeyboardUndo()
    undo.record("x", at: cursor("A"))
    undo.record(String(repeating: "a", count: 4097), at: cursor("Ax"))
    precondition(undo.isEmpty)
    undo.record(String(repeating: "a", count: 4096), at: cursor("A"))
    precondition(!undo.isEmpty)
    undo.removeAll()

    undo.record("xy", at: cursor("ABC", "!"))
    undo.validate(at: cursor("ABCxy", "!"))
    undo.record(" ", at: cursor("ABCxy", "!"))
    undo.record("👩🏽‍💻", at: cursor("ABCxy ", "!"))
    precondition(undo.pop(at: cursor("ABCxy 👩🏽‍💻", "!")) == 1)
    undo.validate(at: cursor("ABCxy ", "!"))
    precondition(undo.pop(at: cursor("ABCxy ", "!")) == 1)
    precondition(undo.pop(at: cursor("ABCxy", "!")) == 2)
    precondition(undo.isEmpty)

    for changed in [
      cursor("ABC", "xy"), cursor("ABCxy", selected: "z"), cursor("ABCxy", id: UUID()),
      cursor("ABCxy", "!"), cursor("DEFxy"), cursor(nil), cursor("xy"), cursor("ABC")
    ] {
      undo.record("C", at: cursor("AB"))
      undo.record("xy", at: cursor("ABC"))
      precondition(undo.pop(at: changed) == nil && undo.isEmpty)
    }
    undo.record("xy", at: cursor("ABC"))
    undo.validate(at: cursor("ABC", "xy"))
    precondition(undo.pop(at: cursor("ABCxy")) == nil)
    undo.record("xy", at: cursor("ABC", selected: "z"))
    precondition(undo.isEmpty)
    undo.record("\u{301}", at: cursor("e"))
    precondition(undo.isEmpty)
    undo.record("xy", at: cursor(nil))
    precondition(undo.pop(at: cursor("xy")) == 2)
    undo.record("xy", at: cursor("ABC"))
    undo.record("z", at: cursor("other"))
    precondition(undo.pop(at: cursor("otherz")) == 1 && undo.isEmpty)
  }
}
