import CoreGraphics
import Foundation

let entries = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
let window = entries.first { entry in
    guard let owner = entry[kCGWindowOwnerName as String] as? String,
          let layer = entry[kCGWindowLayer as String] as? Int,
          let bounds = entry[kCGWindowBounds as String] as? [String: NSNumber],
          let width = bounds["Width"], let height = bounds["Height"] else { return false }
    return layer == 0 && width.intValue > 450 && height.intValue > 300
        && ["uniclipboard", "unic-desktop", "gui-go", "unic-gui"].contains(owner.lowercased())
}
guard let window, let number = window[kCGWindowNumber as String] else {
    fputs("No visible UniClipboard content window.\n", stderr)
    exit(1)
}
let screenshot = Process()
screenshot.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
screenshot.arguments = ["-x", "-l", String(describing: number), CommandLine.arguments[1]]
try screenshot.run()
screenshot.waitUntilExit()
exit(screenshot.terminationStatus)
