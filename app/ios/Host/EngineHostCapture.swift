import UIKit
import UnicCore

extension EngineHost {
  func hostCapabilities(foreground: Bool) -> [String: Any] {
    let observe = clipboardReadAvailable ? "available" : "permission_required"
    return [
      "foreground": foreground,
      "auto_lan_review_v1": foreground,
      "read_formats": IOSClipboardFormats.read,
      "write_formats": IOSClipboardFormats.write,
      "read_files": true,
      "write_files": true,
      "observe": foreground ? observe : "unavailable",
      "apply": foreground ? "available" : "unavailable"
    ]
  }

  func updateHostCapabilities(_ eng: MobileEngine, foreground: Bool) {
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
    expectedChangeCount: Int?
  ) throws -> String {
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
    let capture = DispatchQueue.main.sync {
      () -> (snapshot: IOSClipboard.Snapshot, encodedImage: IOSClipboard.EncodedImage?)? in
      let board = UIPasteboard.general
      return IOSClipboard.readForUpload(board, expected: version)
    }
    guard let capture else {
      return stale
    }
    let snapshot = capture.snapshot
    self.lastProbedPasteboardMetadata = snapshot.metadata

    updateReadAccess(snapshot, encoded: capture.encodedImage != nil, engine: eng)
    let localOnly = !explicit && (handling == .unconfirmed || self.unconfirmedClipboardWrite?.includes(version) == true)
    return try self.observePasteboardSnapshot(
      eng, snapshot: snapshot, explicit: explicit, localOnly: localOnly,
      encodedImage: capture.encodedImage
    )
  }

  private func updateReadAccess(_ snapshot: IOSClipboard.Snapshot, encoded: Bool, engine eng: MobileEngine) {
    if snapshot.version.writeID == nil {
      if snapshot.content != nil || encoded {
        updateClipboardReadAvailability(true, in: eng)
      } else if snapshot.hasSupportedType &&
                  (snapshot.captureFailure == nil || snapshot.captureFailure == "unavailable") {
        updateClipboardReadAvailability(false, in: eng)
      }
    }
  }

  private func stageEncodedClipboardImage(
    _ encoded: IOSClipboard.EncodedImage, in eng: MobileEngine, copyID: String
  ) throws -> String? {
    let size = Int64(encoded.data.count)
    let files = FileManager.default
    let directory = files.temporaryDirectory.appendingPathComponent(
      "unic-clipboard-\(UUID().uuidString)", isDirectory: true)
    let unavailable =
      "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"clipboard image file could not be staged\"}"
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
    encodedImage: IOSClipboard.EncodedImage? = nil
  ) throws -> String {
    let version = snapshot.version
    let leaseID: String?
    do {

      try validateCaptureFailure(snapshot.captureFailure)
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
      throw UnicModuleException(
        "[unic:invalid_argument] {\"code\":\"invalid_argument\",\"message\":\"invalid clipboard image\"}")
    } catch IOSClipboard.UploadImageError.sizeLimit {
      throw UnicModuleException(
        "[unic:limit_exceeded] {\"code\":\"limit_exceeded\",\"message\":\"clipboard image exceeds the size limit\"}"
      )
    }
    return try commitObservation(eng, version: version, leaseID: leaseID, explicit: explicit, localOnly: localOnly)
  }

  private func validateCaptureFailure(_ failure: String?) throws {
    if let code = failure {
      switch code {
      case "limit_exceeded": throw IOSClipboard.UploadImageError.sizeLimit
      case "unsupported":
        throw UnicModuleException(
          "[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"unsupported clipboard image\"}")
      default: throw IOSClipboard.UploadImageError.invalidImage
      }
    }
  }

  private func commitObservation(
    _ eng: MobileEngine, version: IOSClipboard.Version, leaseID: String?, explicit: Bool, localOnly: Bool
  ) throws -> String {
    defer { if let leaseID { try? eng.releaseContent(leaseID) } }
    if !explicit && self.isShareSessionActiveLocked() {
      return #"{"skipped":true,"reason":"share_session"}"#
    }
    let result: String
    if explicit, let leaseID {
      let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
      guard current == version else { return #"{"skipped":true,"reason":"stale"}"# }
      let request: [String: Any] = ["request_id": "mobile-clipboard-\(UUID().uuidString)", "lease_id": leaseID]
      let data = try JSONSerialization.data(withJSONObject: request)
      result = try callGoString {
        eng.commitContent(nil, reqJSON: String(bytes: data, encoding: .utf8) ?? "", error: $0)
      }
    } else {
      result = try self.clipboardObservation.observe(eng, leaseID: leaseID, version: version, localOnly: localOnly)
    }
    self.unconfirmedClipboardWrite = nil
    self.lastObservedPasteboardVersion = version
    self.localClipboardChanged = true
    self.keyboardBridge.recordPasteboardState(version, handling: .captured)
    return trackSendSubmission(result)
  }

  func retainUnconfirmedClipboardWrite(_ eng: MobileEngine, readback: IOSClipboard.Snapshot?) {
    let candidate = readback ?? DispatchQueue.main.sync { IOSClipboard.read(UIPasteboard.general) }
    self.unconfirmedClipboardWrite = IOSClipboard.UnconfirmedWrite(version: candidate?.version)
    guard let snapshot = candidate else { return }
    self.keyboardBridge.recordPasteboardState(snapshot.version, handling: .unconfirmed)
    _ = try? self.observePasteboardSnapshot(eng, snapshot: snapshot, explicit: false, localOnly: true)
  }

  func externalClipboard(_ eng: MobileEngine, _ request: MobileClipboardRequest) throws -> Bool {
    if request.lease().isEmpty {

      return try readExternalClipboard(request)
    }
    guard let data = request.payload() else { return false }
    let content: IOSClipboard.Content
    if request.format() == "image/png" {
      guard let image = IOSClipboard.Content.receivedImage(data, mime: "image/png") else { return false }
      content = image
    } else {
      // Keep the clipboard's replacement-character behavior for malformed UTF-8.
      let text =
        String(bytes: data, encoding: .utf8)
        ?? String(unsafeUninitializedCapacity: data.count) { data.copyBytes(to: $0) }
      content = .text(text)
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

  private func readExternalClipboard(_ request: MobileClipboardRequest) throws -> Bool {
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
    case .image(let image):
      request.complete(version, text: "", html: "", png: try IOSClipboard.renderUploadPNG(image))
    case nil:
      guard !snapshot.hasSupportedType else { return false }
      request.complete(version, text: "", html: "", png: nil)
    }
    return true
  }

  func probeClipboard() {
    engineQueue.async { self.probePasteboardIfNeededLocked() }
  }

  func enableProbe(_ enabled: Bool) async throws {
    try await withEngine { _ in
      self.automaticCapture = enabled
      self.initialClipboardProbeReady = true
      self.probePasteboardIfNeededLocked(consumeShortcutRequest: true)
    }
  }

  func capture(expected: Int?, automatic: Bool) async throws {
    try await withEngine { engine in
      guard !automatic || self.automaticCapture else { return }
      let item = try self.observeCurrentPasteboardChange(engine, explicit: !automatic,
        expectedChangeCount: expected)
      if try object(item)["skipped"] as? Bool == true { throw NativeFailure.clipboard }
    }
  }
}
