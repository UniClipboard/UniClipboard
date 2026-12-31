import Foundation

@main
enum KeyboardHistoryTests {
  static func main() throws {
    func page(_ ids: [Int]) throws -> String {
      let rows = ids.map { ["id": String($0)] }
      let data = try JSONSerialization.data(withJSONObject: ["items": rows, "history_revision": "7"])
      return String(bytes: data, encoding: .utf8) ?? ""
    }

    func check(_ recent: [Int], _ pins: [Int], expected: [Int]) throws {
      let recentJSON = try page(recent)
      let pinnedJSON = try page(pins)
      var calls: [Int] = []
      let history = KeyboardHistory.load { limit, pinned in
        calls.append(limit)
        return pinned ? pinnedJSON : recentJSON
      }
      precondition(calls == [50, 25])
      precondition(history?.revision == "7")
      precondition(history?.items.compactMap { $0["id"] as? String } == expected.map { String($0) })
    }

    // With 49 newer clips the pin overlaps. With 50 it is only in the second page.
    let recent = Array(0..<50)
    try check(recent, [49], expected: recent)
    try check(recent, [50], expected: Array(0...50))
    try check(recent, Array(50..<75), expected: Array(0..<75))
    try check(recent, [1, 50, 50, 51], expected: Array(0...51))
    try check(Array(0..<51), Array(100..<126), expected: recent + Array(100..<125))
    let recentJSON = try page(recent)
    let fallback = KeyboardHistory.load { _, pinned in pinned ? nil : recentJSON }
    precondition(fallback?.items.count == 50)
    let failedPins = try KeyboardHistory.load { _, pinned in
      if pinned { throw CocoaError(.fileReadUnknown) }
      return recentJSON
    }
    precondition(failedPins?.items.count == 50)
    precondition(KeyboardHistory.load { _, _ in nil } == nil)
    precondition(KeyboardHistory.pinnedItems(recent) { $0.isMultiple(of: 2) } == Array(stride(from: 0, to: 50, by: 2)))
    precondition(KeyboardHistory.pinnedItems(recent) { _ in true } == Array(0..<25))
  }
}
