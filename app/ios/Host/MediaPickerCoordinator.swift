import PhotosUI
import UIKit
import UniformTypeIdentifiers
import UnicCore

final class DocumentPickerCoordinator: NSObject, UIDocumentPickerDelegate, @unchecked Sendable {
  let completion: ([URL]?) -> Void

  init(completion: @escaping ([URL]?) -> Void) {
    self.completion = completion
  }

  func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
    completion(urls)
  }

  func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
    completion(nil)
  }
}

struct PickedImageFile: Sendable {
  enum StagingError: Error { case limitExceeded }

  let directory: URL
  let url: URL
  let name: String
  let type: UTType?

  init(copying source: URL, suggestedName: String? = nil, advertisedType: UTType? = nil) throws {
    let scoped = source.startAccessingSecurityScopedResource()
    defer { if scoped { source.stopAccessingSecurityScopedResource() } }

    let values = try source.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey, .contentTypeKey])
    guard values.isRegularFile == true, let size = values.fileSize, size > 0 else {
      throw CocoaError(.fileReadCorruptFile)
    }
    guard Int64(size) <= MobileFileImportMaxBytes() else { throw StagingError.limitExceeded }
    let sourceExtension = source.pathExtension
    let sourceExtensionType = UTType(filenameExtension: sourceExtension)
    let type = [values.contentType, sourceExtensionType, advertisedType].compactMap { $0 }.first {
      $0 != .image && $0.conforms(to: .image)
    }
    let fileExtension =
      sourceExtensionType == type && type != nil ? sourceExtension : type?.preferredFilenameExtension ?? ""
    var name = suggestedName.flatMap { $0.isEmpty ? nil : $0 } ?? source.lastPathComponent
    let nameType = UTType(filenameExtension: (name as NSString).pathExtension)
    if !fileExtension.isEmpty && nameType != type {
      if nameType?.conforms(to: .image) == true {
        name = (name as NSString).deletingPathExtension
      }
      name += "." + fileExtension
    }

    let manager = FileManager.default
    let directory = manager.temporaryDirectory.appendingPathComponent(
      "unic-picked-\(UUID().uuidString)", isDirectory: true)
    let url = directory.appendingPathComponent(source.lastPathComponent)
    try manager.createDirectory(at: directory, withIntermediateDirectories: false)
    do {
      try manager.copyItem(at: source, to: url)
      guard try url.resourceValues(forKeys: [.fileSizeKey]).fileSize == size else {
        throw CocoaError(.fileReadCorruptFile)
      }
    } catch {
      try? manager.removeItem(at: directory)
      throw error
    }
    self.directory = directory
    self.url = url
    self.name = name
    self.type = type
  }

  func remove() {
    try? FileManager.default.removeItem(at: directory)
  }
}

enum PickedImage: Sendable {
  case file(PickedImageFile)
  case cameraPixels(UIImage)
  case cancelled
  case unavailable
  case limitExceeded

  static func staging(_ source: URL, suggestedName: String? = nil, advertisedType: UTType? = nil) -> Self {
    do {
      return .file(try PickedImageFile(copying: source, suggestedName: suggestedName, advertisedType: advertisedType))
    } catch PickedImageFile.StagingError.limitExceeded {
      return .limitExceeded
    } catch {
      return .unavailable
    }
  }
}

final class MediaPickerCoordinator: NSObject, UIImagePickerControllerDelegate,
  UINavigationControllerDelegate, PHPickerViewControllerDelegate {
  let photoSelected: @MainActor () -> Void
  let completion: @MainActor (PickedImage) -> Void

  init(photoSelected: @escaping @MainActor () -> Void, completion: @escaping @MainActor (PickedImage) -> Void) {
    self.photoSelected = photoSelected
    self.completion = completion
  }

  func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
    picker.dismiss(animated: true) { self.completion(.cancelled) }
  }

  func imagePickerController(
    _ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]
  ) {
    let image: PickedImage
    if let url = info[.imageURL] as? URL {
      image = .staging(url)
    } else if let pixels = info[.originalImage] as? UIImage {
      image = .cameraPixels(pixels)
    } else {
      image = .unavailable
    }
    picker.dismiss(animated: true) { self.completion(image) }
  }

  func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
    if !results.isEmpty { photoSelected() }
    picker.dismiss(animated: true) {
      guard let provider = results.first?.itemProvider else {
        self.completion(.cancelled)
        return
      }
      let imageTypes = provider.registeredTypeIdentifiers.compactMap { UTType($0) }.filter { $0.conforms(to: .image) }
      guard let type = imageTypes.first(where: { $0.preferredFilenameExtension != nil }) ?? imageTypes.first else {
        self.completion(.unavailable)
        return
      }
      let name = provider.suggestedName
      provider.loadFileRepresentation(forTypeIdentifier: type.identifier) { url, error in
        // The provider removes its temporary file when this callback returns.
        let image: PickedImage
        if let url, error == nil {
          image = .staging(url, suggestedName: name, advertisedType: type)
        } else {
          image = .unavailable
        }
        DispatchQueue.main.async {
          self.completion(image)
        }
      }
    }
  }
}

final class HEIFPreviewEncoder: NSObject, MobileImagePreviewEncoderProtocol, @unchecked Sendable {
  private enum PreviewError: Error { case unavailable }

  func encodeImagePreview(_ sourcePath: String?, destinationPath: String?, maxEdge: Int) throws {
    guard let sourcePath, let destinationPath, maxEdge > 0,
          let source = CGImageSourceCreateWithURL(
            URL(fileURLWithPath: sourcePath) as CFURL,
            [kCGImageSourceShouldCache: false] as CFDictionary
          ),
          let identifier = CGImageSourceGetType(source) as String?,
          let type = UTType(identifier),
          type.conforms(to: .heic) || type.conforms(to: .heif) || identifier == "public.heics",
          CGImageSourceGetStatus(source) == .statusComplete else {
      throw PreviewError.unavailable
    }
    let primary = CGImageSourceGetPrimaryImageIndex(source)
    let options = [
      kCGImageSourceCreateThumbnailFromImageAlways: true,
      kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceThumbnailMaxPixelSize: maxEdge,
      kCGImageSourceShouldCacheImmediately: true
    ] as CFDictionary
    guard let preview = CGImageSourceCreateThumbnailAtIndex(source, primary, options),
          preview.width <= maxEdge, preview.height <= maxEdge,
          let destination = CGImageDestinationCreateWithURL(
            URL(fileURLWithPath: destinationPath) as CFURL,
            UTType.png.identifier as CFString, 1, nil
          ) else {
      throw PreviewError.unavailable
    }
    CGImageDestinationAddImage(destination, preview, nil)
    guard CGImageDestinationFinalize(destination) else { throw PreviewError.unavailable }
  }
}
