import CoreGraphics
import Foundation

func contentWindow() -> [String: Any]? {
    let entries = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
    return entries.first { entry in
        guard let owner = entry[kCGWindowOwnerName as String] as? String,
              let layer = entry[kCGWindowLayer as String] as? Int,
              let bounds = entry[kCGWindowBounds as String] as? [String: NSNumber],
              let width = bounds["Width"], let height = bounds["Height"] else { return false }
        return layer == 0 && width.intValue > 450 && height.intValue > 300
            && (owner.lowercased().contains("unic") || owner.lowercased() == "gui-go")
    }
}

guard let window = contentWindow(),
      let number = window[kCGWindowNumber as String],
      let pid = window[kCGWindowOwnerPID as String] as? Int32 else {
    fputs("No visible Unic content window.\n", stderr)
    exit(1)
}
if CommandLine.arguments[2] == "settings" {
    for keyDown in [true, false] {
        guard let event = CGEvent(keyboardEventSource: nil, virtualKey: 43, keyDown: keyDown) else {
            fputs("Cannot create the Open Settings key event.\n", stderr)
            exit(1)
        }
        event.flags = .maskCommand
        event.postToPid(pid)
    }
    Thread.sleep(forTimeInterval: 1.5)
}
let screenshot = Process()
screenshot.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
screenshot.arguments = ["-x", "-l", String(describing: number), CommandLine.arguments[1]]
try screenshot.run()
screenshot.waitUntilExit()
exit(screenshot.terminationStatus)
