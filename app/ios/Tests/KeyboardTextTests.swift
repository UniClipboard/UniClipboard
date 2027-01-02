// From app/ios:
// swiftc Host/KeyboardSnapshotModels.swift Tests/KeyboardTextTests.swift -o /tmp/keyboard-text
// /tmp/keyboard-text
import Foundation

@main
enum KeyboardTextTests {
  static func main() throws {
    typealias Policy = KeyboardTextPolicy
    let spaces = String(repeating: " ", count: 8000)
    let long = spaces + "中文" + String(repeating: "a", count: 65536)
    precondition(Policy.preview(long).hasPrefix("中文"))
    precondition(Policy.preview(spaces + "short") == spaces + "short")
    precondition(Policy.preview(spaces + "unic-pair:" + long).hasPrefix("unic-pair:"))
    precondition(Policy.readLimit(textBytes: 65536) == 65536)
    precondition(Policy.readLimit(textBytes: 65537) == 1048576)
    precondition(Policy.readLimit(textBytes: 1048576) == 1048576)
    precondition(Policy.readLimit(textBytes: 1048577) == 65536)
    precondition(Policy.readLimit(textBytes: nil) == 1048576)
    precondition(Policy.action(bytes: 70 * 1024) == .insert)
    precondition(Policy.action(bytes: 262144) == .insert)
    precondition(Policy.action(bytes: 262145) == .confirm)
    precondition(Policy.action(bytes: 1048576) == .confirm)
    precondition(Policy.action(bytes: 1048577) == .copyInApp)
    let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: directory) }
    for bytes in [71680, 262144, 262145, 1048576, 1048577] {
      let tail = "中文\nEND-OF-TEXT"
      let text = spaces + String(repeating: "a", count: bytes - spaces.utf8.count - tail.utf8.count) + tail
      let data = Data(text.utf8)
      let name = Policy.filename(data)
      let url = directory.appendingPathComponent(name)
      precondition(Policy.load(name, in: directory) == nil)
      try data.write(to: url)
      precondition(Policy.load(name, in: directory) == (bytes > Policy.maximum ? nil : text))
      try data.prefix(65536).write(to: url)
      precondition(Policy.load(name, in: directory) == nil)
    }
  }
}
