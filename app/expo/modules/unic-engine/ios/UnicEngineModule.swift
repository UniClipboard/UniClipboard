import AVFoundation
import Foundation
import ImageIO
import NaturalLanguage
import Photos
import PhotosUI
@preconcurrency import ExpoModulesCore
import Network
import Security
import UIKit
import UnicCore
import UniformTypeIdentifiers
import os

private enum ForegroundEngineOpen: Error {
  case deferred
}

// UIKit may expire the assertion while the Engine queue is busy closing.
final class UnicBackgroundTask: @unchecked Sendable {
  private let lock = NSLock()
  private var identifier: UIBackgroundTaskIdentifier = .invalid
  private var ended = false

  var isAvailable: Bool {
    lock.withLock { !ended && identifier != .invalid }
  }

  @MainActor
  func begin(name: String, onExpiration: @escaping () -> Void = {}) {
    let taskID = UIApplication.shared.beginBackgroundTask(withName: name) { [weak self] in
      self?.end()
      onExpiration()
    }
    let endImmediately = lock.withLock {
      guard !ended else { return true }
      identifier = taskID
      return false
    }
    if endImmediately && taskID != .invalid {
      UIApplication.shared.endBackgroundTask(taskID)
    }
  }

  func end() {
    let taskID = lock.withLock {
      ended = true
      let taskID = identifier
      identifier = .invalid
      return taskID
    }
    guard taskID != .invalid else { return }
    if Thread.isMainThread {
      MainActor.assumeIsolated { UIApplication.shared.endBackgroundTask(taskID) }
    } else {
      DispatchQueue.main.async {
        UIApplication.shared.endBackgroundTask(taskID)
      }
    }
  }
}

private final class UnicModuleException: GenericException<String> {
  override var reason: String { param }
}

private func formatGoError(_ error: Error) -> String {
  let raw = error.localizedDescription
  if let data = raw.data(using: .utf8),
     let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
     let code = obj["code"] as? String {
    return "[unic:\(code)] \(raw)"
  }
  let fallback = ["code": "internal", "message": "operation failed"]
  let fallbackData = (try? JSONSerialization.data(withJSONObject: fallback)) ?? Data()
  let fallbackJSON = String(data: fallbackData, encoding: .utf8) ?? "{\"code\":\"internal\",\"message\":\"operation failed\"}"
  return "[unic:internal] \(fallbackJSON)"
}

private func callGoString(_ body: (NSErrorPointer) -> String) throws -> String {
  var err: NSError?
  let result = body(&err)
  if let err = err {
    throw UnicModuleException(formatGoError(err))
  }
  return result
}

private final class MigrationProgressBridge: NSObject, MobileMigrationProgressSinkProtocol, @unchecked Sendable {
  private let callback: (String, Int, Int) -> Void

  init(_ callback: @escaping (String, Int, Int) -> Void) {
    self.callback = callback
  }

  func onProgress(_ stage: String?, processed: Int, total: Int) {
    callback(stage ?? "import", processed, total)
  }
}

private final class KeychainSecretBridge: NSObject, MobileSecretProviderProtocol, @unchecked Sendable {
  func readSecret(_ service: String?, account: String?) throws -> Data {
    guard let service = service, let account = account else {
      throw NSError(domain: "app.uniclipboard.engine", code: -1, userInfo: [NSLocalizedDescriptionKey: "missing credential identifier"])
    }
    let query: [CFString: Any] = [
      kSecClass: kSecClassGenericPassword,
      kSecAttrService: service,
      kSecAttrAccount: account,
      kSecReturnData: true,
      kSecMatchLimit: kSecMatchLimitOne,
    ]
    var result: AnyObject?
    let status = SecItemCopyMatching(query as CFDictionary, &result)
    if status == errSecSuccess, let data = result as? Data, !data.isEmpty {
      return data
    }
    throw NSError(domain: "app.uniclipboard.engine", code: Int(status), userInfo: [NSLocalizedDescriptionKey: "keychain credential unavailable"])
  }
}

private final class SecurityScopedFileStream: NSObject, MobileFileStreamProtocol, @unchecked Sendable {
  private let url: URL
  private let handle: FileHandle
  private let hasSecurityScope: Bool
  private var closed = false
  private let lock = NSLock()

  init(url: URL) throws {
    self.url = url
    self.hasSecurityScope = url.startAccessingSecurityScopedResource()
    do {
      self.handle = try FileHandle(forReadingFrom: url)
    } catch {
      if self.hasSecurityScope {
        url.stopAccessingSecurityScopedResource()
      }
      throw error
    }
  }

  func readChunk(_ maxBytes: Int) throws -> Data {
    lock.lock()
    defer { lock.unlock() }
    if closed || maxBytes <= 0 {
      return Data()
    }
    return try handle.read(upToCount: maxBytes) ?? Data()
  }

  func close() throws {
    lock.lock()
    defer { lock.unlock() }
    if closed {
      return
    }
    closed = true
    try? handle.close()
    if hasSecurityScope {
      url.stopAccessingSecurityScopedResource()
    }
  }
}

private final class SecurityScopedFileOpener: NSObject, MobileFileOpenerProtocol, @unchecked Sendable {
  private let url: URL
  private let fileSize: Int64
  private let fileVersion: String

  init(url: URL, fileSize: Int64, version: String) {
    self.url = url
    self.fileSize = fileSize
    self.fileVersion = version
  }

  func open() throws -> MobileFileStreamProtocol {
    return try SecurityScopedFileStream(url: url)
  }

  func size() -> Int64 {
    return fileSize
  }

  func version() -> String {
    return fileVersion
  }
}

private final class DocumentPickerCoordinator: NSObject, UIDocumentPickerDelegate, @unchecked Sendable {
  private let completion: ([URL]?) -> Void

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

private struct PickedImageFile: Sendable {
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
    let fileExtension = sourceExtensionType == type && type != nil ? sourceExtension : type?.preferredFilenameExtension ?? ""
    var name = suggestedName.flatMap { $0.isEmpty ? nil : $0 } ?? source.lastPathComponent
    let nameType = UTType(filenameExtension: (name as NSString).pathExtension)
    if !fileExtension.isEmpty && nameType != type {
      if nameType?.conforms(to: .image) == true {
        name = (name as NSString).deletingPathExtension
      }
      name += "." + fileExtension
    }

