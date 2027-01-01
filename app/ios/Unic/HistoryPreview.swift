import ImageIO
import SwiftUI
import UnicCore
import UniformTypeIdentifiers

// The cache owns temporary files, never Engine leases or decoded bitmaps.
// An active decoder or zoom view keeps its own reference across eviction.
final class HistoryPreview {
  private static let byteLimit: Int64 = 32 << 20

  final class Cache {
    fileprivate let decoded: NSCache<NSString, NSNumber>
    // Lookups, exports and eviction all run on the host's serial Engine queue.
    fileprivate var files = [HistoryPreview]()
    fileprivate let host: EngineHost

    // Keep only revision-keyed eligibility across suspension. Temporary files
    // and image data still belong to the previous cache.
    init(_ host: EngineHost, keepingDecodedFrom previous: Cache? = nil) {
      decoded = previous?.decoded ?? NSCache<NSString, NSNumber>()
      self.host = host
      decoded.countLimit = 160
    }

    fileprivate func lookup(_ key: NSString, size: Int64) -> HistoryPreview? {
      guard let index = files.firstIndex(where: { $0.fileKey == key }) else { return nil }
      let file = files.remove(at: index)
      guard file.size == size, let attributes = try? FileManager.default.attributesOfItem(atPath: file.path),
            attributes[.size] as? Int64 == size else { return nil }
      files.append(file)
      return file
    }

    fileprivate func insert(_ file: HistoryPreview) {
      files.append(file)
      while files.count > 8 || files.reduce(0, { $0 + $1.size }) > byteLimit {
        files.removeFirst()
      }
    }
  }

  private weak var cache: Cache?
  private let fileKey: NSString?
  private let size: Int64
  let path: String
  let temporary: Bool

  private init(path: String, fileKey: NSString? = nil, size: Int64 = 0, cache: Cache? = nil) {
    self.fileKey = fileKey
    self.path = path
    self.size = size
    self.cache = cache
    self.temporary = fileKey != nil
  }

  deinit {
    if temporary {
      let url = URL(fileURLWithPath: path)
      Task.detached(priority: .utility) { try? FileManager.default.removeItem(at: url) }
    }
  }

  @MainActor
  static func load(_ clip: Clip, state: AppState) async throws -> HistoryPreview? {
    guard state.active, !Task.isCancelled else { return nil }
    let host = state.host
    if clip.displayKind == .image {
      guard let path = try object(await host.imagePreview(clip.id))["path"] as? String else { return nil }
      return HistoryPreview(path: path)
    }
    guard clip.displayKind == .file, clip.parts?.count == 1,
          let part = clip.parts?.first, part.kind == "file", part.available,
          part.size > 0, part.size <= byteLimit else { return nil }
    let cache = state.previews
    // A dispatched block cannot see cancellation of the awaiting Swift task.
    let work = Progress.discreteProgress(totalUnitCount: 1)
    let file = try await withTaskCancellationHandler {
      try await host.withEngine { engine -> HistoryPreview? in
        guard !work.isCancelled, host.isForeground else { return nil }
        if let hit = cache.lookup(key(clip), size: part.size) { return hit }
        return try export(clip, engine: engine, cache: cache, work: work)
      }
    } onCancel: { work.cancel() }
    guard !Task.isCancelled, cache === state.previews else { return nil }
    return file
  }

  private static func export(_ clip: Clip, engine: MobileEngine, cache: Cache,
                             work: Progress) throws -> HistoryPreview? {
    let handle = try object(callGoString { engine.retainHistoryContent(clip.id, error: $0) })
    guard let lease = handle["lease_id"] as? String else { throw NativeFailure.malformed }
    defer { try? engine.releaseContent(lease) }
    guard let content = handle["content"] as? Fields, let parts = content["parts"] as? [Fields],
          parts.count == 1, parts[0]["kind"] as? String == "file", let part = parts[0]["id"] as? String,
          let size = parts[0]["size"] as? Int64, size == clip.parts?.first?.size,
          try imageHeader(engine, lease: lease, part: part), !work.isCancelled else { return nil }
    let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    let preview = HistoryPreview(path: url.path, fileKey: key(clip), size: size, cache: cache)
    var written: Int64 = 0
    try engine.exportPart(toFile: lease, partID: part, destPath: url.path, ret0_: &written)
    guard written == size, !work.isCancelled else { return nil }
    cache.insert(preview)
    return preview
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

  private static func key(_ clip: Clip) -> NSString { "\(clip.id):\(clip.revision)" as NSString }

  @MainActor
  static func canCopy(_ clip: Clip, state: AppState) -> Bool {
    clip.canCopy || clip.displayKind == .file && state.previews.decoded.object(forKey: key(clip))?.boolValue == true
  }

  @MainActor
  static func matchesFile(_ clip: Clip, state: AppState) async throws -> Bool {
    if state.previews.decoded.object(forKey: key(clip)) != nil { return true }
    guard let source = try await load(clip, state: state) else { return false }
    return await source.thumbnail(width: 32, target: .card) != nil
  }

  func recordDecodedFile(copyable: Bool) {
    if let fileKey { cache?.decoded.setObject(NSNumber(value: copyable), forKey: fileKey) }
  }

  func thumbnail(width: Int, target: HistoryImageDecoder.Target) async -> UIImage? {
    let result = await HistoryImageDecoder.shared.thumbnail(sourceFile: self, width: width, target: target)
    guard !Task.isCancelled else { return nil }
    if result == nil, let cache, target == .card || target == .detail {
      try? await cache.host.queued { cache.files.removeAll { $0 === self } }
    }
    return result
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
  var previewFinished: (() -> Void)? = nil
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
      .task(id: state.active ? "\(key)-\(previewFinished != nil)" : "") {
        guard state.active else { return }
        defer { if !Task.isCancelled { previewFinished?() } }
        if image != nil {
          if clip.displayKind == .file { _ = try? await HistoryPreview.matchesFile(clip, state: state) }
          return
        }
        guard let source = try? await HistoryPreview.load(clip, state: state),
              let result = await source.thumbnail(width: pixels, target: .card), !Task.isCancelled else { return }
        thumbnail = (key, result)
      }
  }
}
