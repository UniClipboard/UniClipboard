import UIKit
import UnicCore

extension KeyboardEngineSession {
  // MARK: - System Clipboard Auto-Capture & Pre-Connect Flush

  func captureSystemClipboardIfNeeded() {
    guard let gen = activeGeneration, let eng = self.engine else { return }
    let snapshot = DispatchQueue.main.sync { () -> IOSClipboard.Snapshot? in
      guard self.isVisible(gen) else { return nil }
      let board = UIPasteboard.general
      guard let version = IOSClipboard.version(of: board),
            version != self.lastClipboardVersion,
            version != self.lastFailedClipboardVersion else { return nil }
      let handling = self.store.pasteboardHandling(for: version)
      guard handling != .applied, handling != .captured else { return nil }
      return IOSClipboard.read(board, expected: version, maxImageBytes: Int64(Self.maxCaptureImageBytes))
    }
    guard let snapshot, isVisible(gen) else { return }
    let localOnly = unconfirmedClipboardWrite?.includes(snapshot.version) == true ||
      store.pasteboardHandling(for: snapshot.version) == .unconfirmed
    captureClipboardSnapshot(eng, snapshot: snapshot, localOnly: localOnly)
  }

  private func captureClipboardSnapshot(_ eng: MobileEngine, snapshot: IOSClipboard.Snapshot, localOnly: Bool) {
    let leaseID: String?
    var title = ""
    do {
      if let failure = snapshot.captureFailure {
        recordFailure(failure, version: snapshot.version)
        return
      }
      if let encoded = snapshot.encodedImage {
        guard encoded.data.count <= Self.maxCaptureImageBytes else {
          emitToast(strings.toastImageTooLarge)
          lastFailedClipboardVersion = snapshot.version
          return
        }
        title = strings.sendClipImageTitle
        guard let stagedLease = try IOSClipboard.stageEncoded(encoded, in: eng, copyID: snapshot.version.copyID) else {
          return
        }
        leaseID = stagedLease
      } else if let content = snapshot.content {
        guard let lease = try stageContent(content, in: eng, version: snapshot.version, title: &title) else { return }
        leaseID = lease
      } else if snapshot.isEmpty {
        leaseID = nil
      } else {
        return
      }
      defer { if let leaseID { try? eng.releaseContent(leaseID) } }
      let observation = try clipboardObservation.observe(
        eng, leaseID: leaseID, version: snapshot.version, localOnly: localOnly)
      lastClipboardVersion = snapshot.version
      unconfirmedClipboardWrite = nil
      store.recordPasteboardState(snapshot.version, handling: .captured)

      if !localOnly { try trackObservation(observation, title: title) }

      refreshHistoryLocked(eng)
      refreshPeersAndFlush()
    } catch {
      // A failed version does not advance the observation baseline or spin on
      // every keyboard wake. A new clipboard version can be captured.
      lastFailedClipboardVersion = snapshot.version
    }
  }

  private func trackObservation(_ observation: String, title: String) throws {
    if let result = try JSONSerialization.jsonObject(with: Data(observation.utf8)) as? [String: Any],
       let historyID = result["history_id"] as? String, !historyID.isEmpty,
       let disposition = result["disposition"] as? String,
       disposition == "no_targets" || disposition == "submitted" {
      let operationID = result["operation_id"] as? String
      startActiveSendBatchLocked(
        historyID: historyID,
        clipTitle: title,
        initialOperationID: operationID.flatMap { $0.isEmpty ? nil : $0 }
      )
    }
  }

  private func recordFailure(_ code: String, version: IOSClipboard.Version) {
    if code == "limit_exceeded" { emitToast(strings.toastImageTooLarge) }
    lastFailedClipboardVersion = version
  }

  private func stageContent(
    _ content: IOSClipboard.Content, in eng: MobileEngine, version: IOSClipboard.Version, title: inout String
  ) throws -> String? {
    let staged: IOSClipboard.Content
    switch content {
    case .text(let text):
      let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
      guard !trimmed.isEmpty else { return nil }
      title = String(
        trimmed.replacingOccurrences(of: "\n", with: " ").replacingOccurrences(of: "\r", with: " ").prefix(28))
      staged = content
    case .image(let image):
      guard let png = encodeBoundedPNG(from: image) else {
        emitToast(strings.toastImageTooLarge)
        lastFailedClipboardVersion = version
        return nil
      }
      title = strings.sendClipImageTitle
      staged = .png(png)
    case .png(let data):
      guard data.count <= Self.maxCaptureImageBytes else {
        emitToast(strings.toastImageTooLarge)
        lastFailedClipboardVersion = version
        return nil
      }
      staged = content
      title = strings.sendClipImageTitle
    }
    return try IOSClipboard.stage(
      staged, in: eng, copyID: version.copyID, maxTextBytes: Self.maxTextBytes)
  }

  func retainUnconfirmedClipboardWrite(_ snapshot: IOSClipboard.Snapshot?) {
    queue.async { [weak self] in
      self?.retainUnconfirmedClipboardWriteLocked(snapshot)
    }
  }

  func retainUnconfirmedClipboardWriteLocked(_ readback: IOSClipboard.Snapshot?) {
    let candidate = readback ?? DispatchQueue.main.sync { IOSClipboard.read(UIPasteboard.general) }
    unconfirmedClipboardWrite = IOSClipboard.UnconfirmedWrite(version: candidate?.version)
    guard let snapshot = candidate else { return }
    store.recordPasteboardState(snapshot.version, handling: .unconfirmed)
    if let eng = engine {
      captureClipboardSnapshot(eng, snapshot: snapshot, localOnly: true)
    }
  }

  private func encodeBoundedPNG(from image: UIImage) -> Data? {
    let pixelW = image.size.width * image.scale
    let pixelH = image.size.height * image.scale
    guard pixelW > 0, pixelH > 0 else { return nil }

    let maxDim = max(pixelW, pixelH)
    let candidateCaps: [CGFloat] = [Self.maxCaptureImagePixel, 1280, 960]
    for cap in candidateCaps {
      let scale = min(1.0, cap / maxDim)
      let size = CGSize(width: max(1, (pixelW * scale).rounded()), height: max(1, (pixelH * scale).rounded()))
      let format = UIGraphicsImageRendererFormat()
      format.scale = 1
      let data = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in
        image.draw(in: CGRect(origin: .zero, size: size))
      }
      if !data.isEmpty && data.count <= Self.maxCaptureImageBytes {
        return data
      }
    }
    return nil
  }
}
