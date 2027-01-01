import Foundation
import UIKit
import UnicCore
import UniformTypeIdentifiers

// Compiled into the main app and keyboard extension. The marker is local to a
// single write and only proves ownership alongside its observed change count.
enum IOSClipboard {
  private static let markerType = "app.uniclipboard.local-pasteboard-write"
  private static let maxCaptureImageBytes: Int64 = 32 * 1024 * 1024

  struct Version: Codable, Equatable {
    let changeCount: Int
    let writeID: String?

    var copyID: String {
      guard let writeID else { return "\(changeCount):" }
      return "unic-image-write:\(writeID):\(changeCount)"
    }
  }

  struct Metadata: Equatable {
    let changeCount: Int
    let hasWriteMarker: Bool
    let hasStrings: Bool
    let hasImages: Bool
    let isEmpty: Bool

    func matches(_ version: Version) -> Bool {
      changeCount == version.changeCount && hasWriteMarker == (version.writeID != nil)
    }
  }

  private struct TextRead: Decodable {
    let text: String
    let truncated: Bool
  }

  enum Content {
    case text(String)
    case image(UIImage)
    case png(Data)

    // The binding can return a valid UTF-8 prefix shorter than the byte limit.
    // Only the explicit completeness flag permits a whole-item clipboard write.
    static func completeText(_ json: String) throws -> Content? {
      let value = try JSONDecoder().decode(TextRead.self, from: Data(json.utf8))
      guard !value.truncated, !value.text.isEmpty else { return nil }
      return .text(value.text)
    }