    let manager = FileManager.default
    let directory = manager.temporaryDirectory.appendingPathComponent("unic-picked-\(UUID().uuidString)", isDirectory: true)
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

private enum PickedImage: Sendable {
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

private final class MediaPickerCoordinator: NSObject, UIImagePickerControllerDelegate,
  UINavigationControllerDelegate, PHPickerViewControllerDelegate {
  private let completion: @MainActor (PickedImage) -> Void

  init(completion: @escaping @MainActor (PickedImage) -> Void) {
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

private final class HEIFPreviewEncoder: NSObject, MobileImagePreviewEncoderProtocol, @unchecked Sendable {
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
      kCGImageSourceShouldCacheImmediately: true,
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

public final class UnicEngineModule: Module {
  private let engineQueue = DispatchQueue(label: "app.uniclipboard.engine", qos: .userInitiated)
  private let sendSessionLock = NSLock()
  private var sendSessions: [String: MobileCancelToken]? = [:]
  private let keyboardBridge = KeyboardBridge()
  private let resourceCollector = ResourcePowerCollector()
  private let metricKitSubscriber = MetricKitSubscriber()
  private let smoothnessMonitor = SmoothnessMonitor()
  private var keyboardSyncWorkItem: DispatchWorkItem?
  private var engine: MobileEngine?
  private var closingEngine: MobileEngine?
  private var pendingEngineInitializations: [(deviceName: String?, promise: Promise)] = []
  private var setupSession: MobileMigrationSession?
  private var migrationToken: MobileCancelToken?
  private var pathMonitor: NWPathMonitor?
  private var lastNetworkPathSignature: String?
  // Touched only on engineQueue.
  private var networkChangeWorkItem: DispatchWorkItem?
  private var lastNetworkChangeNotifyUptime: TimeInterval?
  // A burst of path updates collapses into one trailing notification, and
  // notifications are spaced out so each full probe/redial can settle.
  private static let networkChangeDebounce: TimeInterval = 1.5
  private static let networkChangeMinInterval: TimeInterval = 8
  private var activeMediaPicker: MediaPickerCoordinator?
  private var activeQRScanner: PairingQRScanner?
  private var automaticCapture = true
  private var activePickerCoordinator: DocumentPickerCoordinator?
  private var securityScopedSetupURL: URL?

  private var clipboardObservation = IOSClipboardObservation()
  private var clipboardReadAvailable = false
  private var unconfirmedClipboardWrite: IOSClipboard.UnconfirmedWrite?
  private var lastProbedPasteboardMetadata: IOSClipboard.Metadata?
  private var lastObservedPasteboardVersion: IOSClipboard.Version?
  private var localClipboardChanged = false
  private var shareSessionActive = false
  private var offeredShareIDs = Set<String>()
  private var shareReceipts = Set<String>()
  private var manualClipboardChangeCount: Int?
  private var shareExitProbePending = false
  private var initialClipboardProbeReady: Bool = false
  private let foregroundLock = NSLock()
  private var foregroundGeneration: UInt64 = 0
  private var foregroundActive = false
  private var destroyed = false
  private var startupToken: MobileCancelToken?
  private var foregroundAdmission: UInt64? {
    foregroundLock.withLock { foregroundActive && !destroyed ? foregroundGeneration : nil }
  }
  private var isForeground: Bool { foregroundAdmission != nil }
  private var outgoingShareActive = false
  private var pasteboardObserver: NSObjectProtocol?
  private var engineShouldResumeOnForeground: Bool = false
  private var lastInitDeviceName: String?
  private var legacyDataMigrated: Bool = false
  private var backgroundTask: UnicBackgroundTask?
  private var bgDrainWorkItem: DispatchWorkItem?
  private struct SendSubmission: Decodable {
    let operationId: String?
  }
  private let sendDecoder: JSONDecoder = {
    let decoder = JSONDecoder()
    decoder.keyDecodingStrategy = .convertFromSnakeCase
    return decoder
  }()
  private var trackedSends: [(id: String, result: String?)] = []
  private static let retainedSendLimit = 64
  private static let bgDrainMaxSeconds: TimeInterval = 25
  private static let bgDrainPollSeconds: TimeInterval = 0.35
  private static let bgCloseReserveSeconds: TimeInterval = 5
  private static let bgSnapshotBudgetSeconds: TimeInterval = 0.25
  private static let lifecycleLog = Logger(subsystem: "app.uniclipboard", category: "EngineLifecycle")

  private struct PendingCloudLogin {
    let request: String
    let promise: Promise
    let deadline: DispatchTime
    let timeout: DispatchWorkItem
  }

  private var pendingCloudLogin: PendingCloudLogin?
  private static let cloudLoginForegroundWaitSeconds: TimeInterval = 10
  private static let cloudLoginForegroundTimeoutError =
    "[unic:timeout] {\"code\":\"timeout\",\"message\":\"timed out waiting for the app to return to the foreground\"}"
  private static let sendSessionClosed =
    #"[unic:cancelled] {"code":"cancelled","message":"send session is closed"}"#

  private func beginSendSession() throws -> String {
    guard let token = MobileNewCancelToken() else {
      throw UnicModuleException(#"[unic:internal] {"code":"internal","message":"could not start send session"}"#)
    }
    let id = UUID().uuidString
    sendSessionLock.lock()
    defer { sendSessionLock.unlock() }
    guard sendSessions != nil else { throw UnicModuleException(Self.sendSessionClosed) }
    sendSessions?[id] = token
    return id
  }

  private func sendSessionToken(_ id: String?) throws -> MobileCancelToken? {
    guard let id else { return nil }
    sendSessionLock.lock()
    defer { sendSessionLock.unlock() }
    guard let token = sendSessions?[id] else { throw UnicModuleException(Self.sendSessionClosed) }
    return token
  }

  private func cancelSendSession(_ id: String) {
    sendSessionLock.lock()
    let token = sendSessions?.removeValue(forKey: id)
    sendSessionLock.unlock()
    token?.cancel()
  }

  private func destroySendSessions() {
    sendSessionLock.lock()
    let tokens = sendSessions?.values
    sendSessions = nil
    sendSessionLock.unlock()
    tokens?.forEach { $0.cancel() }
  }

  private func setForegroundAdmission(_ active: Bool) -> UInt64? {
    let transition: (UInt64, MobileCancelToken?)? = foregroundLock.withLock {
      guard !destroyed, foregroundActive != active else { return nil }
      foregroundGeneration &+= 1
      foregroundActive = active
      return (foregroundGeneration, active ? nil : startupToken)
    }
    transition?.1?.cancel()
    return transition?.0
  }

  private func checkForegroundAdmission(_ generation: UInt64) throws {
    guard foregroundAdmission == generation else { throw ForegroundEngineOpen.deferred }
  }

  private func endBackgroundTaskLocked() {
    self.bgDrainWorkItem?.cancel()
    self.bgDrainWorkItem = nil
    self.backgroundTask?.end()
    self.backgroundTask = nil
  }

  private func trackSendSubmission(_ result: String) -> String {
    if let id = try? sendDecoder.decode(SendSubmission.self, from: Data(result.utf8)).operationId,
       !id.isEmpty, !trackedSends.contains(where: { $0.id == id }) {
      if trackedSends.count == Self.retainedSendLimit {
        trackedSends.remove(at: trackedSends.firstIndex { $0.result != nil } ?? 0)
      }
      trackedSends.append((id, nil))
    }
    return result
  }

  private func refreshBackgroundSendsLocked(_ eng: MobileEngine) {
    var active: [BackgroundSend] = []
    for index in trackedSends.indices where trackedSends[index].result == nil {
      let id = trackedSends[index].id
      guard let json = try? callGoString({ eng.getOperation(id, error: $0) }),
            let send = try? sendDecoder.decode(BackgroundSend.self, from: Data(json.utf8)),
            send.id == id, send.kind == "send" else { continue }
      if send.finished {
        trackedSends[index].result = json
      } else {
        active.append(send)
      }
    }
    SendLiveActivityBridge.updateBackground(active)
  }

  private func finishBackgroundReleaseLocked() {
    self.stopPasteboardObserver()
    self.stopNetworkMonitor()
    if let eng = engine { refreshBackgroundSendsLocked(eng) }
    trackedSends.removeAll { $0.result == nil }
    let task = backgroundTask
    backgroundTask = nil
    bgDrainWorkItem?.cancel()
    bgDrainWorkItem = nil
    SendLiveActivityBridge.end { [engineQueue] in
      engineQueue.async { task?.end() }
    }
    self.shutdownEngineInternal(keepResumeIntent: true)
  }

  private func scheduleBackgroundDrainPollLocked(eng: MobileEngine, deadline: DispatchTime) {
    let item = DispatchWorkItem { [weak self] in
      guard let self = self else { return }
      guard !self.isForeground else {
        self.endBackgroundTaskLocked()
        return
      }
      if self.backgroundTask?.isAvailable != true || self.engine !== eng ||
        .now() >= deadline || !eng.hasActiveSends() {
        self.finishBackgroundReleaseLocked()
        return
      }
      self.refreshBackgroundSendsLocked(eng)
      self.scheduleBackgroundDrainPollLocked(eng: eng, deadline: deadline)
    }
    self.bgDrainWorkItem = item
    self.engineQueue.asyncAfter(deadline: min(deadline, .now() + Self.bgDrainPollSeconds), execute: item)
  }

  private func hostCapabilities(foreground: Bool) -> [String: Any] {
    let observe = clipboardReadAvailable ? "available" : "permission_required"
    return [
      "foreground": foreground,
      "auto_lan_review_v1": foreground,
      "read_formats": IOSClipboardFormats.read,
      "write_formats": IOSClipboardFormats.write,
      "read_files": true,
      "write_files": true,
      "observe": foreground ? observe : "unavailable",
      "apply": foreground ? "available" : "unavailable",
    ]
  }

  private func updateHostCapabilities(_ eng: MobileEngine, foreground: Bool) {
    if let data = try? JSONSerialization.data(withJSONObject: hostCapabilities(foreground: foreground)),
       let json = String(data: data, encoding: .utf8) {
      try? eng.updateHostCapabilities(json)
    }
  }

  private func updateClipboardReadAvailability(_ available: Bool, in eng: MobileEngine) {
    guard clipboardReadAvailable != available else { return }
    clipboardReadAvailable = available
    updateHostCapabilities(eng, foreground: isForeground)
  }

  private func observeCurrentPasteboardChange(
    _ eng: MobileEngine,
    explicit: Bool,
    expectedChangeCount: Int?,
    sendSessionID: String?,
  ) throws -> String {
    _ = try sendSessionToken(sendSessionID)
    if !explicit && self.isShareSessionActiveLocked() {
      return #"{"skipped":true,"reason":"share_session"}"#
    }
    let stale = #"{"skipped":true,"reason":"stale"}"#
    let boardVersion = DispatchQueue.main.sync { () -> IOSClipboard.Version? in
      let board = UIPasteboard.general
      let count = board.changeCount
      if let expectedChangeCount, expectedChangeCount != count { return nil }
      if !explicit && count == self.manualClipboardChangeCount { return nil }
      return IOSClipboard.version(of: board)
    }
    guard let version = boardVersion else { return stale }
    if let expectedChangeCount, expectedChangeCount != version.changeCount { return stale }
    if !explicit && version.changeCount == self.manualClipboardChangeCount { return stale }
    let handling = self.keyboardBridge.pasteboardHandling(for: version)
    if !explicit && (handling == .applied || handling == .captured) {
      return #"{"skipped":true,"reason":"self_applied"}"#
    }
    let capture = DispatchQueue.main.sync { () -> (snapshot: IOSClipboard.Snapshot, encodedImage: IOSClipboard.EncodedImage?)? in
      let board = UIPasteboard.general
      return IOSClipboard.readForUpload(board, expected: version)
    }
    guard let capture else {
      return stale
    }
    let snapshot = capture.snapshot
    self.lastProbedPasteboardMetadata = snapshot.metadata
    if version.writeID == nil {
      if snapshot.content != nil || capture.encodedImage != nil {
        updateClipboardReadAvailability(true, in: eng)
      } else if snapshot.hasSupportedType &&
                  (snapshot.captureFailure == nil || snapshot.captureFailure == "unavailable") {
        updateClipboardReadAvailability(false, in: eng)
      }
    }
    let localOnly = !explicit && (handling == .unconfirmed || self.unconfirmedClipboardWrite?.includes(version) == true)
    return try self.observePasteboardSnapshot(
      eng, snapshot: snapshot, explicit: explicit, localOnly: localOnly,
      encodedImage: capture.encodedImage, sendSessionID: sendSessionID
    )
  }

  private func stageEncodedClipboardImage(_ encoded: IOSClipboard.EncodedImage, in eng: MobileEngine, copyID: String) throws -> String? {
    let size = Int64(encoded.data.count)
    let files = FileManager.default
    let directory = files.temporaryDirectory.appendingPathComponent("unic-clipboard-\(UUID().uuidString)", isDirectory: true)
    let unavailable = "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"clipboard image file could not be staged\"}"
    do {
      try files.createDirectory(at: directory, withIntermediateDirectories: false)
    } catch {
      throw UnicModuleException(unavailable)
    }
    defer { try? files.removeItem(at: directory) }
    let url = directory.appendingPathComponent("original")
    do {
      try encoded.data.write(to: url, options: [.withoutOverwriting, .completeFileProtection])
    } catch {
      throw UnicModuleException(unavailable)
    }
    let opener = SecurityScopedFileOpener(url: url, fileSize: size, version: copyID)
    let handle = try callGoString {
      eng.importRepresentationSource(encoded.mime, obsKey: copyID, maxBytes: size, opener: opener, error: $0)
    }
    let result = try JSONSerialization.jsonObject(with: Data(handle.utf8)) as? [String: Any]
    return result?["lease_id"] as? String
  }

  private func observePasteboardSnapshot(
    _ eng: MobileEngine, snapshot: IOSClipboard.Snapshot, explicit: Bool, localOnly: Bool,
    encodedImage: IOSClipboard.EncodedImage? = nil, sendSessionID: String? = nil
  ) throws -> String {
    let version = snapshot.version
    let leaseID: String?
    do {
      if let code = snapshot.captureFailure {
        switch code {
        case "limit_exceeded": throw IOSClipboard.UploadImageError.sizeLimit
        case "unsupported":
          throw UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"unsupported clipboard image\"}")
        default: throw IOSClipboard.UploadImageError.invalidImage
        }
      }
      if let encodedImage {
        guard let staged = try stageEncodedClipboardImage(encodedImage, in: eng, copyID: version.copyID) else {
          return #"{"skipped":true,"reason":"empty_or_unsupported"}"#
        }
        leaseID = staged
      } else if let content = snapshot.content {
        let input: IOSClipboard.Content
        if case .image(let image) = content {
          input = .png(try IOSClipboard.renderUploadPNG(image))
        } else {
          input = content
        }
        guard let staged = try IOSClipboard.stage(input, in: eng, copyID: version.copyID) else {
          return #"{"skipped":true,"reason":"empty_or_unsupported"}"#
        }
        leaseID = staged
      } else if snapshot.hasSupportedType {
        return #"{"skipped":true,"reason":"read_unavailable"}"#
      } else if snapshot.isEmpty && !explicit {
        leaseID = nil
      } else {
        return #"{"skipped":true,"reason":"empty_or_unsupported"}"#
      }
    } catch IOSClipboard.UploadImageError.invalidImage {
      throw UnicModuleException("[unic:invalid_argument] {\"code\":\"invalid_argument\",\"message\":\"invalid clipboard image\"}")
    } catch IOSClipboard.UploadImageError.sizeLimit {
      throw UnicModuleException("[unic:limit_exceeded] {\"code\":\"limit_exceeded\",\"message\":\"clipboard image exceeds the size limit\"}")
    }
    defer { if let leaseID { try? eng.releaseContent(leaseID) } }
    if !explicit && self.isShareSessionActiveLocked() {
      return #"{"skipped":true,"reason":"share_session"}"#
    }
    let result: String
    if explicit, let leaseID {
      let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
      guard current == version else { return #"{"skipped":true,"reason":"stale"}"# }
      let token = try sendSessionToken(sendSessionID)
      var request: [String: Any] = ["request_id": "mobile-clipboard-\(UUID().uuidString)", "lease_id": leaseID]
      if token != nil { request["cancel_on_context"] = true }
      let data = try JSONSerialization.data(withJSONObject: request)
      result = try callGoString { eng.commitContent(token, reqJSON: String(decoding: data, as: UTF8.self), error: $0) }
    } else {
      result = try self.clipboardObservation.observe(eng, leaseID: leaseID, version: version, localOnly: localOnly)
    }
    self.unconfirmedClipboardWrite = nil
    self.lastObservedPasteboardVersion = version
    self.localClipboardChanged = true
    self.keyboardBridge.recordPasteboardState(version, handling: .captured)
    return trackSendSubmission(result)
  }

  private func retainUnconfirmedClipboardWrite(_ eng: MobileEngine, readback: IOSClipboard.Snapshot?) {
    let candidate = readback ?? DispatchQueue.main.sync { IOSClipboard.read(UIPasteboard.general) }
    self.unconfirmedClipboardWrite = IOSClipboard.UnconfirmedWrite(version: candidate?.version)
    guard let snapshot = candidate else { return }
    self.keyboardBridge.recordPasteboardState(snapshot.version, handling: .unconfirmed)
    _ = try? self.observePasteboardSnapshot(eng, snapshot: snapshot, explicit: false, localOnly: true)
  }

  private final class EngineEventBridge: NSObject, MobileHostSinkProtocol, @unchecked Sendable {
    weak var owner: UnicEngineModule?
    init(_ owner: UnicEngineModule) { self.owner = owner }

    func onEvent(_ eventJSON: String?) {
      guard let owner, let eventJSON else { return }
      owner.sendEvent("onEngineEvent", ["event": eventJSON])
      if eventJSON.contains("history") || eventJSON.contains("received") || eventJSON.contains("device") {
        owner.engineQueue.async { [weak owner] in
          owner?.scheduleKeyboardSnapshotPublish(delay: 0.35)
        }
      }
    }

    func onResyncRequired(_ reason: String?) {
      guard let owner else { return }
      owner.sendEvent("onEngineResync", ["reason": reason ?? "overflow"])
      owner.engineQueue.async { [weak owner] in
        owner?.scheduleKeyboardSnapshotPublish(delay: 0.35)
      }
    }

    func clipboardAvailable() -> Bool { owner?.isForeground == true }
    func dispatchClipboard(_ request: MobileClipboardRequest?) {
      guard let owner, let request else { return }
      owner.engineQueue.async { [weak owner] in
        guard let owner, request.active(), owner.isForeground, let eng = owner.engine,
              !owner.isShareSessionActiveLocked(),
              (try? owner.externalClipboard(eng, request)) == true else {
          request.complete("", text: "", html: "", png: nil)
          return
        }
      }
    }
  }

  private func externalClipboard(_ eng: MobileEngine, _ request: MobileClipboardRequest) throws -> Bool {
    if request.lease().isEmpty {
      guard let snapshot = DispatchQueue.main.sync(execute: {
        request.active() && self.isForeground ? IOSClipboard.read(UIPasteboard.general) : nil
      }) else { return false }
      let version = snapshot.version.copyID
      switch snapshot.content {
      case .text(let text):
        guard text.utf8.count <= 4_194_304,
              !text.trimmingCharacters(in: .whitespacesAndNewlines).hasPrefix("unic-pair:") else { return false }
        request.complete(version, text: text, html: "", png: nil)
      case .png(let data): request.complete(version, text: "", html: "", png: data)
      case .image(let image): request.complete(version, text: "", html: "", png: try IOSClipboard.renderUploadPNG(image))
      case nil:
        guard !snapshot.hasSupportedType else { return false }
        request.complete(version, text: "", html: "", png: nil)
      }
      return true
    }
    guard let data = request.payload() else { return false }
    let content: IOSClipboard.Content
    if request.format() == "image/png" {
      guard let image = IOSClipboard.Content.receivedImage(data, mime: "image/png") else { return false }
      content = image
    } else {
      content = .text(String(decoding: data, as: UTF8.self))
    }
    let result: IOSClipboard.WriteResult = DispatchQueue.main.sync {
      guard request.active(), self.isForeground else { return .unavailable }
      return IOSClipboard.write(content, to: UIPasteboard.general)
    }
    guard case .applied(let snapshot) = result else { return false }
    recordLocalClipboardWrite(eng, result: result)
    clipboardObservation = IOSClipboardObservation()
    try clipboardObservation.begin(eng, lease: request.lease())
    request.complete(snapshot.version.copyID, text: "", html: "", png: nil)
    return true
  }

  private func recordLocalClipboardWrite(_ eng: MobileEngine, result: IOSClipboard.WriteResult) {
    switch result {
    case .unavailable:
      return
    case .unconfirmed(let snapshot):
      self.retainUnconfirmedClipboardWrite(eng, readback: snapshot)
    case .applied(let snapshot):
      self.unconfirmedClipboardWrite = nil
      self.lastObservedPasteboardVersion = snapshot.version
      self.lastProbedPasteboardMetadata = snapshot.metadata
      self.keyboardBridge.recordPasteboardState(snapshot.version, handling: .applied)
    }
  }

  private func completeClipboardApply(_ eng: MobileEngine, token: String, result: IOSClipboard.WriteResult) throws -> Bool {
    switch result {
    case .unavailable:
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      return false
    case .unconfirmed(let snapshot):
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
      self.retainUnconfirmedClipboardWrite(eng, readback: snapshot)
      return false
    case .applied(let snapshot):
      self.recordLocalClipboardWrite(eng, result: result)
      guard let content = snapshot.content,
            let baseline = try IOSClipboard.stage(content, in: eng, copyID: snapshot.version.copyID) else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
        return false
      }
      defer { try? eng.releaseContent(baseline) }
      let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
      guard current == snapshot.version else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        if current != nil {
          self.probePasteboardIfNeededLocked()
        } else {
          self.retainUnconfirmedClipboardWrite(eng, readback: nil)
        }
        return false
      }
      try self.clipboardObservation.reportApplied(eng, token: token, leaseID: baseline, version: snapshot.version)
      return true
    }
  }

  private func isShareSessionActiveLocked() -> Bool {
    if !self.shareSessionActive &&
      (IncomingShare.hasHandoff() || IncomingShare().ids().contains(where: { !self.offeredShareIDs.contains($0) })) {
      self.shareSessionActive = true
    }
    return self.shareSessionActive
  }

  private func endShareSessionLocked() {
    guard self.shareSessionActive, !IncomingShare.hasHandoff(),
          !IncomingShare().ids().contains(where: { !self.offeredShareIDs.contains($0) }) else { return }
    if let eng = self.engine, let raw = try? callGoString({ eng.listReceived($0) }),
       let entries = try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [[String: Any]] {
      self.shareReceipts = Set(entries.compactMap { $0["receipt_id"] as? String })
    }
    self.shareSessionActive = false
    self.shareExitProbePending = true
    self.probePasteboardIfNeededLocked()
  }

  private func mayWriteReceivedClipboard(_ clipboard: UIPasteboard, version: IOSClipboard.Version, automatic: Bool, catchup: Bool) -> Bool {
    guard automatic else { return true }
    guard self.isForeground, !self.isShareSessionActiveLocked(), self.unconfirmedClipboardWrite?.includes(version) != true else { return false }
    let handling = self.keyboardBridge.pasteboardHandling(for: version)
    let known = version == self.lastObservedPasteboardVersion || handling == .captured || handling == .applied
    return (known || clipboard.numberOfItems == 0) && !(catchup && self.localClipboardChanged)
  }

  private func probePasteboardIfNeededLocked(consumeShortcutRequest: Bool = false) {
    guard self.isForeground, self.initialClipboardProbeReady, self.engine != nil,
          !self.isShareSessionActiveLocked() else { return }
    let forcedShortcutSync = consumeShortcutRequest && UnicShortcutSyncCoordinator.shared.consumePendingForegroundClipboardSync()
    guard self.automaticCapture || forcedShortcutSync else { return }
    // The UI probe only reads metadata. Content and the private write marker
    // are read when the host actually handles an observation or application.
    let metadata = DispatchQueue.main.sync { IOSClipboard.metadata(of: UIPasteboard.general) }
    guard let metadata else { return }
    let changeCount = metadata.changeCount
    // Only foreground probes need to reconcile a share that ran in another
    // process. The extension never posts an inbox entry for a direct send.
    let nativeShareExit = consumeShortcutRequest && self.manualClipboardChangeCount != changeCount &&
      mobileShareRequiresManualCapture(changeCount)
    let manualOnly = self.shareExitProbePending || nativeShareExit
    self.shareExitProbePending = false
    if manualOnly { self.manualClipboardChangeCount = changeCount }
    let state = self.keyboardBridge.pasteboardState()
    let alreadyHandled = state.map { $0.handling != .unconfirmed && metadata.matches($0.version) } ?? false
    let known = self.lastObservedPasteboardVersion.map(metadata.matches) == true || alreadyHandled
    if !known && (metadata.hasStrings || metadata.hasImages || (metadata.isEmpty && self.lastObservedPasteboardVersion != nil)) {
      self.localClipboardChanged = true
    }
    if metadata.isEmpty {
      self.lastObservedPasteboardVersion = IOSClipboard.Version(changeCount: changeCount, writeID: nil)
    }
    if !forcedShortcutSync && (alreadyHandled ||
       (!manualOnly && metadata == self.lastProbedPasteboardMetadata) ||
       (manualOnly && known)) {
      self.lastProbedPasteboardMetadata = metadata
      return
    }
    self.lastProbedPasteboardMetadata = metadata
    guard metadata.hasStrings || metadata.hasImages else { return }
    self.sendEvent("onClipboardChanged", [
      "changeCount": changeCount,
      "hasStrings": metadata.hasStrings,
      "hasImages": metadata.hasImages,
      "manualOnly": manualOnly,
    ])
  }

  private func startPasteboardObserver() {
    guard pasteboardObserver == nil else { return }
    pasteboardObserver = NotificationCenter.default.addObserver(
      forName: UIPasteboard.changedNotification,
      object: nil,
      queue: nil
    ) { [weak self] _ in
      guard let self = self else { return }
      self.engineQueue.async {
        self.probePasteboardIfNeededLocked()
      }
    }
  }

  private func stopPasteboardObserver() {
    if let obs = pasteboardObserver {
      NotificationCenter.default.removeObserver(obs)
      pasteboardObserver = nil
    }
  }

  private func applyClipboardContent(_ eng: MobileEngine, token: String, content: IOSClipboard.Content, expectedVersion: IOSClipboard.Version, automatic: Bool = false, catchup: Bool = false) throws -> Bool {
    let write = DispatchQueue.main.sync { () -> IOSClipboard.WriteResult? in
      let board = UIPasteboard.general
      guard IOSClipboard.version(of: board) == expectedVersion,
            self.mayWriteReceivedClipboard(board, version: expectedVersion, automatic: automatic, catchup: catchup) else {
        return nil
      }
      return IOSClipboard.write(content, to: board, expected: expectedVersion)
    }
    guard let write else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
      self.probePasteboardIfNeededLocked()
      return false
    }
    return try self.completeClipboardApply(eng, token: token, result: write)
  }

  private func copyLocalClipboardText(_ text: String, expires: Date? = nil) throws {
    let eng = try self.requireEngine()
    if let expires, expires <= Date() {
      throw UnicModuleException("[unic:expired] {\"code\":\"expired\",\"message\":\"pairing ticket expired\"}")
    }
    let result = DispatchQueue.main.sync {
      IOSClipboard.write(.text(text), to: UIPasteboard.general, expires: expires)
    }
    self.recordLocalClipboardWrite(eng, result: result)
    guard case .applied = result else {
      throw UnicModuleException("[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"clipboard write could not be confirmed\"}")
    }
  }

  private func derivedClipboardImage(_ eng: MobileEngine, ticketJSON: String) throws -> IOSClipboard.Content? {
    let cache = URL(fileURLWithPath: try cacheDirectoryPath(), isDirectory: true)
    let dest = cache.appendingPathComponent("apply-\(UUID().uuidString).png")
    defer { try? FileManager.default.removeItem(at: dest) }
    try eng.deriveClipboardPNG(ticketJSON, destPath: dest.path)
    return IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
  }

  private func applyReceivedToClipboard(_ receiptID: String, automatic: Bool?) throws -> String {
    do {
      let eng = try self.requireEngine()
      let recvJSON = try callGoString { eng.listReceived($0) }
      guard let recvData = recvJSON.data(using: .utf8),
            let list = try? JSONSerialization.jsonObject(with: recvData) as? [[String: Any]],
            let entry = list.first(where: { ($0["receipt_id"] as? String) == receiptID }),
            let content = entry["content"] as? [String: Any],
            let parts = content["parts"] as? [[String: Any]] else {
        throw UnicModuleException("[unic:not_found] {\"code\":\"not_found\",\"message\":\"received item not found\"}")
      }
      let automatic = automatic ?? false
      if automatic && (self.isShareSessionActiveLocked() || self.shareReceipts.contains(receiptID)) {
        return #"{"applied":false}"#
      }
      guard let expectedVersion = DispatchQueue.main.sync(execute: { IOSClipboard.version(of: UIPasteboard.general) }) else {
        if automatic { return #"{"applied":false}"# }
        throw UnicModuleException("[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard changed before copy\"}")
      }
      try self.clipboardObservation.begin(eng)
      let beginPayload: [String: Any] = [
        "receipt_id": receiptID,
        "expected_epoch": self.clipboardObservation.epoch,
        "expected_sequence": String(self.clipboardObservation.sequence),
        "automatic": automatic,
      ]
      let beginData = try JSONSerialization.data(withJSONObject: beginPayload)
      let ticketJSON = try callGoString { eng.beginApply(String(decoding: beginData, as: UTF8.self), error: $0) }
      guard let ticket = try JSONSerialization.jsonObject(with: Data(ticketJSON.utf8)) as? [String: Any],
            let token = ticket["token"] as? String,
            let leaseID = ticket["lease_id"] as? String else {
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid apply ticket\"}")
      }

      var reported = false
      defer {
        if !reported {
          IOSClipboardObservation.endApply(eng, token: token, errorCode: "internal", outcome: "failed")
        }
        try? eng.releaseContent(leaseID)
      }

      let payload: IOSClipboard.Content?
      if ticket["derive_png"] as? Bool == true {
        payload = try derivedClipboardImage(eng, ticketJSON: ticketJSON)
      } else if let image = parts.first(where: { ($0["kind"] as? String) == "representation" && (($0["mime"] as? String)?.hasPrefix("image/") == true) }) {
        if (image["mime"] as? String) == "image/png", let partID = image["id"] as? String {
          let cacheDir = URL(fileURLWithPath: try self.cacheDirectoryPath(), isDirectory: true)
          let dest = cacheDir.appendingPathComponent("apply-recv-\(UUID().uuidString).img")
          defer { try? FileManager.default.removeItem(at: dest) }
          var written: Int64 = 0
          try eng.exportPart(toFile: leaseID, partID: partID, destPath: dest.path, ret0_: &written)
          payload = IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
        } else {
          payload = nil
        }
      } else if let text = parts.first(where: { ($0["kind"] as? String) == "representation" && (($0["mime"] as? String) == "text/plain" || ($0["mime"] as? String) == "text/html") }),
                let partID = text["id"] as? String {
        let textJSON = try callGoString { eng.readLeasedText(leaseID, partID: partID, maxBytes: 4_194_304, error: $0) }
        let preview = try JSONSerialization.jsonObject(with: Data(textJSON.utf8)) as? [String: Any]
        payload = (preview?["text"] as? String).flatMap { $0.isEmpty ? nil : .text($0) }
      } else {
        payload = nil
      }

      guard let payload else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        reported = true
        throw UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"received content cannot be applied to clipboard\"}")
      }

      let applied = try self.applyClipboardContent(
        eng, token: token, content: payload, expectedVersion: expectedVersion,
        automatic: automatic, catchup: entry["delivery_mode"] as? String == "catchup"
      )
      reported = true
      if !automatic && !applied {
        throw UnicModuleException("[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard write could not be confirmed\"}")
      }
      return "{\"applied\":\(applied)}"
    } catch let err as UnicModuleException {
      throw err
    } catch {
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func applyHistoryToClipboard(_ historyID: String) throws -> String {
    do {
      let eng = try self.requireEngine()
      guard let expectedVersion = DispatchQueue.main.sync(execute: { IOSClipboard.version(of: UIPasteboard.general) }) else {
        throw UnicModuleException("[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard changed before copy\"}")
      }
      try self.clipboardObservation.begin(eng)
      let ticketJSON = try callGoString {
        eng.beginApplyHistory(
          historyID, expectedEpoch: self.clipboardObservation.epoch,
          expectedSequence: String(self.clipboardObservation.sequence), userRestore: true, error: $0
        )
      }
      guard let ticket = try JSONSerialization.jsonObject(with: Data(ticketJSON.utf8)) as? [String: Any],
            let token = ticket["token"] as? String,
            let leaseID = ticket["lease_id"] as? String else {
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid apply ticket\"}")
      }

      var reported = false
      defer {
        if !reported {
          IOSClipboardObservation.endApply(eng, token: token, errorCode: "internal", outcome: "failed")
        }
        try? eng.releaseContent(leaseID)
      }

      let itemJSON = try callGoString { eng.getHistoryItem(historyID, error: $0) }
      let item = try JSONSerialization.jsonObject(with: Data(itemJSON.utf8)) as? [String: Any]
      let payload: IOSClipboard.Content?
      if ticket["derive_png"] as? Bool == true {
        payload = try derivedClipboardImage(eng, ticketJSON: ticketJSON)
      } else if item?["kind"] as? String == "image" {
        let parts = item?["parts"] as? [[String: Any]]
        let firstImageMIME = parts?.first(where: { (($0["mime"] as? String)?.hasPrefix("image/") == true) })?["mime"] as? String
        if firstImageMIME == "image/png" {
          let cacheDir = URL(fileURLWithPath: try self.cacheDirectoryPath(), isDirectory: true)
          let dest = cacheDir.appendingPathComponent("apply-\(UUID().uuidString).img")
          defer { try? FileManager.default.removeItem(at: dest) }
          _ = try callGoString {
            eng.exportHistoryPart(toFile: historyID, mimePrefix: "image/", destPath: dest.path, error: $0)
          }
          payload = IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
        } else {
          payload = nil
        }
      } else {
        let previewJSON = try callGoString { eng.readHistoryFullText(historyID, maxBytes: 4_194_304, error: $0) }
        let preview = try JSONSerialization.jsonObject(with: Data(previewJSON.utf8)) as? [String: Any]
        payload = (preview?["text"] as? String).flatMap { $0.isEmpty ? nil : .text($0) }
      }

      guard let payload else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        reported = true
        throw UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"clipboard content could not be applied\"}")
      }

      let applied = try self.applyClipboardContent(eng, token: token, content: payload, expectedVersion: expectedVersion)
      reported = true
      guard applied else {
        throw UnicModuleException("[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard write could not be confirmed\"}")
      }
      return #"{"applied":true}"#
    } catch let err as UnicModuleException {
      throw err
    } catch {
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func resolveDirectory(overrideEnv: String, fallbackSubdir: String, searchPath: FileManager.SearchPathDirectory) throws -> String {
    let fm = FileManager.default
    let url: URL
    if let raw = mobileLaunchOverride(overrideEnv) {
      url = URL(fileURLWithPath: raw, isDirectory: true)
    } else {
      guard let base = fm.urls(for: searchPath, in: .userDomainMask).first else {
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"unavailable app container\"}")
      }
      url = base.appendingPathComponent(fallbackSubdir, isDirectory: true)
    }
    try fm.createDirectory(at: url, withIntermediateDirectories: true)
    return url.resolvingSymlinksInPath().path
  }

