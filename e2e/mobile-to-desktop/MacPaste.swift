// AppKit receiver for a supervised, synthetic system clipboard round trip.
import AppKit
import CryptoKit

let board = NSPasteboard.general
let args = CommandLine.arguments
guard args.count >= 2 else { exit(2) }

func digest(_ data: Data) -> String {
    SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
}

func pixels(_ data: Data) -> Data? {
    guard let image = NSBitmapImageRep(data: data),
          image.pixelsWide > 0, image.pixelsHigh > 0,
          image.pixelsWide <= 1024, image.pixelsHigh <= 1024 else { return nil }
    var result = Data()
    for y in 0..<image.pixelsHigh {
        for x in 0..<image.pixelsWide {
            guard let c = image.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { return nil }
            for value in [c.redComponent, c.greenComponent, c.blueComponent, c.alphaComponent] {
                result.append(UInt8(clamping: Int((value * 255).rounded())))
            }
        }
    }
    return result
}

switch args[1] {
case "generation":
    print(board.changeCount)
case "publish":
    let data = FileHandle.standardInput.readDataToEndOfFile()
    let item = NSPasteboardItem()
    guard item.setData(data, forType: .string) else { exit(1) }
    let started = DispatchTime.now().uptimeNanoseconds
    board.prepareForNewContents(with: .currentHostOnly)
    guard board.writeObjects([item]) else { exit(1) }
    let elapsed = DispatchTime.now().uptimeNanoseconds - started
    guard board.data(forType: .string) == data else { exit(3) }
    print(board.changeCount, elapsed)
case "copy":
    let data = FileHandle.standardInput.readDataToEndOfFile()
    let type: NSPasteboard.PasteboardType = args[2] == "png" ? .png : .string
    board.prepareForNewContents(with: .currentHostOnly)
    guard board.setData(data, forType: type) else { exit(1) }
    print(board.changeCount)
case "paste":
    let input = FileHandle.standardInput.readDataToEndOfFile()
    let png = args[2] == "png"
    let generation = board.changeCount
    guard let supplied = board.data(forType: png ? .png : .string),
          digest(supplied) == digest(input) else { exit(3) }
    _ = NSApplication.shared
    let view = NSTextView(frame: NSRect(x: 0, y: 0, width: 320, height: 180))
    view.isRichText = true
    view.importsGraphics = true
    view.paste(nil)
    guard board.changeCount == generation else { exit(4) }
    if png {
        guard let text = view.textStorage, text.length == 1,
              let item = text.attribute(.attachment, at: 0, effectiveRange: nil) as? NSTextAttachment,
              let bytes = item.fileWrapper?.regularFileContents ?? item.image?.tiffRepresentation,
              let actual = pixels(bytes), let expected = pixels(input), actual == expected else { exit(5) }
    } else {
        guard Data(view.string.utf8) == input else { exit(6) }
    }
    print(generation)
default:
    exit(2)
}