    static func receivedImage(_ data: Data, mime: String) -> Content? {
      guard mime == "image/png",
            data.starts(with: [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
            UIImage(data: data) != nil else { return nil }
      return .png(data)
    }

    fileprivate var item: [String: Any]? {
      switch self {
      case .text(let text): return [UTType.utf8PlainText.identifier: text]
      case .png(let data): return [UTType.png.identifier: data]
      case .image(let image): return image.pngData().map { [UTType.png.identifier: $0] }
      }
    }

    fileprivate func matches(_ item: [String: Any]) -> Bool {
      switch self {
      case .text(let text):
        guard let expected = item[UTType.utf8PlainText.identifier] as? String else { return false }
        return expected.utf8.elementsEqual(text.utf8)
      case .png(let data): return (item[UTType.png.identifier] as? Data) == data
      case .image: return false
      }
    }
  }

  struct Snapshot {
    let version: Version
    let content: Content?
    let metadata: Metadata
    let encodedImage: EncodedImage?
    let captureFailure: String?

    var hasSupportedType: Bool { metadata.hasStrings || metadata.hasImages }
    var isEmpty: Bool { metadata.isEmpty }
  }

  struct EncodedImage {
    let data: Data
    let mime: String
  }

  enum UploadImageError: Error {
    case invalidImage
    case sizeLimit
  }

  enum Handling: String, Codable {
    case applied, captured, unconfirmed
  }

  struct State: Codable {
    let version: Version
    let handling: Handling

    func handling(for version: Version) -> Handling? {
      guard self.version == version else { return nil }
      if handling == .applied && version.writeID == nil { return nil }
      return handling
    }

    static func classify(_ version: Version, using state: State?) -> Handling? {
      if let handling = state?.handling(for: version) { return handling }
      // A process can stop between setItems and recording its receipt. A
      // marker with no corresponding recorded write is ambiguous. If its
      // recorded generation differs, this snapshot is a separate copy.
      if let writeID = version.writeID, state?.version.writeID != writeID { return .unconfirmed }
      return nil
    }
  }

  enum WriteResult {
    case unavailable
    case unconfirmed(Snapshot?)
    case applied(Snapshot)
  }

  struct UnconfirmedWrite {
    // An unstable read cannot identify even the candidate version. In that
    // case retain the first readable snapshot locally.
    let version: Version?

    func includes(_ candidate: Version) -> Bool {
      version == nil || version == candidate
    }
  }

  static func version(of board: UIPasteboard) -> Version? {
    let count = board.changeCount
    let writeID: String?
    if board.contains(pasteboardTypes: [markerType]),
       let data = board.data(forPasteboardType: markerType), data.count == 36,
       let value = String(data: data, encoding: .utf8), UUID(uuidString: value) != nil {
      writeID = value
    } else {
      writeID = nil
    }
    guard board.changeCount == count else { return nil }
    return Version(changeCount: count, writeID: writeID)
  }

  static func metadata(of board: UIPasteboard) -> Metadata? {
    let count = board.changeCount
    let metadata = Metadata(
      changeCount: count,
      hasWriteMarker: board.contains(pasteboardTypes: [markerType]),
      hasStrings: board.hasStrings,
      hasImages: board.hasImages || hasEncodedImageOffer(board),
      isEmpty: board.numberOfItems == 0
    )
    return board.changeCount == count ? metadata : nil
  }

  private static func hasEncodedImageOffer(_ board: UIPasteboard) -> Bool {
    board.types.contains {
      $0.lowercased().hasPrefix("image/") || UTType($0)?.conforms(to: .image) == true
    }
  }

  static func read(_ board: UIPasteboard, expected: Version? = nil, maxImageBytes: Int64 = maxCaptureImageBytes)
    -> Snapshot? {
    guard let before = version(of: board), expected == nil || expected == before else { return nil }
    return readForUpload(board, expected: before, maxImageBytes: maxImageBytes)?.snapshot
  }

  static func readForUpload(_ board: UIPasteboard, expected: Version, maxImageBytes: Int64 = maxCaptureImageBytes)
    -> (snapshot: Snapshot, encodedImage: EncodedImage?)? {
    guard version(of: board) == expected,
          let metadata = metadata(of: board), metadata.changeCount == expected.changeCount else { return nil }
    let capture: Capture
    if !metadata.hasImages, metadata.hasStrings, let string = board.string, !string.isEmpty {
      capture = Capture(content: .text(string))
    } else {
      capture = readImage(board, metadata: metadata, maxImageBytes: maxImageBytes)
    }
    guard version(of: board) == expected else { return nil }
    let snapshot = Snapshot(version: expected, content: capture.content, metadata: metadata,
                            encodedImage: capture.encodedImage, captureFailure: capture.failure)
    return (snapshot, capture.encodedImage)
  }

  private struct Capture {
    var content: Content?
    var encodedImage: EncodedImage?
    var failure: String?
  }

  private static func imageChoice(
    _ board: UIPasteboard, metadata: Metadata, maxImageBytes: Int64
  ) -> [String: Any]? {
    // Keep native indices intact. An unknown image UTI blocks a bitmap
    // fallback when no supported encoded representation is available.
    var offers = board.types.map { ["token": $0] }
    if metadata.hasImages {
      offers.append(["token": "image/unsupported"])
    }
    let request: [String: Any] = [
      "offers": offers,
      "supported": IOSClipboardFormats.images,
      // UIPasteboard.types order has not passed native owner-order acceptance.
      "owner_ordered": false,
      "bitmap_available": metadata.hasImages,
      "host_max_bytes": maxImageBytes
    ]
    var error: NSError?
    let raw: String?
    if let payload = try? JSONSerialization.data(withJSONObject: request) {
      raw = MobileDecideImageCapture(String(bytes: payload, encoding: .utf8) ?? "", &error)
    } else {
      raw = nil
    }
    guard error == nil, let data = raw?.data(using: .utf8) else { return nil }
    return try? JSONSerialization.jsonObject(with: data) as? [String: Any]
  }

  private static func readImage(_ board: UIPasteboard, metadata: Metadata, maxImageBytes: Int64) -> Capture {
    guard let choice = imageChoice(board, metadata: metadata, maxImageBytes: maxImageBytes),
          let action = choice["action"] as? String else { return Capture(failure: "unavailable") }
    var content: Content?
    var encodedImage: EncodedImage?
    var captureFailure: String?
    switch action {
    case "read_encoded":
      guard let token = choice["token"] as? String,
            let mime = choice["mime"] as? String,
            let bytes = board.data(forPasteboardType: token), !bytes.isEmpty else {
        captureFailure = "unavailable"
        break
      }
      let limit = choice["max_bytes"] as? Int64 ?? maxImageBytes
      if Int64(bytes.count) > limit {
        captureFailure = "limit_exceeded"
      } else {
        encodedImage = EncodedImage(data: bytes, mime: mime)
        if mime == "image/png" { content = .png(bytes) }
      }
    case "derived_bitmap_png":
      content = board.image.map(Content.image)
      if content == nil { captureFailure = "unavailable" }
    case "reject":
      captureFailure = choice["code"] as? String ?? "unsupported"
    case "none":
      break
    default:
      captureFailure = "unavailable"
    }
    return Capture(content: content, encodedImage: encodedImage, failure: captureFailure)
  }
}

extension IOSClipboard {
  static func renderUploadPNG(_ image: UIImage) throws -> Data {
    let width = image.size.width * image.scale
    let height = image.size.height * image.scale
    guard width.isFinite, height.isFinite, width > 0, height > 0 else {
      throw UploadImageError.invalidImage
    }
    // UIKit can decode the source when drawing a thumbnail. Check the source
    // dimensions as well as limiting the standard-range output bitmap.
    guard width <= 64_000_000 / height else { throw UploadImageError.sizeLimit }
    let scale = min(1, 3072 / max(width, height))
    let size = CGSize(width: max(1, floor(width * scale)), height: max(1, floor(height * scale)))
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    format.preferredRange = .standard
    return try autoreleasepool {
      let data = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in
        image.draw(in: CGRect(origin: .zero, size: size))
      }
      guard !data.isEmpty else { throw UploadImageError.invalidImage }
      guard Int64(data.count) <= MobileRepresentationImportMaxBytes() else { throw UploadImageError.sizeLimit }
      return data
    }
  }

