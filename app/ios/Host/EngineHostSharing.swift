import Photos
import UIKit
import UnicCore

extension EngineHost {
  func presenter() -> UIViewController? {
    let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
    let window = scenes.flatMap { $0.windows }.first(where: { $0.isKeyWindow })
    var controller = window?.rootViewController
    while let presented = controller?.presentedViewController {
      controller = presented
    }
    return controller
  }

  // Called on engineQueue. Keep the originals alive until the system activity
  // finishes and, for our own extension, the inbox has taken its copy.
  func presentShare(files: [URL], text: String? = nil, completion: @escaping (Bool, Error?) -> Void) {
    guard !outgoingShareActive else {
      completion(false, CocoaError(.fileLocking))
      return
    }
    outgoingShareActive = true
    let finish: (Bool, Error?) -> Void = { completed, error in
      self.engineQueue.async {
        self.outgoingShareActive = false
        completion(completed, error)
        self.sendEvent("onIncomingShare", [:])
      }
    }
    DispatchQueue.main.async {

      self.showActivitySheet(files: files, text: text, finish: finish)
    }
  }

  @MainActor private func showActivitySheet(files: [URL], text: String?, finish: @escaping (Bool, Error?) -> Void) {
    guard let presenter = self.presenter(), let bundleID = Bundle.main.bundleIdentifier else {
      finish(false, CocoaError(.featureUnsupported))
      return
    }
    let extensionID = bundleID + ".Share"
    var providers = [NSItemProvider]()
    if let text, !text.isEmpty { providers.append(NSItemProvider(object: text as NSString)) }
    for file in files {
      guard let provider = NSItemProvider(contentsOf: file) else {
        finish(false, CocoaError(.fileReadUnknown))
        return
      }
      provider.suggestedName = file.lastPathComponent
      providers.append(provider)
    }
    guard let first = providers.first else {
      finish(false, CocoaError(.fileReadUnknown))
      return
    }
    first.registerDataRepresentation(forTypeIdentifier: ShareDraft.hostMarker(for: extensionID),
                                     visibility: .all) { reply in
      reply(Data(), nil)
      return nil
    }
    let config = UIActivityItemsConfiguration(itemProviders: providers)
    let sheet = UIActivityViewController(activityItemsConfiguration: config)
    sheet.popoverPresentationController?.sourceView = presenter.view
    sheet.popoverPresentationController?.sourceRect = CGRect(
      x: presenter.view.bounds.midX, y: presenter.view.bounds.midY, width: 1, height: 1
    )
    sheet.completionWithItemsHandler = { activity, completed, _, error in
      guard completed, error == nil, activity?.rawValue == extensionID else {
        finish(completed, error)
        return
      }
      Task {
        do {
          let draft = try ShareDraft()
          try await draft.stage(providers)
          try draft.publishToHost()
          finish(true, nil)
        } catch {
          finish(false, error)
        }
      }
    }
    presenter.present(sheet, animated: true)
  }

  func save(_ id: String, photos: Bool) async throws -> Bool {
    let (files, cleanup) = try await queued { try self.stageExport(id, save: true) }
    defer { cleanup() }
    try Task.checkCancellation()
    guard isForeground, !files.isEmpty else { throw NativeFailure.malformed }
    if photos {
      let types = files.compactMap { photoResourceType(for: $0) }
      guard types.count == files.count else { throw NativeFailure.malformed }
      let status = await PHPhotoLibrary.requestAuthorization(for: .addOnly)
      guard status == .authorized || status == .limited else { throw NativeFailure.malformed }
      try await PHPhotoLibrary.shared().performChanges {
        for (file, type) in zip(files, types) {
          PHAssetCreationRequest.forAsset().addResource(with: type, fileURL: file.url, options: nil)
        }
      }
      return true
    }
    return try await exportDocuments(files.map(\.url))
  }

  @MainActor private func exportDocuments(_ urls: [URL]) async throws -> Bool {
    guard isForeground, let presenter = presenter(), activePickerCoordinator == nil else {
      throw NativeFailure.malformed
    }
    return await withCheckedContinuation { completion in
      let picker = UIDocumentPickerViewController(forExporting: urls, asCopy: true)
      let coordinator = DocumentPickerCoordinator { [weak self] result in
        self?.activePickerCoordinator = nil
        completion.resume(returning: result != nil)
      }
      activePickerCoordinator = coordinator
      picker.delegate = coordinator
      presenter.present(picker, animated: true)
    }
  }

