import Foundation
import UniformTypeIdentifiers

struct ShareItem: Identifiable {
  let directory: URL
  var id: String { directory.lastPathComponent }
  let title: String
}

// Only a completed share back to the originating app publishes a draft to the inbox.
// Keep the lock until the last provider callback exits.
final class ShareDraft {
  // Routing hint only. The host checks the completed activity and uses its own originals.
  static func hostMarker(for extensionID: String) -> String {
    extensionID.lowercased() + ".in-app"
  }

  private static let maxTextBytes = 256 * 1024
  private let root: URL
  private let directory: URL
  private let lease: Int32
  private let fileManager = FileManager.default
  private(set) var items: [ShareItem] = []

  init() throws {
    guard let group = mobileSharedAppGroupContainerURL() else { throw CocoaError(.fileNoSuchFile) }
    root = group.appendingPathComponent("incoming-share", isDirectory: true)
    try fileManager.createDirectory(at: root, withIntermediateDirectories: true)
    let draft = root.appendingPathComponent(".draft-" + UUID().uuidString, isDirectory: true)
    directory = draft
    lease = try Self.withInboxLock(root) {
      let manager = FileManager.default
      for url in try manager.contentsOfDirectory(at: draft.deletingLastPathComponent(), includingPropertiesForKeys: nil)
      where url.lastPathComponent.hasPrefix(".draft-")
        && UUID(uuidString: String(url.lastPathComponent.dropFirst(7))) != nil {
        if let abandoned = try? Self.lock(url) {
          try? manager.removeItem(at: url)
          close(abandoned)
        }
      }
      try manager.createDirectory(at: draft, withIntermediateDirectories: false)
      return try Self.lock(draft)
    }
  }

  deinit {
    try? fileManager.removeItem(at: directory)
    close(lease)
  }

