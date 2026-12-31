import UIKit
import UnicCore

extension KeyboardEngineSession {
  func handleIncomingReceivedLocked() {
    guard let eng = self.engine, let cacheDir = store.sharedEngineCacheDir else { return }
    var err: NSError?
    let raw = eng.listReceived(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return }

    for entry in list.reversed() {
      guard engine === eng else { return }
      if entry["auto_apply_superseded"] as? Bool == true { continue }
      guard let rid = entry["receipt_id"] as? String, !seenReceiptIDs.contains(rid) else { continue }
      seenReceiptIDs.insert(rid)
      guard let content = entry["content"] as? [String: Any],
            let parts = content["parts"] as? [[String: Any]],
            let expectedVersion = knownClipboardVersion() else { continue }

      do {
        try clipboardObservation.begin(eng)
        let begin: [String: Any] = [
          "receipt_id": rid,
          "expected_epoch": clipboardObservation.epoch,
          "expected_sequence": String(clipboardObservation.sequence),
          "automatic": true
        ]
        let beginData = try JSONSerialization.data(withJSONObject: begin)
        var beginError: NSError?
        let ticketJSON = eng.beginApply(String(bytes: beginData, encoding: .utf8) ?? "", error: &beginError)
        guard beginError == nil, let data = ticketJSON.data(using: .utf8),
              let ticket = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let token = ticket["token"] as? String, let leaseID = ticket["lease_id"] as? String else { continue }

        let pending = ApplyTicket(token: token, leaseID: leaseID)
        if let appliedImage = applyReceived(
          eng, ticket: pending, parts: parts, cacheDir: cacheDir, expectedVersion: expectedVersion) {
          let name = (entry["peer_id"] as? String) ?? (entry["device_id"] as? String) ?? ""
          let sender = name.isEmpty ? strings.remoteDeviceFallback : deviceNames[name] ?? String(name.prefix(8))
          emitToast(strings.toastReceivedAndCopied(from: sender, isImage: appliedImage))
        }
      } catch {
        // The receipt remains visible in history if observation cannot start.
      }
    }
  }

  private func knownClipboardVersion() -> IOSClipboard.Version? {
    return DispatchQueue.main.sync {
      let board = UIPasteboard.general
      guard let version = IOSClipboard.version(of: board),
            unconfirmedClipboardWrite?.includes(version) != true else { return nil }
      let handling = store.pasteboardHandling(for: version)
      guard handling != .unconfirmed,
        board.numberOfItems == 0 || version == lastClipboardVersion || handling == .captured || handling == .applied
      else {
        return nil
      }
      return version
    }
  }

  private func receivedClipboardContent(_ eng: MobileEngine, leaseID: String, parts: [[String: Any]], cacheDir: URL)
    throws -> IOSClipboard.Content? {
    let image = parts.first(where: {
      ($0["kind"] as? String) == "representation" && (($0["mime"] as? String)?.hasPrefix("image/") == true)
    }) ?? (parts.count == 1 ? parts.first(where: {
      ($0["kind"] as? String) == "file" && (($0["mime"] as? String)?.hasPrefix("image/") == true)
    }) : nil)

    if let image {
      guard let partID = image["id"] as? String else { return nil }
      guard image["mime"] as? String == "image/png" else { return nil }
      guard let size = image["size"] as? NSNumber, size.int64Value <= Int64(Self.maxReceiveImageBytes) else {
        return nil
      }
      let dest = cacheDir.appendingPathComponent("kb-recv-\(UUID().uuidString).img")
      defer { try? FileManager.default.removeItem(at: dest) }
      var written: Int64 = 0
      try eng.exportPart(toFile: leaseID, partID: partID, destPath: dest.path, ret0_: &written)
      guard written <= Int64(Self.maxReceiveImageBytes) else { return nil }
      return IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
    }
    guard let text = parts.first(where: {
        ($0["kind"] as? String) == "representation"
          && (($0["mime"] as? String) == "text/plain" || ($0["mime"] as? String) == "text/html")
    }), let partID = text["id"] as? String else { return nil }
    var error: NSError?
    let textJSON = eng.readLeasedText(leaseID, partID: partID, maxBytes: Self.maxTextBytes, error: &error)
    if let error { throw error }
    guard let data = textJSON.data(using: .utf8),
          let result = try JSONSerialization.jsonObject(with: data) as? [String: Any],
          let text = result["text"] as? String, !text.isEmpty else { return nil }
    return .text(text)
  }

  private struct ApplyTicket {
    let token: String
    let leaseID: String
  }

  private func applyReceived(
    _ eng: MobileEngine, ticket: ApplyTicket, parts: [[String: Any]], cacheDir: URL,
    expectedVersion: IOSClipboard.Version
  ) -> Bool? {
    let token = ticket.token
    let leaseID = ticket.leaseID
    defer { try? eng.releaseContent(leaseID) }
    guard let gen = activeGeneration, isVisible(gen) else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      return nil
    }
    do {
      guard let content = try receivedClipboardContent(eng, leaseID: leaseID, parts: parts, cacheDir: cacheDir) else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        return nil
      }
      let result = DispatchQueue.main.sync { () -> IOSClipboard.WriteResult? in
        guard self.isVisible(gen) else { return .unavailable }
        let board = UIPasteboard.general
        guard IOSClipboard.version(of: board) == expectedVersion else { return nil }
        return IOSClipboard.write(content, to: board, expected: expectedVersion)
      }
      switch result {
      case nil:
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        if autoSyncEnabled { captureSystemClipboardIfNeeded() }
      case .unavailable:
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      case .unconfirmed(let readback):
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        retainUnconfirmedClipboardWriteLocked(readback)
      case .applied(let snapshot):
        return try confirmApply(eng, token: token, snapshot: snapshot)
      }
    } catch {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "internal", outcome: "failed")
    }
    return nil
  }

  private func confirmApply(_ eng: MobileEngine, token: String, snapshot: IOSClipboard.Snapshot) throws -> Bool? {
    store.recordPasteboardState(snapshot.version, handling: .applied)
    guard let content = snapshot.content,
      let baseline = try IOSClipboard.stage(
        content, in: eng, copyID: snapshot.version.copyID, maxTextBytes: Self.maxTextBytes)
    else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      return nil
    }
    defer { try? eng.releaseContent(baseline) }
    let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
    guard current == snapshot.version else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
      if current != nil {
        if autoSyncEnabled { captureSystemClipboardIfNeeded() }
      } else {
        retainUnconfirmedClipboardWriteLocked(nil)
      }
      return nil
    }
    try clipboardObservation.reportApplied(eng, token: token, leaseID: baseline, version: snapshot.version)
    lastClipboardVersion = snapshot.version
    unconfirmedClipboardWrite = nil
    if case .text = content { return false }
    return true
  }
}
