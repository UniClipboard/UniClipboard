// Shared by the app, Shortcuts and both extensions. Reading encoded images
// does not imply the host can write and verify their original bytes.
enum IOSClipboardFormats {
  static let images = [
    "image/png", "image/jpeg", "image/tiff", "image/webp", "image/gif", "image/heic", "image/heif",
  ]
  private static let text = ["text/plain", "text/html"]
  static let read = text + images
  static let write = text + ["image/png"]
}