  private static func lock(_ url: URL) throws -> Int32 {
    let descriptor = open(url.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
    guard descriptor >= 0 else { throw CocoaError(.fileReadNoPermission) }
    guard flock(descriptor, LOCK_EX | LOCK_NB) == 0 else {
      close(descriptor)
      throw CocoaError(.fileLocking)
    }
    return descriptor
  }

  private static func withInboxLock<T>(_ root: URL, _ body: () throws -> T) throws -> T {
    let descriptor = try lock(root)
    defer { close(descriptor) }
    return try body()
  }

  // Reserve the size under a short lock. Never hold the inbox lock while
  // waiting for iCloud or copying a potentially large file.
  private func reserve(_ bytes: Int, at item: URL) throws {
    try Self.withInboxLock(root) {
      var entries = [URL]()
      for url in try fileManager.contentsOfDirectory(at: root, includingPropertiesForKeys: nil) {
        if UUID(uuidString: url.lastPathComponent) != nil {
          entries.append(url)
        } else if url.lastPathComponent.hasPrefix(".draft-") {
          entries += try fileManager.contentsOfDirectory(at: url, includingPropertiesForKeys: nil)
        }
      }
      guard entries.count < 64 else { throw CocoaError(.fileWriteOutOfSpace) }
      var remaining = 4 * 1024 * 1024 * 1024
      for dir in entries {
        let reserved = try? String(contentsOf: dir.appendingPathComponent("size"), encoding: .utf8)
        let size = reserved.flatMap(Int.init) ?? (try? dir.appendingPathComponent("payload")
          .resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? Self.maxTextBytes
        guard size >= 0 && size <= remaining else { throw CocoaError(.fileWriteOutOfSpace) }
        remaining -= size
      }
      guard bytes >= 0 && bytes <= remaining else { throw CocoaError(.fileWriteOutOfSpace) }
      try fileManager.createDirectory(at: item, withIntermediateDirectories: false)
      try Data(String(bytes).utf8).write(to: item.appendingPathComponent("size"))
    }
  }

  func publishToHost() throws {
    try Self.withInboxLock(root) {
      var published = [ShareItem]()
      do {
        for item in items {
          try fileManager.moveItem(at: item.directory, to: root.appendingPathComponent(item.id))
          published.append(item)
        }
      } catch {
        for item in published { try? fileManager.removeItem(at: root.appendingPathComponent(item.id)) }
        throw error
      }
    }
  }

  func stage(_ providers: [NSItemProvider]) async throws {
    guard !providers.isEmpty else { throw CocoaError(.fileReadUnsupportedScheme) }
    guard providers.count <= 20 else { throw CocoaError(.fileWriteOutOfSpace) }
    for provider in providers {
      try Task.checkCancellation()
      let dir = directory.appendingPathComponent(UUID().uuidString.lowercased(), isDirectory: true)
      let types = provider.registeredTypeIdentifiers.compactMap { UTType($0) }
      let isURL = provider.hasItemConformingToTypeIdentifier(UTType.url.identifier)
      // A generic data offer can accompany a more specific encoded image.
      let image = types.first { $0.preferredMIMEType.map(IOSClipboardFormats.images.contains) == true }
      let html = isURL ? nil : types.first { $0.conforms(to: .html) }
      let file = types.first { $0.conforms(to: .data) && !$0.conforms(to: .text) && !$0.conforms(to: .url) }
      let fileURL = provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier)
      if let type = image ?? html ?? (fileURL ? .fileURL : file) {
        items.append(try await copy(provider, type: type, to: dir))
      } else {
        let type: UTType = isURL ? .url : .plainText
        let item = try await provider.loadItem(forTypeIdentifier: type.identifier)
        guard let text = try Self.text(item, isURL: isURL), !text.isEmpty else {
          throw CocoaError(.fileReadUnsupportedScheme)
        }
        let bytes = text.utf8.count
        guard bytes <= Self.maxTextBytes else { throw CocoaError(.fileWriteOutOfSpace) }
        try reserve(bytes, at: dir)
        try write(["kind": "text", "text": text], to: dir)
        items.append(ShareItem(directory: dir, title: String(text.prefix(200))))
      }
    }
  }

  // A provider can return an archived NSURL. Let Foundation decode its wire format.
  private static func text(_ item: NSSecureCoding, isURL: Bool) throws -> String? {
    if let data = item as? Data {
      guard data.count <= maxTextBytes else { throw CocoaError(.fileWriteOutOfSpace) }
      if isURL {
        return try NSURL.object(withItemProviderData: data, typeIdentifier: UTType.url.identifier).absoluteString
      }
      return String(data: data, encoding: .utf8)
    }
    return (item as? URL)?.absoluteString ?? (item as? String)
  }

  private func write(_ entry: [String: String], to dir: URL) throws {
    try JSONSerialization.data(withJSONObject: entry).write(
      to: dir.appendingPathComponent("entry.json"), options: .atomic)
  }

  private func copy(_ provider: NSItemProvider, type: UTType, to dir: URL) async throws -> ShareItem {
    let suggestedName = provider.suggestedName
    return try await withCheckedThrowingContinuation { continuation in
      // Provider URLs can expire when this callback returns.
      let copyFile: @Sendable (URL?, Error?) -> Void = { [self] url, error in
        do {
          guard let url, url.isFileURL else { throw error ?? CocoaError(.fileReadNoSuchFile) }
          let scoped = url.startAccessingSecurityScopedResource()
          defer { if scoped { url.stopAccessingSecurityScopedResource() } }
          let values = try url.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey, .isSymbolicLinkKey])
          guard values.isRegularFile == true, values.isSymbolicLink != true, let size = values.fileSize else {
            throw CocoaError(.fileReadUnsupportedScheme)
          }
          if type.conforms(to: .html), size > Self.maxTextBytes { throw CocoaError(.fileWriteOutOfSpace) }
          try reserve(size, at: dir)
          let payload = dir.appendingPathComponent("payload")
          try fileManager.copyItem(at: url, to: payload)
          guard try payload.resourceValues(forKeys: [.fileSizeKey]).fileSize == size else {
            throw CocoaError(.fileReadCorruptFile)
          }
          let content = type == .fileURL ? UTType(filenameExtension: url.pathExtension) : type
          let original = suggestedName.flatMap { $0.isEmpty ? nil : $0 } ?? url.lastPathComponent
          var name = URL(fileURLWithPath: original).lastPathComponent
          if URL(fileURLWithPath: name).pathExtension.isEmpty, let ext = content?.preferredFilenameExtension {
            name += "." + ext
          }
          // A file URL can point to different bytes than a parallel typed offer.
          let offeredMIME = type == .fileURL ? nil : type.preferredMIMEType
          let mime = offeredMIME ?? "application/octet-stream"
          let representation = IOSClipboardFormats.read.contains(mime)
          try write(["kind": representation ? "representation" : "file", "name": name, "mime": mime], to: dir)
          continuation.resume(returning: ShareItem(directory: dir, title: name))
        } catch {
          continuation.resume(throwing: error)
        }
      }
      if type == .fileURL {
        // The temporary file from loadFileRepresentation can have a generated name.
        provider.loadItem(forTypeIdentifier: type.identifier) { item, error in
          // An in-process provider can return the encoded file URL instead of NSURL.
          guard let data = item as? Data else { return copyFile(item as? URL, error) }
          do {
            let url = try NSURL.object(withItemProviderData: data, typeIdentifier: type.identifier)
            copyFile(url as URL, nil)
          } catch {
            copyFile(nil, error)
          }
        }
      } else {
        provider.loadFileRepresentation(forTypeIdentifier: type.identifier, completionHandler: copyFile)
      }
    }
  }
}