  private func defaultV1SourceDirectory() -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_V1_DIR") {
      return URL(fileURLWithPath: raw, isDirectory: true).resolvingSymlinksInPath().path
    }
    let fm = FileManager.default
    if let appSupport = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask).first {
      return appSupport.appendingPathComponent("UniClipboard", isDirectory: true).resolvingSymlinksInPath().path
    }
    return ""
  }

  private func legacyMobileConfigJSON() -> String {
    let fm = FileManager.default
    var databaseCandidates: [String] = []
    var attachmentRoots: [String] = []

    if let rawDB = mobileLaunchOverride("UNIC_MOBILE_LEGACY_DB") {
      databaseCandidates.append(URL(fileURLWithPath: rawDB).resolvingSymlinksInPath().path)
    }
    if let rawAttachments = mobileLaunchOverride("UNIC_MOBILE_LEGACY_ATTACHMENTS") {
      for segment in rawAttachments.split(separator: ":") {
        let trimmed = segment.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
          attachmentRoots.append(URL(fileURLWithPath: trimmed, isDirectory: true).resolvingSymlinksInPath().path)
        }
      }
    }

    var groupIDs: [String] = []
    if let bundleID = Bundle.main.bundleIdentifier, !bundleID.isEmpty {
      groupIDs.append("group.\(bundleID)")
      if bundleID == "app.uniclipboard.UniClipboard" {
        groupIDs.append("group.app.uniclipboard.ios")
      }
    }
    for groupID in groupIDs {
      if let container = fm.containerURL(forSecurityApplicationGroupIdentifier: groupID) {
        let dbURL = container
          .appendingPathComponent("Databases", isDirectory: true)
          .appendingPathComponent("uniclipboard.db")
        databaseCandidates.append(dbURL.resolvingSymlinksInPath().path)
        let payloadsURL = container.appendingPathComponent("payloads", isDirectory: true)
        attachmentRoots.append(payloadsURL.resolvingSymlinksInPath().path)
      }
    }

    if let docs = fm.urls(for: .documentDirectory, in: .userDomainMask).first {
      let sandboxDB = docs
        .appendingPathComponent("SQLite", isDirectory: true)
        .appendingPathComponent("uniclipboard.db")
      databaseCandidates.append(sandboxDB.resolvingSymlinksInPath().path)
      let clipboardsDir = docs.appendingPathComponent("clipboards", isDirectory: true)
      attachmentRoots.append(clipboardsDir.resolvingSymlinksInPath().path)
    }
    if let caches = fm.urls(for: .cachesDirectory, in: .userDomainMask).first {
      let tempFilesDir = caches.appendingPathComponent("temp_files", isDirectory: true)
      attachmentRoots.append(tempFilesDir.resolvingSymlinksInPath().path)
    }

    let payload: [String: Any] = [
      "database_candidates": databaseCandidates,
      "attachment_roots": attachmentRoots,
    ]
    guard let data = try? JSONSerialization.data(withJSONObject: payload),
          let text = String(data: data, encoding: .utf8) else {
      return "{}"
    }
    return text
  }

  private func applyExtensionReadableProtection(at rootURL: URL) {
    let fm = FileManager.default
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    try? fm.setAttributes(attrs, ofItemAtPath: rootURL.path)
    if let enumerator = fm.enumerator(at: rootURL, includingPropertiesForKeys: nil) {
      for case let itemURL as URL in enumerator {
        try? fm.setAttributes(attrs, ofItemAtPath: itemURL.path)
      }
    }
  }

  /// One-time migration of existing v2 Engine data from private Application Support
  /// into the shared App Group container so the iOS Keyboard Extension can share the
  /// same DataDir via time-sliced exclusive locking (0035).
  private func migrateLegacyPrivateDataDirIfNeeded(to targetURL: URL) {
    guard !legacyDataMigrated else { return }
    legacyDataMigrated = true
    let fm = FileManager.default
    let targetDB = targetURL.appendingPathComponent("unic.db")
    let targetSetup = targetURL.appendingPathComponent("mobile-setup.json")
    if fm.fileExists(atPath: targetDB.path) || fm.fileExists(atPath: targetSetup.path) {
      return
    }
    guard let privateBase = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
      return
    }
    let legacyURL = privateBase.appendingPathComponent("unic-v2", isDirectory: true)
    let legacyDB = legacyURL.appendingPathComponent("unic.db")
    let legacySetup = legacyURL.appendingPathComponent("mobile-setup.json")
    guard fm.fileExists(atPath: legacyDB.path) || fm.fileExists(atPath: legacySetup.path) else {
      return
    }
    let parent = targetURL.deletingLastPathComponent()
    let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
    do {
      try fm.createDirectory(at: parent, withIntermediateDirectories: true, attributes: attrs)
      let stagingURL = parent.appendingPathComponent(".unic-v2-migrate-\(UUID().uuidString)", isDirectory: true)
      defer { try? fm.removeItem(at: stagingURL) }
      try fm.copyItem(at: legacyURL, to: stagingURL)
      // Remove any transient lock file copied from legacy dir before activating target.
      try? fm.removeItem(at: stagingURL.appendingPathComponent("unic.lock"))
      applyExtensionReadableProtection(at: stagingURL)
      if fm.fileExists(atPath: targetURL.path) {
        try fm.removeItem(at: targetURL)
      }
      try fm.moveItem(at: stagingURL, to: targetURL)
      // Remove legacy copy only after target DB/setup is verified in place.
      if fm.fileExists(atPath: targetDB.path) || fm.fileExists(atPath: targetSetup.path) {
        try? fm.removeItem(at: legacyURL)
      }
    } catch {
      // Preserve legacy directory intact on any migration error.
    }
  }

  private func dataDirectoryPath() throws -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_DATA_DIR") {
      let url = URL(fileURLWithPath: raw, isDirectory: true)
      try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
      return url.resolvingSymlinksInPath().path
    }
    if let group = mobileSharedAppGroupContainerURL() {
      let fm = FileManager.default
      let target = mobileAppGroupDataDirectory(group)
      migrateLegacyPrivateDataDirIfNeeded(to: target)
      let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
      try fm.createDirectory(at: target, withIntermediateDirectories: true, attributes: attrs)
      return target.resolvingSymlinksInPath().path
    }
    return try resolveDirectory(overrideEnv: "UNIC_MOBILE_DATA_DIR", fallbackSubdir: "unic-v2", searchPath: .applicationSupportDirectory)
  }

  private func cacheDirectoryPath() throws -> String {
    if let raw = mobileLaunchOverride("UNIC_MOBILE_CACHE_DIR") {
      let url = URL(fileURLWithPath: raw, isDirectory: true)
      try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
      return url.resolvingSymlinksInPath().path
    }
    if let group = mobileSharedAppGroupContainerURL() {
      let fm = FileManager.default
      let target = mobileAppGroupCacheDirectory(group)
      let attrs: [FileAttributeKey: Any] = [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication]
      try fm.createDirectory(at: target, withIntermediateDirectories: true, attributes: attrs)
      return target.resolvingSymlinksInPath().path
    }
    return try resolveDirectory(overrideEnv: "UNIC_MOBILE_CACHE_DIR", fallbackSubdir: "unic-cache", searchPath: .cachesDirectory)
  }

  private func ensureSetupSession() throws -> MobileMigrationSession {
    if let existing = setupSession {
      return existing
    }
    let dataDir = try dataDirectoryPath()
    UnicStartup.profileResolved(dataDir)
    let defaultV1 = defaultV1SourceDirectory()
    var err: NSError?
    guard let created = MobileOpenSetupFlow(dataDir, defaultV1, &err) else {
      if let err = err {
        throw UnicModuleException(formatGoError(err))
      }
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"open setup flow failed\"}")
    }
    try created.configureLegacyMobile(legacyMobileConfigJSON())
    setupSession = created
    return created
  }

  private func openEngineInternal(deviceName: String?, retryOnInUse: Bool) throws -> String {
    guard let generation = foregroundAdmission else { throw ForegroundEngineOpen.deferred }
    try checkEngineReleased()
    if let existing = self.engine {
      return try callGoString { existing.getState($0) }
    }
    let token = MobileNewCancelToken()
    try foregroundLock.withLock {
      guard foregroundActive && !destroyed && foregroundGeneration == generation else {
        throw ForegroundEngineOpen.deferred
      }
      startupToken = token
    }
    defer { foregroundLock.withLock { startupToken = nil } }

    let dataDir = try self.dataDirectoryPath()
    let cacheDir = try self.cacheDirectoryPath()
    let (resolvedName, deviceKind): (String, String) = DispatchQueue.main.sync {
      let candidate = deviceName?.trimmingCharacters(in: .whitespacesAndNewlines)
      let name = (candidate?.isEmpty == false) ? candidate! : UIDevice.current.name
      let kind: String
      switch UIDevice.current.userInterfaceIdiom {
      case .phone:
        kind = "phone"
      case .pad:
        kind = "tablet"
      default:
        kind = "unknown"
      }
      return (name, kind)
    }
    var cfg: [String: Any] = [
      "data_dir": dataDir,
      "cache_dir": cacheDir,
      "device_name": resolvedName,
      "device_info": [
        "kind": deviceKind,
        "os": "ios",
      ],
      "foreground": isForeground,
      "host_capabilities": hostCapabilities(foreground: true),
    ]
    if let rawDerp = mobileLaunchOverride("UNIC_TAILCAT_DERP_MAP_URL"),
       let url = URL(string: rawDerp),
       let scheme = url.scheme?.lowercased(),
       (scheme == "http" || scheme == "https"),
       let host = url.host?.lowercased(),
       (host == "localhost" || host == "127.0.0.1" || host.hasPrefix("10.") || host.hasPrefix("192.168.") || host.hasPrefix("172.")) {
      cfg["derp_map_url"] = rawDerp
    }
    let cfgData = try JSONSerialization.data(withJSONObject: cfg)
    let cfgJSON = String(data: cfgData, encoding: .utf8) ?? "{}"

    var created: MobileEngine?
    var lastErr: NSError?
    let maxAttempts = retryOnInUse ? 30 : 1
    for attempt in 0..<maxAttempts {
      try checkForegroundAdmission(generation)
      var newErr: NSError?
      MobileRegisterLANBrowser(LANBrowserHost())
      if let eng = MobileNewEngine(cfgJSON, &newErr) {
        created = eng
        break
      }
      lastErr = newErr
      let raw = newErr?.localizedDescription ?? ""
      if retryOnInUse && raw.contains("\"in_use\"") && attempt + 1 < maxAttempts {
        Thread.sleep(forTimeInterval: 0.05)
        continue
      }
      break
    }
    guard let eng = created else {
      try checkForegroundAdmission(generation)
      if let lastErr = lastErr {
        throw UnicModuleException(formatGoError(lastErr))
      }
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"new engine failed\"}")
    }
    let sink = EngineEventBridge(self)
    do {
      try checkForegroundAdmission(generation)
      let snapshotJSON = try callGoString { eng.subscribeHost(sink, error: $0) }
      eng.setHostResourceProvider(self.resourceCollector)
      try eng.setRuntimeState("active")
      try checkForegroundAdmission(generation)
      try eng.start(token)
      try foregroundLock.withLock {
        guard foregroundActive && !destroyed && foregroundGeneration == generation else {
          throw ForegroundEngineOpen.deferred
        }
        self.engine = eng
        self.lastInitDeviceName = resolvedName
        self.engineShouldResumeOnForeground = true
      }
      self.resourceCollector.notifyLifecycleTransition(appState: "foreground", engine: nil)
      var telemetryEnabled = false
      if let tJSON = try? callGoString({ eng.getTelemetryState($0) }),
         let tData = tJSON.data(using: .utf8),
         let tObj = try? JSONSerialization.jsonObject(with: tData) as? [String: Any],
         let cfgEnabled = tObj["configured_enabled"] as? Bool {
        telemetryEnabled = cfgEnabled
      }
      self.metricKitSubscriber.attach(engine: eng, queue: self.engineQueue, cacheDir: cacheDir, telemetryEnabled: telemetryEnabled)
      self.clipboardObservation = IOSClipboardObservation()
      self.startNetworkMonitor()
      self.startPasteboardObserver()
      if self.keyboardBridge.drainPendingActions(engine: eng) > 0 {
        self.scheduleKeyboardSnapshotPublish(delay: 0.1)
      } else {
        self.scheduleKeyboardSnapshotPublish(delay: 0.25)
      }
      let latest = try callGoString { eng.getState($0) }
      return latest.isEmpty ? snapshotJSON : latest
    } catch {
      if self.engine === eng {
        self.shutdownEngineInternal(keepResumeIntent: true)
      } else {
        self.closeOwnedEngineLocked(eng)
      }
      try checkForegroundAdmission(generation)
      if let error = error as? UnicModuleException { throw error }
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func requireEngine() throws -> MobileEngine {
    guard isForeground else {
      throw UnicModuleException("[unic:suspended] {\"code\":\"suspended\",\"message\":\"engine is unavailable in the background\"}")
    }
    if let eng = engine {
      return eng
    }
    if engineShouldResumeOnForeground {
      do {
        _ = try openEngineInternal(deviceName: lastInitDeviceName, retryOnInUse: true)
      } catch ForegroundEngineOpen.deferred {
        throw UnicModuleException("[unic:suspended] {\"code\":\"suspended\",\"message\":\"engine is unavailable in the background\"}")
      }
      self.sendEvent("onEngineResync", ["reason": "reopened"])
      if let reopened = engine {
        return reopened
      }
    }
    throw UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"engine is not initialized\"}")
  }

  private func finishCloudLogin(_ request: String, using eng: MobileEngine, promise: Promise) throws {
    promise.resolve(try callGoString { eng.finishCloudLogin(request, error: $0) })
  }

  private func settlePendingCloudLogin(_ result: Result<MobileEngine, Error>) {
    guard let pending = self.pendingCloudLogin else { return }
    self.pendingCloudLogin = nil
    pending.timeout.cancel()
    do {
      let eng = try result.get()
      guard DispatchTime.now() < pending.deadline else {
        throw UnicModuleException(Self.cloudLoginForegroundTimeoutError)
      }
      try self.finishCloudLogin(pending.request, using: eng, promise: pending.promise)
    } catch {
      pending.promise.reject((error as? UnicModuleException) ?? UnicModuleException(formatGoError(error)))
    }
  }

  private func shutdownEngineInternal(keepResumeIntent: Bool = false) {
    if !keepResumeIntent {
      trackedSends.removeAll()
      SendLiveActivityBridge.end()
      engineShouldResumeOnForeground = false
      initialClipboardProbeReady = false
      self.settlePendingCloudLogin(.failure(
        UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"engine was shut down during cloud sign-in\"}")
      ))
    }
    keyboardSyncWorkItem?.cancel()
    keyboardSyncWorkItem = nil
    metricKitSubscriber.detachEngine()
    if let eng = engine {
      engine = nil
      closeOwnedEngineLocked(eng)
    }
    resourceCollector.resetOnSuspension()
  }

  private func closeOwnedEngineLocked(_ eng: MobileEngine) {
    closingEngine = eng
    let started = DispatchTime.now()
    do {
      try eng.close(nil)
      closingEngine = nil
      let elapsed = (DispatchTime.now().uptimeNanoseconds - started.uptimeNanoseconds) / 1_000_000
      Self.lifecycleLog.notice("Foreground Engine released in \(elapsed, privacy: .public) ms")
    } catch {
      Self.lifecycleLog.error("Foreground Engine release could not be confirmed")
    }
  }

  private func checkEngineReleased() throws {
    guard closingEngine == nil else {
      throw UnicModuleException("[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"engine shutdown could not be confirmed\"}")
    }
  }

  private func scheduleKeyboardSnapshotPublish(delay: TimeInterval = 0.35) {
    keyboardSyncWorkItem?.cancel()
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.isForeground, let eng = self.engine else { return }
      self.keyboardSyncWorkItem = nil
      _ = try? self.keyboardBridge.publishSnapshot(engine: eng)
      UnicShortcutSyncCoordinator.shared.publishTrustedDevices(engine: eng)
    }
    keyboardSyncWorkItem = work
    engineQueue.asyncAfter(deadline: .now() + delay, execute: work)
  }

  func runShortcutSyncIfEngineOpen(
    payload: UnicShortcutSyncPayload,
    targetDeviceID: String?
  ) -> UnicShortcutSyncOutcome? {
    let activeEngine: (MobileEngine, UInt64)? = engineQueue.sync {
      guard let eng = self.engine, let generation = self.foregroundAdmission else { return nil }
      return (eng, generation)
    }
    guard let (eng, generation) = activeEngine else { return nil }
    let deadline: DispatchTime = .now() + 12.0
    let outcome = UnicShortcutSyncCoordinator.shared.commitAndWait(
      engine: eng,
      payload: payload,
      targetDeviceID: targetDeviceID,
      allowP2PConnectGrace: false,
      deadline: deadline,
      isAvailable: { self.foregroundAdmission == generation }
    )
    engineQueue.async { [weak self] in
      self?.scheduleKeyboardSnapshotPublish(delay: 0.25)
    }
    return outcome
  }

  private static func networkPathSignature(_ path: NWPath) -> String {
    let status: String
    switch path.status {
    case .satisfied: status = "satisfied"
    case .unsatisfied: status = "unsatisfied"
    case .requiresConnection: status = "requires_connection"
    @unknown default: status = "unknown"
    }
    // Only real transports matter: AWDL/low-latency-WLAN, utun and other
    // virtual interfaces flap constantly without changing reachability.
    let ifaces = path.availableInterfaces
      .filter { $0.type == .wifi || $0.type == .cellular || $0.type == .wiredEthernet }
      .map { "\($0.name):\($0.type)" }
      .sorted()
      .joined(separator: ",")
    return "\(status)|\(ifaces)|v4:\(path.supportsIPv4)|v6:\(path.supportsIPv6)"
  }

  private func startNetworkMonitor() {
    guard pathMonitor == nil else { return }
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      guard let self = self else { return }
      let sig = Self.networkPathSignature(path)
      self.engineQueue.async {
        guard self.isForeground else { return }
        let prev = self.lastNetworkPathSignature
        self.lastNetworkPathSignature = sig
        guard prev != nil, prev != sig else { return }
        self.scheduleNetworkChangeNotification()
      }
    }
    monitor.start(queue: DispatchQueue(label: "app.uniclipboard.netmon"))
    pathMonitor = monitor
  }

  /// Coalesces path changes into at most one engine notification per
  /// `networkChangeMinInterval`, delivered after a `networkChangeDebounce` quiet
  /// period. Must run on engineQueue.
  private func scheduleNetworkChangeNotification() {
    networkChangeWorkItem?.cancel()
    var delay = Self.networkChangeDebounce
    let now = ProcessInfo.processInfo.systemUptime
    if let last = lastNetworkChangeNotifyUptime {
      delay = max(delay, last + Self.networkChangeMinInterval - now)
    }
    let item = DispatchWorkItem { [weak self] in
      guard let self, self.isForeground else { return }
      self.networkChangeWorkItem = nil
      self.lastNetworkChangeNotifyUptime = ProcessInfo.processInfo.systemUptime
      try? self.engine?.notifyNetworkChanged()
    }
    networkChangeWorkItem = item
    engineQueue.asyncAfter(deadline: .now() + delay, execute: item)
  }

  private func stopNetworkMonitor() {
    pathMonitor?.cancel()
    pathMonitor = nil
    lastNetworkPathSignature = nil
    networkChangeWorkItem?.cancel()
    networkChangeWorkItem = nil
    lastNetworkChangeNotifyUptime = nil
  }

  private func stopSecurityScopedSetupURL() {
    if let prev = securityScopedSetupURL {
      prev.stopAccessingSecurityScopedResource()
      securityScopedSetupURL = nil
    }
  }

  private func setIdleTimerDisabled(_ disabled: Bool) {
    DispatchQueue.main.async {
      UIApplication.shared.isIdleTimerDisabled = disabled
    }
  }

  private func presenter() -> UIViewController? {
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
  private func presentShare(files: [URL], text: String? = nil, completion: @escaping (Bool, Error?) -> Void) {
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
  }

  private func presentDocumentPicker(types: [UTType], completion: @escaping ([URL]?) -> Void) {
    DispatchQueue.main.async { [weak self] in
      guard let self, let presenter = self.presenter(), self.activePickerCoordinator == nil else {
        completion(nil)
        return
      }
      let picker = UIDocumentPickerViewController(forOpeningContentTypes: types, asCopy: false)
      picker.allowsMultipleSelection = false
      let coordinator = DocumentPickerCoordinator { [weak self] urls in
        self?.activePickerCoordinator = nil
        completion(urls)
      }
      self.activePickerCoordinator = coordinator
      picker.delegate = coordinator
      presenter.present(picker, animated: true)
    }
  }

  private struct StagedExportFile {
    let url: URL
    let mime: String
  }

  // Count only the app's own containers. Directory enumeration does not follow
  // symlinks. Count each file resource only once.
  private func appStorageUsage(_ json: String) throws -> String {
    guard var usage = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Int] else {
      return json
    }
    let fm = FileManager.default
    let keys: Set<URLResourceKey> = [.isRegularFileKey, .fileSizeKey, .fileResourceIdentifierKey]
    var cachedBytesByID: [AnyHashable: Int] = [:]
    var total = 0
    var cache = 0
    let home = URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true)
    let bundle = Bundle.main.bundleURL
    for root in [bundle, home, mobileSharedAppGroupContainerURL()].compactMap({ $0 }) {
      guard let files = fm.enumerator(at: root, includingPropertiesForKeys: Array(keys)) else { return json }
      let caches = root.appendingPathComponent("Library/Caches").path + "/"
      for case let file as URL in files {
        guard let values = try? file.resourceValues(forKeys: keys), values.isRegularFile == true,
              let bytes = values.fileSize else { continue }
        let isCache = file.path.hasPrefix(caches)
        if let id = values.fileResourceIdentifier as? AnyHashable {
          if let counted = cachedBytesByID[id] {
            // The picker link can appear before its original in the inbox.
            if !isCache && counted > 0 {
              cache -= counted
              cachedBytesByID[id] = 0
            }
            continue
          }
          cachedBytesByID[id] = isCache ? bytes : 0
        }
        total += bytes
        if isCache { cache += bytes }
      }
      if root == bundle { usage["app_bytes"] = total }
    }
    usage["total_bytes"] = total
    usage["cache_bytes"] = cache
    return String(decoding: try JSONSerialization.data(withJSONObject: usage), as: UTF8.self)
  }

  private func stageExport(_ id: String, save: Bool = false) throws -> (URL, [StagedExportFile], () -> Void) {
    let eng = try requireEngine()
    let json = try callGoString { save ? eng.prepareHistorySave(id, error: $0) : eng.stageHistoryExport(id, imagesOnly: false, error: $0) }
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
    return (directory, staged, cleanup)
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

  private func commitPickedContent(
    _ eng: MobileEngine, handleJSON: String, requestID: String,
    deviceIdsJson: String? = nil, sendToken: MobileCancelToken? = nil
  ) throws -> String {
    guard let value = try JSONSerialization.jsonObject(with: Data(handleJSON.utf8)) as? [String: Any],
          let lease = value["lease_id"] as? String else {
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid content handle\"}")
    }
    defer { try? eng.releaseContent(lease) }
    var request: [String: Any] = ["request_id": requestID, "lease_id": lease]
    if sendToken != nil { request["cancel_on_context"] = true }
    if let deviceIdsJson,
       let ids = try? JSONSerialization.jsonObject(with: Data(deviceIdsJson.utf8)) as? [String],
       !ids.isEmpty {
      request["device_ids"] = ids
    }
    let requestJSON = String(decoding: try JSONSerialization.data(withJSONObject: request), as: UTF8.self)
    let submission = try callGoString { eng.commitContent(sendToken, reqJSON: requestJSON, error: $0) }
    return "{\"cancelled\":false,\"submission\":\(trackSendSubmission(submission))}"
  }

  private func commitPickedFile(
    _ url: URL, staged: PickedImageFile? = nil, deviceIdsJson: String? = nil,
    sendSessionID: String? = nil, promise: Promise
  ) {
    engineQueue.async {
      defer { staged?.remove() }
      do {
        let token = try self.sendSessionToken(sendSessionID)
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let eng = try self.requireEngine()
        let values = try url.resourceValues(forKeys: [.fileSizeKey, .contentModificationDateKey, .contentTypeKey, .nameKey])
        guard let size = values.fileSize else {
          throw UnicModuleException("[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"selected file size unavailable\"}")
        }
        let fileSize = Int64(size)
        let mtime = values.contentModificationDate?.timeIntervalSince1970 ?? 0
        let version = "mtime:\(Int64(mtime * 1000));size:\(fileSize)"
        let mime = (staged?.type ?? values.contentType)?.preferredMIMEType ?? "application/octet-stream"
        let name = staged?.name ?? values.name ?? url.lastPathComponent
        let opener = SecurityScopedFileOpener(url: url, fileSize: fileSize, version: version)
        let handle = try callGoString { eng.importFileSource(name, mime: mime, copyIntoEngine: true, opener: opener, error: $0) }
        promise.resolve(try self.commitPickedContent(
          eng, handleJSON: handle, requestID: "mobile-file-\(UUID().uuidString)",
          deviceIdsJson: deviceIdsJson, sendToken: token
        ))
      } catch let err as UnicModuleException {
        promise.reject(err)
      } catch {
        promise.reject(UnicModuleException(formatGoError(error)))
      }
    }
  }

  private func commitCameraPixels(_ image: UIImage, promise: Promise) {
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
          throw UnicModuleException("[unic:invalid_argument] {\"code\":\"invalid_argument\",\"message\":\"invalid image\"}")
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
  private func presentImagePicker(camera: Bool, promise: Promise) {
    guard let presenter = presenter(), activeMediaPicker == nil else {
      promise.reject(UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"no available presenter\"}"))
      return
    }
    if camera && !UIImagePickerController.isSourceTypeAvailable(.camera) {
      promise.reject(UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"camera unavailable\"}"))
      return
    }
    let coordinator = MediaPickerCoordinator { [weak self] image in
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
        promise.reject(UnicModuleException("[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"selected image file unavailable\"}"))
      case .limitExceeded:
        promise.reject(UnicModuleException("[unic:limit_exceeded] {\"code\":\"limit_exceeded\",\"message\":\"a file is over the size limit\"}"))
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

  private func resolvePendingEngineInitializationsLocked() {
    while isForeground, let pending = pendingEngineInitializations.first {
      UnicStartup.phase("engine")
      do {
        let snapshot = try openEngineInternal(deviceName: pending.deviceName, retryOnInUse: true)
        pendingEngineInitializations.removeFirst()
        UnicStartup.phase("history")
        pending.promise.resolve(snapshot)
      } catch ForegroundEngineOpen.deferred {
        // Leave startup pending for the next active lifecycle callback.
        return
      } catch {
        pendingEngineInitializations.removeFirst()
        pending.promise.reject(error)
      }
    }
  }

  private func cancelPendingEngineInitializationsLocked() {
    let pending = pendingEngineInitializations
    pendingEngineInitializations.removeAll()
    for request in pending {
      request.promise.reject(
        UnicModuleException("[unic:cancelled] {\"code\":\"cancelled\",\"message\":\"engine startup was cancelled\"}")
      )
    }
  }

  private func appBecameActive() {
    guard let generation = setForegroundAdmission(true) else { return }
    engineQueue.async { [self] in
      guard foregroundAdmission == generation else { return }
      _ = isShareSessionActiveLocked()
      endBackgroundTaskLocked()
      resolvePendingEngineInitializationsLocked()
      guard foregroundAdmission == generation else { return }
      let eng: MobileEngine
      do {
        eng = try requireEngine()
      } catch {
        settlePendingCloudLogin(.failure(error))
        return
      }
      guard foregroundAdmission == generation else { return }
      resourceCollector.notifyLifecycleTransition(appState: "foreground", engine: eng)
      startNetworkMonitor()
      startPasteboardObserver()
      updateHostCapabilities(eng, foreground: true)
      try? eng.setRuntimeState("active")
      if keyboardBridge.drainPendingActions(engine: eng) > 0 {
        scheduleKeyboardSnapshotPublish(delay: 0.1)
      } else {
        scheduleKeyboardSnapshotPublish(delay: 0.4)
      }
      probePasteboardIfNeededLocked(consumeShortcutRequest: true)
      settlePendingCloudLogin(.success(eng))
      sendEvent("onIncomingShare", [:])
    }
  }

  @MainActor
  private func appEnteredBackground() {
    guard setForegroundAdmission(false) != nil else { return }
    let task = UnicBackgroundTask()
    task.begin(name: "unic-engine-release") { [weak self, weak task] in
      guard let self, let task else { return }
      self.engineQueue.async { [self] in
        guard self.backgroundTask === task else { return }
        if self.isForeground {
          self.endBackgroundTaskLocked()
        } else {
          self.finishBackgroundReleaseLocked()
        }
      }
    }
    let remaining = UIApplication.shared.backgroundTimeRemaining
    let grace = min(Self.bgDrainMaxSeconds, max(0, remaining - Self.bgCloseReserveSeconds))
    let deadline: DispatchTime = .now() + grace
    engineQueue.async { [self] in
      self.endBackgroundTaskLocked()
      self.localClipboardChanged = false
      guard !self.isForeground else {
        task.end()
        return
      }
      self.backgroundTask = task
      self.resourceCollector.notifyLifecycleTransition(appState: "background", engine: nil)
      self.clipboardObservation = IOSClipboardObservation()
      self.stopPasteboardObserver()
      self.stopNetworkMonitor()
      let snapshotPending = self.keyboardSyncWorkItem != nil
      self.keyboardSyncWorkItem?.cancel()
      self.keyboardSyncWorkItem = nil
      if snapshotPending, let eng = self.engine {
        let snapshotDeadline = min(deadline, .now() + Self.bgSnapshotBudgetSeconds)
        // Preserve the last complete snapshot if the short refresh cannot finish.
        _ = try? self.keyboardBridge.publishSnapshot(engine: eng, includeMaintenance: false) {
          task.isAvailable && !self.isForeground && .now() < snapshotDeadline
        }
      }
      if let eng = self.engine, task.isAvailable, .now() < deadline, eng.hasActiveSends() {
        self.updateHostCapabilities(eng, foreground: false)
        self.refreshBackgroundSendsLocked(eng)
        self.scheduleBackgroundDrainPollLocked(eng: eng, deadline: deadline)
        return
      }
      self.finishBackgroundReleaseLocked()
    }
  }

  public func definition() -> ModuleDefinition {
    Name("UnicEngine")

    Events("onEngineEvent", "onEngineResync", "onMigrationProgress", "onClipboardChanged", "onIncomingShare")

    OnCreate { [weak self] in
      guard let self else { return }
      UnicShortcutSyncCoordinator.shared.attachModule(self)
      DispatchQueue.main.async { [weak self] in
        if UIApplication.shared.applicationState == .active {
          self?.appBecameActive()
        }
      }
    }

    OnAppBecomesActive { [weak self] in
      self?.appBecameActive()
    }

    OnAppEntersBackground { [weak self] in
      // Expo delivers this callback synchronously from UIKit's main-thread notification.
      MainActor.assumeIsolated { self?.appEnteredBackground() }
    }

    OnDestroy { [weak self] in
      guard let self = self else { return }
      let tokens = self.foregroundLock.withLock {
        self.destroyed = true
        return (self.startupToken, self.migrationToken)
      }
      tokens.0?.cancel()
      tokens.1?.cancel()
      UnicShortcutSyncCoordinator.shared.detachModule(self)
      self.destroySendSessions()
      self.engineQueue.async { [self] in
        self.stopPasteboardObserver()
        self.stopNetworkMonitor()
        self.stopSecurityScopedSetupURL()
        self.setIdleTimerDisabled(false)
        self.cancelPendingEngineInitializationsLocked()
        self.shutdownEngineInternal()
        self.endBackgroundTaskLocked()
        self.metricKitSubscriber.detachAndUnregister()
      }
    }

    // ---- First-install Setup & v1 Migration ----

    AsyncFunction("openSetupFlow") { () -> String in
      let sess = try self.ensureSetupSession()
      return try callGoString { sess.getState($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getSetupState") { () -> String in
      let sess = try self.ensureSetupSession()
      return try callGoString { sess.getState($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("detectSetupSource") { (dir: String) -> String in
      let sess = try self.ensureSetupSession()
      return try callGoString { sess.detectSource(dir, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("selectSetupCustomSource") { (promise: Promise) in
      self.presentDocumentPicker(types: [.folder]) { [weak self] urls in
        guard let self = self else {
          promise.resolve("{\"cancelled\":true}")
          return
        }
        guard let pickedURL = urls?.first else {
          promise.resolve("{\"cancelled\":true}")
          return
        }
        self.engineQueue.async {
          let didAccess = pickedURL.startAccessingSecurityScopedResource()
          do {
            let sess = try self.ensureSetupSession()
            let resolvedPath = pickedURL.resolvingSymlinksInPath().path
            let resultJSON = try callGoString { sess.selectSource(resolvedPath, error: $0) }
            self.stopSecurityScopedSetupURL()
            if didAccess {
              self.securityScopedSetupURL = pickedURL
            }
            var payload: [String: Any] = ["cancelled": false]
            if let data = resultJSON.data(using: .utf8),
               let parsed = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
              if let src = parsed["source"] as? String {
                payload["source"] = src
              }
              if let kind = parsed["source_kind"] as? String {
                payload["source_kind"] = kind
              }
              if let reqUnlock = parsed["requires_unlock"] as? Bool {
                payload["requires_unlock"] = reqUnlock
              }
            }
            let outData = try JSONSerialization.data(withJSONObject: payload)
            promise.resolve(String(data: outData, encoding: .utf8) ?? "{\"cancelled\":false}")
          } catch let err as UnicModuleException {
            if didAccess { pickedURL.stopAccessingSecurityScopedResource() }
            promise.reject(err)
          } catch {
            if didAccess { pickedURL.stopAccessingSecurityScopedResource() }
            promise.reject(UnicModuleException(formatGoError(error)))
          }
        }
      }
    }

    AsyncFunction("beginLaterMigration") { () in
      do {
        self.shutdownEngineInternal()
        try self.checkEngineReleased()
        let sess = try self.ensureSetupSession()
        try sess.beginLaterMigration()
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("runSetupMigration") { (passphrase: String?) -> String in
      self.shutdownEngineInternal()
      try self.checkEngineReleased()
      self.setIdleTimerDisabled(true)
      defer {
        self.setIdleTimerDisabled(false)
        self.foregroundLock.withLock { self.migrationToken = nil }
      }
      let sess = try self.ensureSetupSession()
      let token = MobileNewCancelToken()
      self.foregroundLock.withLock {
        if self.destroyed { token?.cancel() }
        self.migrationToken = token
      }
      let pwData: Data? = (passphrase?.isEmpty == false) ? passphrase!.data(using: .utf8) : nil
      let sink = MigrationProgressBridge { [weak self] stage, processed, total in
        self?.sendEvent("onMigrationProgress", [
          "stage": stage,
          "processed": processed,
          "total": total,
        ])
      }
      return try callGoString {
        sess.run(token, passphrase: pwData, secrets: KeychainSecretBridge(), sink: sink, error: $0)
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("cancelSetupMigration") { () in
      let token = self.foregroundLock.withLock { self.migrationToken }
      token?.cancel()
    }

    AsyncFunction("markSetupComplete") { () in
      do {
        let sess = try self.ensureSetupSession()
        try sess.markComplete()
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    // ---- Engine Lifecycle ----

    AsyncFunction("initializeEngine") { (deviceName: String?, promise: Promise) in
      self.pendingEngineInitializations.append((deviceName, promise))
      if self.foregroundLock.withLock({ self.destroyed }) {
        self.cancelPendingEngineInitializationsLocked()
        return
      }
      self.resolvePendingEngineInitializationsLocked()
    }.runOnQueue(engineQueue)

    Function("recordStartup") { (marker: String, code: String) in
      switch marker {
      case "":
        UnicStartup.finish(code)
      case "history":
        UnicStartup.phase("history")
      case "setup", "migration":
        UnicStartup.kind(marker)
      default:
        break
      }
    }

    Function("beginStartupResume") { UnicStartup.resumeFocusedHome() }

    Function("setSmoothnessScreen") { (screen: String) in
      self.smoothnessMonitor.start()
      self.smoothnessMonitor.setScreen(screen)
    }

    AsyncFunction("getSmoothnessSnapshot") { () -> String in
      self.smoothnessMonitor.start()
      return self.smoothnessMonitor.snapshotJSON()
    }

    Function("resetSmoothnessMetrics") { () in
      self.smoothnessMonitor.reset()
    }

    Function("segmentWords") { (text: String) -> [String] in
      guard !text.isEmpty else { return [] }
      let tokenizer = NLTokenizer(unit: .word)
      tokenizer.string = text
      var words: [String] = []
      tokenizer.enumerateTokens(in: text.startIndex..<text.endIndex) { range, _ in
        words.append(String(text[range]))
        return true
      }
      return words
    }

    Function("getDemoLaunchConfig") { () -> String? in
      guard Bundle.main.bundleIdentifier == "app.uniclipboard.UniClipboard.dev" else {
        return nil
      }
      let keys = [
        "UNIC_RUNTIME",
        "UNIC_DEMO_SCENE",
        "UNIC_DEMO_STAGE",
        "UNIC_DEMO_LANGUAGE",
        "UNIC_DEMO_THEME",
        "UNIC_DEMO_TAB",
        "UNIC_DEMO_SETTINGS_SECTION",
        "UNIC_DEMO_SEED_JSON",
        "UNIC_DEMO_SEED_B64",
      ]
      var config: [String: String] = [:]
      for key in keys {
        if let value = mobileLaunchOverride(key) {
          config[key] = value
        }
      }
      guard !config.isEmpty,
            let data = try? JSONSerialization.data(withJSONObject: config),
            let json = String(data: data, encoding: .utf8) else {
        return nil
      }
      return json
    }

    AsyncFunction("shutdownEngine") { () in
      self.stopPasteboardObserver()
      self.stopNetworkMonitor()
      self.clipboardObservation = IOSClipboardObservation()
      self.cancelPendingEngineInitializationsLocked()
      self.shutdownEngineInternal(keepResumeIntent: false)
      self.endBackgroundTaskLocked()
      try self.checkEngineReleased()
    }.runOnQueue(engineQueue)

    AsyncFunction("listIncomingShares") { () -> String in
      // Wait for the system share sheet to dismiss before presenting Send To.
      guard self.isForeground, !self.outgoingShareActive else { return "[]" }
      let ids = IncomingShare().ids()
      let handoff = IncomingShare.hasHandoff(consume: true)
      self.offeredShareIDs = Set(ids)
      if handoff || !ids.isEmpty { self.shareSessionActive = true }
      return String(decoding: try JSONSerialization.data(withJSONObject: ids), as: UTF8.self)
    }.runOnQueue(engineQueue)

    AsyncFunction("setShareSessionActive") { (active: Bool) in
      if active {
        self.shareSessionActive = true
      } else if !self.outgoingShareActive {
        self.endShareSessionLocked()
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("saveIncomingShare") { (id: String) -> String in
      guard self.isForeground else { return "null" }
      let inbox = IncomingShare()
      guard let item = inbox.item(id) else {
        throw UnicModuleException("[unic:not_found] {\"code\":\"not_found\",\"message\":\"shared item unavailable\"}")
      }
      let engine = try self.requireEngine()
      let result = try callGoString { engine.commitSharedItem(item.path, deviceIDsJSON: "", error: $0) }
      try inbox.remove(id)
      return result
    }.runOnQueue(engineQueue)

    // ---- iOS Keyboard Extension Bridge ----

    AsyncFunction("getKeyboardExtensionStatus") { () -> String in
      self.keyboardBridge.statusJSON()
    }.runOnQueue(engineQueue)

    AsyncFunction("setKeyboardPreferences") { (soundEnabled: Bool, hapticEnabled: Bool, autoSyncEnabled: Bool?) -> String in
      do {
        try self.keyboardBridge.savePreferences(
          soundEnabled: soundEnabled,
          hapticEnabled: hapticEnabled,
          autoSyncEnabled: autoSyncEnabled
        )
        return self.keyboardBridge.statusJSON()
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("syncKeyboardSnapshot") { () -> String in
      let eng = try self.requireEngine()
      do {
        let count = try self.keyboardBridge.publishSnapshot(engine: eng)
        UnicShortcutSyncCoordinator.shared.publishTrustedDevices(engine: eng)
        return "{\"count\":\(count)}"
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    // ---- iOS Shortcuts / App Intents Bridge ----

    AsyncFunction("getShortcutPreferences") { () -> String in
      let targetID = UnicShortcutSyncCoordinator.shared.defaultTargetDeviceID()
      let payload: [String: Any] = [
        "default_target_device_id": targetID as Any
      ]
      let data = try JSONSerialization.data(withJSONObject: payload)
      return String(data: data, encoding: .utf8) ?? "{}"
    }.runOnQueue(engineQueue)

    AsyncFunction("setShortcutDefaultTargetDevice") { (deviceID: String?) -> String in
      UnicShortcutSyncCoordinator.shared.setDefaultTargetDeviceID(deviceID)
      let saved = UnicShortcutSyncCoordinator.shared.defaultTargetDeviceID()
      let payload: [String: Any] = [
        "default_target_device_id": saved as Any
      ]
      let data = try JSONSerialization.data(withJSONObject: payload)
      return String(data: data, encoding: .utf8) ?? "{}"
    }.runOnQueue(engineQueue)

    AsyncFunction("openShortcutsApp") { (importURL: String?, promise: Promise) in
      DispatchQueue.main.async {
        var candidates: [URL] = []
        if let raw = importURL?.trimmingCharacters(in: .whitespacesAndNewlines),
           !raw.isEmpty,
           let url = URL(string: raw) {
          candidates.append(url)
        }
        if let createURL = URL(string: "shortcuts://create-shortcut") {
          candidates.append(createURL)
        }
        if let rootURL = URL(string: "shortcuts://") {
          candidates.append(rootURL)
        }

        func tryNext(_ index: Int) {
          guard index < candidates.count else {
            promise.resolve(false)
            return
          }
          let candidate = candidates[index]
          UIApplication.shared.open(candidate, options: [:]) { opened in
            if opened {
              promise.resolve(true)
            } else {
              tryNext(index + 1)
            }
          }
        }

        tryNext(0)
      }
    }

    AsyncFunction("getState") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getState($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getTelemetryState") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getTelemetryState($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("setTelemetryEnabled") { (enabled: Bool) -> String in
      let eng = try self.requireEngine()
      if !enabled {
        self.metricKitSubscriber.setTelemetryEnabled(false)
        return try callGoString { eng.setTelemetryEnabled(false, error: $0) }
      }
      let result = try callGoString { eng.setTelemetryEnabled(true, error: $0) }
      self.metricKitSubscriber.setTelemetryEnabled(true)
      return result
    }.runOnQueue(engineQueue)

    AsyncFunction("exportRecentDiagnosticLogs") { () -> String in
      try self.requireEngine().exportRecentDiagnosticLogs()
    }.runOnQueue(engineQueue)

    AsyncFunction("recordException") { (payloadJSON: String) in
      let eng = try self.requireEngine()
      do {
        try eng.recordException(payloadJSON)
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("getDiagnosticLogLevelState") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getDiagnosticLogLevelState($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("setLocalLogLevelOverride") { (level: String, durationSeconds: Int, reset: Bool) -> String in
      let eng = try self.requireEngine()
      return try callGoString {
        eng.setLocalLogLevelOverride(level, durationSeconds: durationSeconds, reset: reset, error: $0)
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("exportDiagnosticArchive") { (action: String, promise: Promise) in
      self.engineQueue.async {
        var stageDirURL: URL?
        do {
          guard !self.outgoingShareActive else {
            throw UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"share already active\"}")
          }
          let eng = try self.requireEngine()
          let bundle = Bundle.main
          let osVersion: String = DispatchQueue.main.sync { UIDevice.current.systemVersion }
          let meta: [String: String] = [
            "app_version": (bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "",
            "app_build": (bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String) ?? "",
            "bundle_id": bundle.bundleIdentifier ?? "",
            "platform": "ios",
            "os_version": osVersion,
          ]
          let metaData = try JSONSerialization.data(withJSONObject: meta)
          let metaJSON = String(data: metaData, encoding: .utf8) ?? "{}"
          let archiveJSON = try callGoString { eng.exportDiagnosticArchive(metaJSON, error: $0) }
          guard let data = archiveJSON.data(using: .utf8),
                let payload = try JSONSerialization.jsonObject(with: data) as? [String: Any],
                let dirPath = payload["directory"] as? String,
                let filePath = payload["path"] as? String,
                let fileName = payload["file_name"] as? String else {
            throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid diagnostic archive payload\"}")
          }
          let dirURL = URL(fileURLWithPath: dirPath, isDirectory: true)
          let fileURL = URL(fileURLWithPath: filePath)
          stageDirURL = dirURL
          let sizeBytes = (payload["size_bytes"] as? NSNumber)?.int64Value ?? 0
          let logFileCount = (payload["log_file_count"] as? NSNumber)?.intValue ?? 0
          let warnings = (payload["warnings"] as? [String]) ?? []

          let buildResult: (Bool) -> String = { saved in
            let response: [String: Any] = [
              "saved": saved,
              "file_name": fileName,
              "size_bytes": sizeBytes,
              "log_file_count": logFileCount,
              "warnings": warnings,
            ]
            guard let encoded = try? JSONSerialization.data(withJSONObject: response),
                  let text = String(data: encoded, encoding: .utf8) else {
              return "{\"saved\":\(saved ? "true" : "false"),\"file_name\":\"\",\"size_bytes\":0,\"log_file_count\":0,\"warnings\":[]}"
            }
            return text
          }

          let cleanup = { try? FileManager.default.removeItem(at: dirURL) }
          if action != "save" {
            self.presentShare(files: [fileURL]) { completed, error in
              cleanup()
              if let error { promise.reject(UnicModuleException(formatGoError(error))) }
              else { promise.resolve(buildResult(completed)) }
            }
            return
          }
          DispatchQueue.main.async {
            guard let presenter = self.presenter() else {
              cleanup()
              promise.reject(UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"no available presenter\"}"))
              return
            }
            guard self.activePickerCoordinator == nil else {
              cleanup()
              promise.reject(UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"document picker already active\"}"))
              return
            }
            let picker = UIDocumentPickerViewController(forExporting: [fileURL], asCopy: true)
            let coordinator = DocumentPickerCoordinator { [weak self] urls in
              self?.activePickerCoordinator = nil
              cleanup()
              promise.resolve(buildResult(urls != nil))
            }
            self.activePickerCoordinator = coordinator
            picker.delegate = coordinator
            presenter.present(picker, animated: true)
          }
        } catch {
          if let dirURL = stageDirURL {
            try? FileManager.default.removeItem(at: dirURL)
          }
          promise.reject((error as? UnicModuleException) ?? UnicModuleException(formatGoError(error)))
        }
      }
    }

    AsyncFunction("getCapabilities") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getCapabilities($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("updateSettings") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.updateSettings(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getCloudStatus") { (promise: Promise) in
      let eng = try self.requireEngine()
      DispatchQueue.global(qos: .utility).async {
        do {
          promise.resolve(try callGoString { eng.getCloudStatus($0) })
        } catch {
          promise.reject(error)
        }
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("getCloudRelayUsage") { (promise: Promise) in
      let eng = try self.requireEngine()
      DispatchQueue.global(qos: .utility).async {
        do {
          promise.resolve(try callGoString { eng.getCloudRelayUsage($0) })
        } catch {
          promise.reject(error)
        }
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("finishCloudLogin") { [self] (reqJSON: String, promise: Promise) throws in
      guard self.pendingCloudLogin == nil else {
        throw UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"cloud sign-in is already waiting for the app to return to the foreground\"}")
      }
      if !self.isForeground && self.engineShouldResumeOnForeground {
        // The browser callback can arrive before the foreground lifecycle event.
        let deadline = DispatchTime.now() + Self.cloudLoginForegroundWaitSeconds
        let timeout = DispatchWorkItem { [weak self] in
          self?.settlePendingCloudLogin(.failure(UnicModuleException(Self.cloudLoginForegroundTimeoutError)))
        }
        self.pendingCloudLogin = PendingCloudLogin(request: reqJSON, promise: promise, deadline: deadline, timeout: timeout)
        self.engineQueue.asyncAfter(deadline: deadline, execute: timeout)
        return
      }
      let eng = try self.requireEngine()
      try self.finishCloudLogin(reqJSON, using: eng, promise: promise)
    }.runOnQueue(engineQueue)

    AsyncFunction("ensureCloudRelay") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.ensureCloudRelay($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("refreshRelay") { () in
      try self.requireEngine().refreshRelay()
    }.runOnQueue(engineQueue)

    AsyncFunction("logoutCloud") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.logoutCloud($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("deleteCloudAccount") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.deleteCloudAccount($0) }
    }.runOnQueue(engineQueue)

    // ---- History & Content ----

    AsyncFunction("getFileCacheState") { () -> String in
      let eng = try self.requireEngine()
      let json = try callGoString { eng.getStorageUsage($0) }
      return try self.appStorageUsage(json)
    }.runOnQueue(engineQueue)

    AsyncFunction("setAutomaticCapture") { (enabled: Bool) in
      self.automaticCapture = enabled
    }.runOnQueue(engineQueue)

    AsyncFunction("clearHistoryPreviews") { () in
      try self.requireEngine().clearHistoryPreviews()
    }.runOnQueue(engineQueue)

    AsyncFunction("reconcileHistoryPreviews") { () in
      try self.requireEngine().reconcileHistoryPreviews()
    }.runOnQueue(engineQueue)

    AsyncFunction("historyFileMetadata") { (historyID: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.historyFileMetadata(historyID, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("listHistoryFolder") { (id: String, limit: Int) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listHistoryFolder(id, limit: limit, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("copyPairingTicket") { (text: String, expiresAtMs: Double) throws -> Void in
      try self.copyLocalClipboardText(text, expires: Date(timeIntervalSince1970: expiresAtMs / 1000))
    }.runOnQueue(engineQueue)

    AsyncFunction("copyPlainText") { (text: String) throws -> Void in
      try self.copyLocalClipboardText(text)
    }.runOnQueue(engineQueue)

    AsyncFunction("pickAndCommitImage") { (camera: Bool, promise: Promise) in
      DispatchQueue.main.async {
        if camera && AVCaptureDevice.authorizationStatus(for: .video) != .authorized {
          AVCaptureDevice.requestAccess(for: .video) { granted in
            DispatchQueue.main.async {
              if granted {
                self.presentImagePicker(camera: true, promise: promise)
              } else {
                promise.reject(UnicModuleException("[unic:permission_denied] {\"code\":\"permission_denied\",\"message\":\"camera access denied\"}"))
              }
            }
          }
        } else {
          self.presentImagePicker(camera: camera, promise: promise)
        }
      }
    }

    AsyncFunction("scanQRCode") { (cancelLabel: String, hint: String, promise: Promise) in
      Task { @MainActor in
        guard self.activeQRScanner == nil else {
          promise.reject(UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"QR scanner already active\"}"))
          return
        }
        let scanner = PairingQRScanner(
          cancelLabel: cancelLabel,
          hint: hint,
          promise: promise,
          onFinish: { [weak self] in
            self?.activeQRScanner = nil
          }
        )
        self.activeQRScanner = scanner
        scanner.start()
      }
    }

    AsyncFunction("exportHistoryMedia") { (id: String, action: String, promise: Promise) in
      self.engineQueue.async {
        do {
          let (_, files, cleanup) = try self.stageExport(id, save: true)
          if action == "photos" {
            let resourceTypes = files.compactMap { self.photoResourceType(for: $0) }
            guard resourceTypes.count == files.count else {
              cleanup()
              throw UnicModuleException("[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"only photos and videos can be saved to Photos\"}")
            }
            PHPhotoLibrary.requestAuthorization(for: .addOnly) { status in
              guard status == .authorized || status == .limited else {
                cleanup()
                promise.reject(UnicModuleException("[unic:permission_denied] {\"code\":\"permission_denied\",\"message\":\"photo access denied\"}"))
                return
              }
              PHPhotoLibrary.shared().performChanges {
                for (file, resourceType) in zip(files, resourceTypes) {
                  let request = PHAssetCreationRequest.forAsset()
                  request.addResource(with: resourceType, fileURL: file.url, options: nil)
                }
              } completionHandler: { success, error in
                cleanup()
                if success { promise.resolve(true) }
                else { promise.reject(UnicModuleException(error.map(formatGoError) ?? "[unic:internal] {}")) }
              }
            }
          } else {
            DispatchQueue.main.async {
              guard let presenter = self.presenter(), self.activePickerCoordinator == nil else {
                cleanup()
                promise.reject(UnicModuleException("[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"no available presenter\"}"))
                return
              }
              let picker = UIDocumentPickerViewController(forExporting: files.map(\.url), asCopy: true)
              let coordinator = DocumentPickerCoordinator { [weak self] urls in
                self?.activePickerCoordinator = nil
                cleanup()
                promise.resolve(urls != nil)
              }
              self.activePickerCoordinator = coordinator
              picker.delegate = coordinator
              presenter.present(picker, animated: true)
            }
          }
        } catch let err as UnicModuleException {
          promise.reject(err)
        } catch {
          promise.reject(UnicModuleException(formatGoError(error)))
        }
      }
    }

    AsyncFunction("shareHistoryMedia") { (idsJSON: String, text: String?, promise: Promise) in
      self.engineQueue.async {
        var directories: [URL] = []
        do {
          let ids = try JSONDecoder().decode([String].self, from: Data(idsJSON.utf8))
          var files: [URL] = []
          for id in ids {
            let (dir, parts, _) = try self.stageExport(id)
            directories.append(dir)
            files.append(contentsOf: parts.map(\.url))
          }
          self.presentShare(files: files, text: text) { _, error in
            for dir in directories { try? FileManager.default.removeItem(at: dir) }
            if let error { promise.reject(UnicModuleException(formatGoError(error))) }
            else { promise.resolve(nil) }
          }
        } catch {
          for dir in directories { try? FileManager.default.removeItem(at: dir) }
          promise.reject((error as? UnicModuleException) ?? UnicModuleException(formatGoError(error)))
        }
      }
    }

    AsyncFunction("listHistory") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listHistory(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getHistoryItem") { (historyID: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getHistoryItem(historyID, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("readHistoryTextPreview") { (historyID: String, maxBytes: Int) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.readHistoryTextPreview(historyID, maxBytes: maxBytes, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("readHistoryFullText") { (historyID: String, maxBytes: Int) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.readHistoryFullText(historyID, maxBytes: maxBytes, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("exportHistoryImagePreview") { (historyID: String) -> String in
      let eng = try self.requireEngine()
      let json = try callGoString { eng.exportHistoryImagePreview(withEncoder: historyID, encoder: HEIFPreviewEncoder(), error: $0) }
      var payload = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [String: Any] ?? [:]
      if let path = payload.removeValue(forKey: "path") as? String {
        payload["uri"] = URL(fileURLWithPath: path).absoluteString
      }
      let out = try JSONSerialization.data(withJSONObject: payload)
      return String(data: out, encoding: .utf8) ?? "{}"
    }.runOnQueue(engineQueue)

    AsyncFunction("updateHistoryItem") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.updateHistoryItem(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("deleteHistoryItem") { (historyID: String, expectedRevision: String) in
      do {
        try self.requireEngine().deleteHistoryItem(historyID, expectedRevision: expectedRevision)
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("listHistoryTags") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listHistoryTags($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("searchHistory") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.searchHistory(nil, reqJSON: reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("countHistorySearches") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.countHistorySearches(nil, reqJSON: reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    // Session cancellation must run while a submission is waiting on engineQueue.
    AsyncFunction("beginSendSession") { () -> String in
      try self.beginSendSession()
    }

    AsyncFunction("cancelSendSession") { (sessionID: String) in
      self.cancelSendSession(sessionID)
    }

    AsyncFunction("commitText") { (text: String, deviceIdsJson: String?, sessionID: String?) -> String in
      let token = try self.sendSessionToken(sessionID)
      let eng = try self.requireEngine()
      let handleJSON = try callGoString { eng.importText(text, html: "", obsKey: "", error: $0) }
      guard let hData = handleJSON.data(using: .utf8),
            let hObj = try JSONSerialization.jsonObject(with: hData) as? [String: Any],
            let leaseID = hObj["lease_id"] as? String else {
        throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"invalid content handle\"}")
      }
      defer { try? eng.releaseContent(leaseID) }
      var commitReq: [String: Any] = [
        "request_id": "mobile-text-\(UUID().uuidString)",
        "lease_id": leaseID,
      ]
      if token != nil { commitReq["cancel_on_context"] = true }
      if let deviceIdsJson = deviceIdsJson,
         let dData = deviceIdsJson.data(using: .utf8),
         let ids = try? JSONSerialization.jsonObject(with: dData) as? [String],
         !ids.isEmpty {
        commitReq["device_ids"] = ids
      }
      let reqData = try JSONSerialization.data(withJSONObject: commitReq)
      let reqJSON = String(data: reqData, encoding: .utf8) ?? "{}"
      return self.trackSendSubmission(try callGoString { eng.commitContent(token, reqJSON: reqJSON, error: $0) })
    }.runOnQueue(engineQueue)

    AsyncFunction("pickAndCommitFile") { (deviceIdsJson: String?, sessionID: String?, promise: Promise) in
      _ = try self.sendSessionToken(sessionID)
      self.presentDocumentPicker(types: [.item]) { [weak self] urls in
        guard let self, let pickedURL = urls?.first else {
          promise.resolve("{\"cancelled\":true}")
          return
        }
        self.commitPickedFile(pickedURL, deviceIdsJson: deviceIdsJson, sendSessionID: sessionID, promise: promise)
      }
    }

    AsyncFunction("resendHistoryItem") { (reqJSON: String, sessionID: String?) -> String in
      let token = try self.sendSessionToken(sessionID)
      let eng = try self.requireEngine()
      guard let token else {
        return self.trackSendSubmission(try callGoString { eng.resendHistoryItem(nil, reqJSON: reqJSON, error: $0) })
      }
      guard var request = try? JSONSerialization.jsonObject(with: Data(reqJSON.utf8)) as? [String: Any] else {
        throw UnicModuleException(#"[unic:invalid_argument] {"code":"invalid_argument","message":"invalid resend history request"}"#)
      }
      request["cancel_on_context"] = true
      let data = try JSONSerialization.data(withJSONObject: request)
      let result = try callGoString { eng.resendHistoryItem(token, reqJSON: String(decoding: data, as: UTF8.self), error: $0) }
      return self.trackSendSubmission(result)
    }.runOnQueue(engineQueue)

    AsyncFunction("externalAccess") { (command: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.externalAccess(command, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("listReceived") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listReceived($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("dismissReceived") { (receiptID: String) in
      do {
        try self.requireEngine().dismissReceived(receiptID)
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("applyReceivedToClipboard") { (receiptID: String, automatic: Bool?) -> String in
      try self.applyReceivedToClipboard(receiptID, automatic: automatic)
    }.runOnQueue(engineQueue)

    AsyncFunction("applyHistoryToClipboard") { (historyID: String) -> String in
      try self.applyHistoryToClipboard(historyID)
    }.runOnQueue(engineQueue)

    AsyncFunction("readSystemClipboardAndCommit") { (explicit: Bool?, expectedChangeCount: Int?, sessionID: String?) -> String in
      let eng = try self.requireEngine()
      return try self.observeCurrentPasteboardChange(
        eng, explicit: explicit ?? true, expectedChangeCount: expectedChangeCount, sendSessionID: sessionID,
      )
    }.runOnQueue(engineQueue)

    AsyncFunction("requestClipboardPastePermission") { () in
      let pb = UIPasteboard.general
      if pb.hasStrings {
        _ = pb.string
      } else if pb.hasImages {
        _ = pb.image
      }
    }.runOnQueue(.main)

    AsyncFunction("probeSystemClipboard") { () in
      self.initialClipboardProbeReady = true
      self.probePasteboardIfNeededLocked(consumeShortcutRequest: true)
    }.runOnQueue(engineQueue)

    // ---- Actions ----

    AsyncFunction("listActions") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listActions($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("runAction") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.runAction(nil, reqJSON: reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    // ---- Pairing & Devices ----

    AsyncFunction("createPairingCode") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.createPairingCode(nil, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getPairingCode") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.getPairingCode($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("cancelPairingCode") { () in
      do {
        try self.requireEngine().cancelPairingCode()
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("exportPairingTicket") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.exportPairingTicket(nil, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("joinByCode") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.join(byCode: nil, reqJSON: reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("joinByTicket") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.join(byTicket: nil, reqJSON: reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("getOperation") { (opID: String) -> String in
      let index = self.trackedSends.firstIndex { $0.id == opID }
      if self.isForeground, let index, let result = self.trackedSends[index].result {
        return result
      }
      let eng = try self.requireEngine()
      let json = try callGoString { eng.getOperation(opID, error: $0) }
      if let index, let send = try? self.sendDecoder.decode(BackgroundSend.self, from: Data(json.utf8)),
         send.finished {
        self.trackedSends.remove(at: index)
      }
      return json
    }.runOnQueue(engineQueue)

    AsyncFunction("listOperations") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listOperations($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("discardReceive") { (opID: String) in
      do {
        try self.requireEngine().discardReceive(opID)
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("updateSendLiveActivity") { (payloadJSON: String) -> Bool in
      guard self.isForeground, self.engine != nil else { return false }
      return SendLiveActivityBridge.update(payloadJSON: payloadJSON)
    }.runOnQueue(engineQueue)

    AsyncFunction("endSendLiveActivity") { () -> Bool in
      guard self.isForeground else { return false }
      return SendLiveActivityBridge.end()
    }.runOnQueue(engineQueue)

    AsyncFunction("listDevices") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listDevices($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("nearby") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.nearby(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("approveDevice") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.approveDevice(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("renameDevice") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.renameDevice(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("setBindingSync") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.setBindingSync(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("unpairDevice") { (deviceID: String, expectedRevision: Int64) in
      do {
        try self.requireEngine().unpairDevice(deviceID, expectedRevision: expectedRevision)
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    AsyncFunction("listCandidates") { () -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.listCandidates($0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("pairCandidate") { (reqJSON: String) -> String in
      let eng = try self.requireEngine()
      return try callGoString { eng.pairCandidate(reqJSON, error: $0) }
    }.runOnQueue(engineQueue)

    AsyncFunction("ignoreCandidate") { (deviceID: String, ignored: Bool) in
      do {
        try self.requireEngine().ignoreCandidate(deviceID, ignored: ignored)
      } catch let err as UnicModuleException {
        throw err
      } catch {
        throw UnicModuleException(formatGoError(error))
      }
    }.runOnQueue(engineQueue)

    View(UnicNativeMenuView.self) {
      Events("onPressSearch", "onSelectItem")

      Prop("items") { (view: UnicNativeMenuView, items: [[String: Any]]) in
        view.setItems(items)
      }

      Prop("isDark") { (view: UnicNativeMenuView, isDark: Bool) in
        view.setIsDark(isDark)
      }

      Prop("searchAccessibilityLabel") { (view: UnicNativeMenuView, label: String?) in
        view.setSearchAccessibilityLabel(label)
      }

      Prop("searchTestID") { (view: UnicNativeMenuView, testID: String?) in
        view.setSearchTestID(testID)
      }

      Prop("menuAccessibilityLabel") { (view: UnicNativeMenuView, label: String?) in
        view.setMenuAccessibilityLabel(label)
      }

      Prop("menuTestID") { (view: UnicNativeMenuView, testID: String?) in
        view.setMenuTestID(testID)
      }

      Prop("badgeColorHex") { (view: UnicNativeMenuView, hex: String?) in
        view.setBadgeColorHex(hex)
      }
    }
  }
}
