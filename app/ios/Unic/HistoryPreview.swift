import ImageIO
import SwiftUI
import UnicCore
import UniformTypeIdentifiers

// Keep an exported original only while its viewer needs it. Representation
// previews belong to the binding's cache and must not be deleted here.
final class HistoryPreview {
  private static let byteLimit: Int64 = 32 << 20
  let path: String
  let temporary: Bool

  private init(path: String, temporary: Bool) {
    self.path = path
    self.temporary = temporary
  }

  deinit {
    if temporary { try? FileManager.default.removeItem(atPath: path) }
  }

  static func load(_ clip: Clip, host: EngineHost) async throws -> HistoryPreview? {
    if clip.displayKind == .image {
      guard let path = try object(await host.imagePreview(clip.id))["path"] as? String else { return nil }
      return HistoryPreview(path: path, temporary: false)
    }
    guard !Task.isCancelled, clip.displayKind == .file, clip.totalBytes <= byteLimit else { return nil }
    return try await host.withEngine { engine in
      let handle = try object(callGoString { engine.retainHistoryContent(clip.id, error: $0) })
      guard let lease = handle["lease_id"] as? String else { throw NativeFailure.malformed }
      defer { try? engine.releaseContent(lease) }
      guard let content = handle["content"] as? Fields, let parts = content["parts"] as? [Fields],
            parts.count == 1, parts[0]["kind"] as? String == "file", let part = parts[0]["id"] as? String,
            let size = parts[0]["size"] as? Int64, size > 0, size <= byteLimit,
            try imageHeader(engine, lease: lease, part: part) else { return nil }
      let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
      let preview = HistoryPreview(path: url.path, temporary: true)
      var written: Int64 = 0
      try engine.exportPart(toFile: lease, partID: part, destPath: url.path, ret0_: &written)
      return written == size ? preview : nil
    }
  }

  // Sniff a bounded prefix. In particular, do not export an entire archive
  // just because it appeared in the visible portion of the history list.
  private static func imageHeader(_ engine: MobileEngine, lease: String, part: String) throws -> Bool {
    let stream = try engine.openPart(lease, partID: part)
    defer { try? stream.close() }
    let data = try stream.readChunk(64 << 10)
    guard let source = CGImageSourceCreateWithData(data as CFData, nil),
          let identifier = CGImageSourceGetType(source) as String? else { return false }
    return UTType(identifier)?.conforms(to: .image) == true
  }

  func thumbnail(width: Int, target: HistoryImageDecoder.Target) async -> UIImage? {
    await HistoryImageDecoder.shared.thumbnail(sourceFile: self, width: width, target: target)
  }
}

struct PreviewedImageID: PreferenceKey {
  static let defaultValue: String? = nil
  static func reduce(value: inout String?, nextValue: () -> String?) { value = value ?? nextValue() }
}

struct HistoryThumbnail: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.displayScale) private var scale
  let clip: Clip
  let edge: CGFloat
  @State private var thumbnail: (key: String, image: UIImage)?
  var body: some View {
    let pixels = Int(ceil(edge * scale))
    let key = "\(clip.id)-\(clip.revision)-\(pixels)"
    let image = thumbnail?.key == key ? thumbnail?.image : nil
    Group {
      if let image {
        Image(uiImage: image).resizable().scaledToFill()
      } else {
        Glyph(clip.displayKind.icon, edge * 0.55).foregroundStyle(clip.displayKind.tint)
      }
    }.frame(width: edge, height: edge).background(clip.displayKind.tint.opacity(0.11))
      .clipShape(RoundedRectangle(cornerRadius: 10))
      .preference(key: PreviewedImageID.self, value: image == nil ? nil : clip.id)
      .task(id: key) {
        guard image == nil, let source = try? await HistoryPreview.load(clip, host: state.host),
              let result = await source.thumbnail(width: pixels, target: .card), !Task.isCancelled else { return }
        thumbnail = (key, result)
      }
  }
}
