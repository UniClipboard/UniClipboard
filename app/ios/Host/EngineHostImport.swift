import AVFoundation
import PhotosUI
import UIKit
import UnicCore
import UniformTypeIdentifiers

extension EngineHost {
  private func commitPickedContent(
    _ eng: MobileEngine, handleJSON: String, requestID: String
  ) throws -> String {
    guard let value = try JSONSerialization.jsonObject(with: Data(handleJSON.utf8)) as? [String: Any],
          let lease = value["lease_id"] as? String else {
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid content handle\"}")
    }
    defer { try? eng.releaseContent(lease) }
    let request = ["request_id": requestID, "lease_id": lease]
    let requestJSON = String(bytes: try JSONSerialization.data(withJSONObject: request), encoding: .utf8) ?? ""
    let submission = try callGoString { eng.commitContent(nil, reqJSON: requestJSON, error: $0) }
    return "{\"cancelled\":false,\"submission\":\(trackSendSubmission(submission))}"
  }

  private func commitPickedFile(
    _ url: URL, staged: PickedImageFile? = nil, promise: HostReply
  ) {
    engineQueue.async {
      defer { staged?.remove() }
      do {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let eng = try self.requireEngine()
        let values = try url.resourceValues(forKeys: [
          .fileSizeKey, .contentModificationDateKey, .contentTypeKey, .nameKey
        ])
        guard let size = values.fileSize else {
          throw UnicModuleException(
            "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"selected file size unavailable\"}")
        }
        let fileSize = Int64(size)
        let mtime = values.contentModificationDate?.timeIntervalSince1970 ?? 0
        let version = "mtime:\(Int64(mtime * 1000));size:\(fileSize)"
        let mime = (staged?.type ?? values.contentType)?.preferredMIMEType ?? "application/octet-stream"
        let name = staged?.name ?? values.name ?? url.lastPathComponent
        let opener = SecurityScopedFileOpener(url: url, fileSize: fileSize, version: version)
        let handle = try callGoString {
          eng.importFileSource(name, mime: mime, copyIntoEngine: true, opener: opener, error: $0)
        }
        promise.resolve(try self.commitPickedContent(
          eng, handleJSON: handle, requestID: "mobile-file-\(UUID().uuidString)"
        ))
      } catch let err as UnicModuleException {
        promise.reject(err)
      } catch {
        promise.reject(UnicModuleException(formatGoError(error)))
      }
    }
  }

  private func commitCameraPixels(_ image: UIImage, promise: HostReply) {
    engineQueue.async {
      do {
        let eng = try self.requireEngine()
        let pixelWidth = image.size.width * image.scale
        let pixelHeight = image.size.height * image.scale
        let scale = min(1, 4096 / max(pixelWidth, pixelHeight))
        let size = CGSize(width: max(1, pixelWidth * scale), height: max(1, pixelHeight * scale))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let data = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in
          image.draw(in: CGRect(origin: .zero, size: size))
        }
        guard !data.isEmpty else {
          throw UnicModuleException(
            "[unic:invalid_argument] {\"code\":\"invalid_argument\",\"message\":\"invalid image\"}")
        }
        let handle = try callGoString { eng.importBytes("image/png", fileName: "", data: data, error: $0) }
        promise.resolve(try self.commitPickedContent(eng, handleJSON: handle, requestID: "mobile-image-\(UUID())"))
      } catch let err as UnicModuleException {
        promise.reject(err)
      } catch {
        promise.reject(UnicModuleException(formatGoError(error)))
      }
    }
  }

  @MainActor
  private func presentImagePicker(camera: Bool, photoSelected: @escaping @MainActor () -> Void, promise: HostReply) {
    guard let presenter = presenter(), activeMediaPicker == nil else {
      promise.reject(
        UnicModuleException(
          "[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"no available presenter\"}"))
      return
    }
    if camera && !UIImagePickerController.isSourceTypeAvailable(.camera) {
      promise.reject(
        UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"camera unavailable\"}"))
      return
    }
    let coordinator = MediaPickerCoordinator(photoSelected: photoSelected) { [weak self] image in
      guard let self else {
        if case .file(let file) = image { file.remove() }
        promise.resolve("{\"cancelled\":true}")
        return
      }
      self.activeMediaPicker = nil
      switch image {
      case .file(let file):
        self.commitPickedFile(file.url, staged: file, promise: promise)
      case .cameraPixels(let pixels):
        self.commitCameraPixels(pixels, promise: promise)
      case .cancelled:
        promise.resolve("{\"cancelled\":true}")
      case .unavailable:
        promise.reject(
          UnicModuleException(
            "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"selected image file unavailable\"}"))
      case .limitExceeded:
        promise.reject(
          UnicModuleException(
            "[unic:limit_exceeded] {\"code\":\"limit_exceeded\",\"message\":\"a file is over the size limit\"}"))
      }
    }
    activeMediaPicker = coordinator
    if camera {
      let picker = UIImagePickerController()
      picker.sourceType = .camera
      picker.delegate = coordinator
      presenter.present(picker, animated: true)
    } else {
      var config = PHPickerConfiguration(photoLibrary: .shared())
      config.filter = .images
      config.selectionLimit = 1
      config.preferredAssetRepresentationMode = .current
      let picker = PHPickerViewController(configuration: config)
      picker.delegate = coordinator
      presenter.present(picker, animated: true)
    }
  }

  func importFile(_ url: URL) async throws {
    let _: String = try await withCheckedThrowingContinuation {
      commitPickedFile(url, promise: HostReply($0))
    }
  }

  @MainActor func pickImage(
    camera: Bool, photoSelected: @escaping @MainActor () -> Void, isCurrent: @MainActor () -> Bool
  ) async throws -> String? {
    guard isCurrent() else { throw CancellationError() }
    if camera {
      let authorized = await AVCaptureDevice.requestAccess(for: .video)
      guard isCurrent() else { throw CancellationError() }
      guard authorized, isForeground else { throw NativeFailure.camera }
    }
    let result: String = try await withCheckedThrowingContinuation {
      presentImagePicker(camera: camera, photoSelected: photoSelected, promise: HostReply($0))
    }
    let submission = try? object(result)["submission"] as? Fields
    return submission?["history_id"] as? String
  }

  func imagePreview(_ id: String) async throws -> String {
    try await withEngine { engine in
      try callGoString { engine.exportHistoryImagePreview(withEncoder: id, encoder: HEIFPreviewEncoder(), error: $0) }
    }
  }
}
