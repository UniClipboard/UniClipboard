// Run with the SwiftSyntax libraries shipped with the selected Xcode toolchain.
// Inspect every SwiftUI body, including conditional branches and extension UI.
import Foundation
import SwiftParser
import SwiftSyntax

let inputs: Set<String> = [
  "Button", "Toggle", "Picker", "DatePicker", "TextField", "SecureField", "TextEditor", "Menu",
  "Slider", "Stepper", "Link", "NavigationLink", "ShareLink", "PhotosPicker", "DisclosureGroup",
  "onTapGesture", "onLongPressGesture", "gesture", "highPriorityGesture", "simultaneousGesture",
  "onSubmit", "onDelete", "onMove", "onDrop", "dropDestination", "accessibilityAction", "refreshable",
  "addTarget", "addAction", "addGestureRecognizer", "onKeyPress", "onOpenURL", "onDrag", "onPasteCommand",
  "contextMenu", "swipeActions", "searchable", "draggable", "onChangeOfSelection"
]
let groups: Set<String> = [
  "Form", "List", "Section", "Group", "ScrollView", "HStack", "VStack", "ZStack", "LazyVStack",
  "ForEach", "NavigationStack", "TabView", "NavigationSplitView"
]

func name(_ call: FunctionCallExprSyntax) -> String {
  if let member = call.calledExpression.as(MemberAccessExprSyntax.self) { return member.declName.baseName.text }
  return call.calledExpression.trimmedDescription
}

final class Inventory: SyntaxVisitor {
  let file: String
  let locations: SourceLocationConverter
  var actions = [[String: String]]()
  var locks = [String]()
  var buttons = [String: Int]()

  init(_ file: String, _ tree: SourceFileSyntax) {
    self.file = file
    locations = SourceLocationConverter(fileName: file, tree: tree)
    super.init(viewMode: .sourceAccurate)
  }

  override func visit(_ node: FunctionCallExprSyntax) -> SyntaxVisitorContinueKind {
    let kind = name(node)
    if inputs.contains(kind) {
      let line = locations.location(for: node.calledExpression.endPositionBeforeTrailingTrivia).line
      actions.append(["file": file, "kind": kind, "line": String(line)])
    }
    if ["disabled", "opacity", "allowsHitTesting"].contains(kind), let condition = node.arguments.first?.expression {
      var base = node
      while let parent = base.calledExpression.as(MemberAccessExprSyntax.self)?.base?.as(FunctionCallExprSyntax.self) {
        base = parent
      }
      let expression = condition.tokens(viewMode: .sourceAccurate).map(\.text).joined()
      let target = base.id == node.id ? "content" : name(base)
      if kind == "disabled" && target == "Button" {
        buttons[file + ":Button:" + expression, default: 0] += 1
      } else if groups.contains(target) || target == "Toggle" || (target == "content" && kind != "opacity") {
        let modifier = kind == "disabled" ? "" : kind + ":"
        locks.append([file, target, modifier + expression].joined(separator: ":"))
      }
    }
    return .visitChildren
  }
}

var actions = [[String: String]]()
var locks = [String]()
for file in CommandLine.arguments.dropFirst().sorted() {
  let tree = Parser.parse(source: try String(contentsOfFile: file, encoding: .utf8))
  guard !tree.hasError else { fatalError("Invalid Swift source: " + file) }
  let audit = Inventory(file, tree)
  audit.walk(tree)
  actions += audit.actions
  locks += audit.locks
  for (key, count) in audit.buttons where count > 1 { locks.append(key + ":x" + String(count)) }
}
let inventory: [String: Any] = ["actions": actions, "locks": locks.sorted()]
FileHandle.standardOutput.write(try JSONSerialization.data(withJSONObject: inventory, options: [.sortedKeys]))