  static func write(_ content: Content, to board: UIPasteboard, expected: Version? = nil, expires: Date? = nil)
    -> WriteResult {
    guard var item = content.item, let before = version(of: board),
          expected == nil || expected == before else { return .unavailable }
    let id = UUID().uuidString
    item[markerType] = Data(id.utf8)
    var options: [UIPasteboard.OptionsKey: Any] = [.localOnly: true]
    if let expires { options[.expirationDate] = expires }
    board.setItems([item], options: options)
    let snapshot = read(board)
    guard let snapshot, snapshot.version.writeID == id, before.changeCount < Int.max,
          snapshot.version.changeCount == before.changeCount + 1,
          snapshot.content?.matches(item) == true else {
      return .unconfirmed(snapshot)
    }
    return .applied(snapshot)
  }

  static func stage(_ content: Content, in engine: MobileEngine, copyID: String, maxTextBytes: Int = 4_194_304)
    throws -> String? {
    var error: NSError?
    let raw: String
    switch content {
    case .text(let text):
      guard !text.isEmpty, text.utf8.count <= maxTextBytes,
            !text.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix("unic-pair:") else { return nil }
      raw = engine.importText(text, html: "", obsKey: copyID, error: &error)
    case .png(let data):
      raw = engine.importBytes("image/png", fileName: "", data: data, error: &error)
    case .image(let image):
      guard let data = image.pngData() else { return nil }
      raw = engine.importBytes("image/png", fileName: "", data: data, error: &error)
    }
    if let error { throw error }
    let result = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]
    return result?["lease_id"] as? String
  }

  static func stageEncoded(_ encoded: EncodedImage, in engine: MobileEngine, copyID: String) throws -> String? {
    var error: NSError?
    let raw = engine.importBytes(encoded.mime, fileName: "", data: encoded.data, error: &error)
    if let error { throw error }
    let result = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]
    return result?["lease_id"] as? String
  }
}

struct IOSClipboardObservation {
  private(set) var epoch = ""
  private(set) var sequence: UInt64 = 0
  private var requestSequence: UInt64 = 0

  mutating func begin(_ engine: MobileEngine, lease: String? = nil) throws {
    guard epoch.isEmpty else { return }
    let epoch = "ios-\(UUID().uuidString)"
    var request = ["epoch": epoch, "sequence": "1", "mode": "baseline"]
    if let lease { request["lease_id"] = lease }
    _ = try send(engine, request)
    self.epoch = epoch
    sequence = 1
    requestSequence = 1
  }

  mutating func observe(_ engine: MobileEngine, leaseID: String?, version: IOSClipboard.Version, localOnly: Bool)
    throws -> String {
    try begin(engine)
    // The Engine can admit an observation before processing reports a failure.
    // The next observation must use a new sequence even if the call fails.
    requestSequence += 1
    let result = try send(engine, [
      "epoch": epoch,
      "sequence": String(requestSequence),
      "mode": "change",
      "lease_id": leaseID ?? "",
      "copy_id": version.copyID,
      "local_only": localOnly
    ])
    sequence = requestSequence
    return result
  }

  mutating func reportApplied(_ engine: MobileEngine, token: String, leaseID: String, version: IOSClipboard.Version)
    throws {
    requestSequence += 1
    let payload = [
      "token": token,
      "outcome": "applied",
      "baseline_lease_id": leaseID,
      "epoch": epoch,
      "sequence": String(requestSequence),
      "copy_id": version.copyID
    ]
    let data = try JSONSerialization.data(withJSONObject: payload)
    try engine.reportApplyResult(String(bytes: data, encoding: .utf8) ?? "")
    sequence = requestSequence
  }

  static func endApply(_ engine: MobileEngine, token: String, errorCode: String, outcome: String) {
    let payload = ["token": token, "outcome": outcome, "error_code": errorCode, "sequence": "0"]
    guard let data = try? JSONSerialization.data(withJSONObject: payload) else { return }
    try? engine.reportApplyResult(String(bytes: data, encoding: .utf8) ?? "")
  }

  private func send(_ engine: MobileEngine, _ payload: [String: Any]) throws -> String {
    let data = try JSONSerialization.data(withJSONObject: payload)
    var error: NSError?
    let result = engine.observeClipboard(String(bytes: data, encoding: .utf8) ?? "", error: &error)
    if let error { throw error }
    return result
  }
}