  private struct StagedExportFile {
    let url: URL
    let mime: String
  }

  private func stageExport(_ id: String, save: Bool = false) throws -> ([StagedExportFile], () -> Void) {
    let eng = try requireEngine()
    let json = try callGoString {
      save ? eng.prepareHistorySave(id, error: $0) : eng.stageHistoryExport(id, imagesOnly: false, error: $0)
    }
    guard let value = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any],
          let dir = value["directory"] as? String,
          let files = value["files"] as? [[String: String]] else {
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid export\"}")
    }
    let directory = URL(fileURLWithPath: dir)
    let lease = value["lease_id"] as? String
    let queue = engineQueue
    // The document picker and Photos may open URLs asynchronously. Release
    // on the originating engine only once the system has finished reading.
    let cleanup = {
      queue.async {
        if let lease { try? eng.releaseContent(lease) }
        try? FileManager.default.removeItem(at: directory)
      }
    }
    let staged = try files.map { file -> StagedExportFile in
      guard let path = file["path"], let mime = file["mime"] else {
        cleanup()
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid export file\"}")
      }
      return StagedExportFile(url: URL(fileURLWithPath: path), mime: mime)
    }
    return (staged, cleanup)
  }

  private func photoResourceType(for file: StagedExportFile) -> PHAssetResourceType? {
    if file.mime.hasPrefix("image/") { return .photo }
    if file.mime.hasPrefix("video/") { return .video }
    guard file.mime.isEmpty || file.mime == "application/octet-stream",
          let type = UTType(filenameExtension: file.url.pathExtension) else { return nil }
    if type.conforms(to: .image) {
      guard let source = CGImageSourceCreateWithURL(file.url as CFURL, nil),
            CGImageSourceGetCount(source) > 0 else { return nil }
      return .photo
    }
    if type.conforms(to: .movie) { return .video }
    return nil
  }

  func share(_ ids: [String], text: String) async throws {
    try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
      engineQueue.async {
        var cleanups: [() -> Void] = []
        do {
          var files: [URL] = []
          for id in ids {
            let (parts, release) = try self.stageExport(id)
            files.append(contentsOf: parts.map(\.url))
            cleanups.append(release)
          }
          self.presentShare(files: files, text: text) { _, error in
            cleanups.forEach { $0() }
            if let error { continuation.resume(throwing: error) } else { continuation.resume() }
          }
        } catch {
          cleanups.forEach { $0() }
          continuation.resume(throwing: error)
        }
      }
    }
  }

  func nextIncomingShare() async throws -> (id: String, clip: Clip)? {
    try await withEngine { engine in
      guard let generation = self.foregroundAdmission, !self.outgoingShareActive else { return nil }
      let inbox = IncomingShare()
      if IncomingShare.hasHandoff(consume: true) {
        self.shareSessionActive = true
        self.deferredShareIDs.removeAll()
      }
      // Retry only cleanup for items the main actor has already presented.
      self.removeOfferedShares(inbox)
      var failure: Error?
      for id in inbox.ids() where !self.offeredShareIDs.contains(id) && !self.deferredShareIDs.contains(id) {
        guard self.foregroundAdmission == generation else { throw CancellationError() }
        guard let item = inbox.item(id) else { continue }
        self.shareSessionActive = true
        do {
          let raw = try callGoString { engine.commitSharedItem(item.path, deviceIDsJSON: "", error: $0) }
          let result = try decode(Submission.self, raw)
          guard result.phase == "committed", result.requestId == "mobile-share-" + id,
                let saved = result.historyId, !saved.isEmpty else { throw NativeFailure.malformed }
          let clip = try decode(Clip.self, callGoString { engine.getHistoryItem(saved, error: $0) })
          guard clip.id == saved else { throw NativeFailure.malformed }
          return (id, clip)
        } catch {
          // Leave failed inputs in place for the next activation. A broken
          // first entry must not starve later items or hold the clipboard gate.
          self.deferredShareIDs.insert(id)
          failure = error
        }
      }
      self.endShareSessionLocked()
      if let failure { throw failure }
      return nil
    }
  }

  func acceptedShare(_ id: String) {
    engineQueue.async {
      self.offeredShareIDs.insert(id)
      self.removeOfferedShares(IncomingShare())
    }
  }

  private func removeOfferedShares(_ inbox: IncomingShare) {
    for id in offeredShareIDs {
      do {
        try inbox.remove(id)
        offeredShareIDs.remove(id)
      } catch { continue }
    }
  }
}
