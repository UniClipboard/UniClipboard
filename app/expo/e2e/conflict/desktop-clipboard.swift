import AppKit
import Foundation

let arguments = CommandLine.arguments
guard arguments.count == 3, arguments[2].hasPrefix("org.uniclipboard.e2e.") else {
    exit(2)
}

let board = NSPasteboard(name: NSPasteboard.Name(arguments[2]))
switch arguments[1] {
case "read":
    if let text = board.string(forType: .string) {
        FileHandle.standardOutput.write(Data(text.utf8))
    }
case "release":
    board.releaseGlobally()
default:
    exit(2)
}
