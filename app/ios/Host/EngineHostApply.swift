import UIKit
import UnicCore

extension EngineHost {
  private func derivedClipboardImage(_ eng: MobileEngine, ticketJSON: String) throws -> IOSClipboard.Content? {
    let cache = URL(fileURLWithPath: try cacheDirectoryPath(), isDirectory: true)
    let dest = cache.appendingPathComponent("apply-\(UUID().uuidString).png")
    defer { try? FileManager.default.removeItem(at: dest) }
    try eng.deriveClipboardPNG(ticketJSON, destPath: dest.path)
    return IOSClipboard.Content.receivedImage(try Data(contentsOf: dest), mime: "image/png")
  }

  func applyReceivedToClipboard(_ receiptID: String, automatic: Bool) throws -> String {
    do {
      let eng = try self.requireEngine()

      let (parts, catchup) = try receivedParts(eng, receiptID: receiptID)
      if automatic && (self.isShareSessionActiveLocked() || self.shareReceipts.contains(receiptID)) {
        return #"{"applied":false}"#
      }
      guard
        let expectedVersion = DispatchQueue.main.sync(execute: { IOSClipboard.version(of: UIPasteboard.general) })
      else {
        if automatic { return #"{"applied":false}"# }
        throw UnicModuleException(
          "[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard changed before copy\"}")
      }
      let ticketJSON = try beginReceipt(eng, receiptID: receiptID, automatic: automatic)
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
      let payload = try receivedPayload(eng, parts: parts, ticket: ticket, json: ticketJSON, leaseID: leaseID)
      guard let payload else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        reported = true
        throw UnicModuleException(
          "[unic:unsupported] {\"code\":\"unsupported\","
            + "\"message\":\"received content cannot be applied to clipboard\"}"
        )
      }

      let applied = try self.applyClipboardContent(
        eng, token: token, content: payload, expectedVersion: expectedVersion,
        automatic: automatic, catchup: catchup
      )
      reported = true
      if !automatic && !applied {
        throw UnicModuleException(
          "[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard write could not be confirmed\"}")
      }
      return "{\"applied\":\(applied)}"
    } catch let err as UnicModuleException {
      throw err
    } catch {
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func beginReceipt(_ eng: MobileEngine, receiptID: String, automatic: Bool) throws -> String {
    try self.clipboardObservation.begin(eng)
    let beginPayload: [String: Any] = [
      "receipt_id": receiptID,
      "expected_epoch": self.clipboardObservation.epoch,
      "expected_sequence": String(self.clipboardObservation.sequence),
      "automatic": automatic
    ]
    let beginData = try JSONSerialization.data(withJSONObject: beginPayload)
    return try callGoString { eng.beginApply(String(bytes: beginData, encoding: .utf8) ?? "", error: $0) }
  }

  private func receivedParts(
    _ eng: MobileEngine, receiptID: String
  ) throws -> (parts: [[String: Any]], catchup: Bool) {
    let recvJSON = try callGoString { eng.listReceived($0) }
    guard let recvData = recvJSON.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: recvData) as? [[String: Any]],
          let entry = list.first(where: { ($0["receipt_id"] as? String) == receiptID }),
          let content = entry["content"] as? [String: Any],
          let parts = content["parts"] as? [[String: Any]] else {
      throw UnicModuleException("[unic:not_found] {\"code\":\"not_found\",\"message\":\"received item not found\"}")
    }
    return (parts, entry["delivery_mode"] as? String == "catchup")
  }

  private func receivedPayload(
    _ eng: MobileEngine, parts: [[String: Any]], ticket: [String: Any], json ticketJSON: String, leaseID: String
  ) throws -> IOSClipboard.Content? {
    let payload: IOSClipboard.Content?
    if ticket["derive_png"] as? Bool == true {
      payload = try derivedClipboardImage(eng, ticketJSON: ticketJSON)
    } else if let image = parts.first(where: {
      ($0["kind"] as? String) == "representation" && (($0["mime"] as? String)?.hasPrefix("image/") == true)
    }) {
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
    } else if let text = parts.first(where: {
      ($0["kind"] as? String) == "representation"
        && (($0["mime"] as? String) == "text/plain" || ($0["mime"] as? String) == "text/html")
    }),
              let partID = text["id"] as? String {
      let textJSON = try callGoString { eng.readLeasedText(leaseID, partID: partID, maxBytes: 4_194_304, error: $0) }
      let preview = try JSONSerialization.jsonObject(with: Data(textJSON.utf8)) as? [String: Any]
      payload = (preview?["text"] as? String).flatMap { $0.isEmpty ? nil : .text($0) }
    } else {
      payload = nil
    }
    return payload
  }

  func applyHistoryToClipboard(_ historyID: String) throws -> String {
    do {
      let eng = try self.requireEngine()
      guard
        let expectedVersion = DispatchQueue.main.sync(execute: { IOSClipboard.version(of: UIPasteboard.general) })
      else {
        throw UnicModuleException(
          "[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard changed before copy\"}")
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

      let payload = try historyPayload(eng, historyID: historyID, ticket: ticket, json: ticketJSON)
      guard let payload else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unsupported", outcome: "failed")
        reported = true
        throw UnicModuleException(
          "[unic:unsupported] {\"code\":\"unsupported\",\"message\":\"clipboard content could not be applied\"}")
      }

      let applied = try self.applyClipboardContent(
        eng, token: token, content: payload, expectedVersion: expectedVersion)
      reported = true
      guard applied else {
        throw UnicModuleException(
          "[unic:conflict] {\"code\":\"conflict\",\"message\":\"clipboard write could not be confirmed\"}")
      }
      return #"{"applied":true}"#
    } catch let err as UnicModuleException {
      throw err
    } catch {
      throw UnicModuleException(formatGoError(error))
    }
  }

  private func historyPayload(
    _ eng: MobileEngine, historyID: String, ticket: [String: Any], json ticketJSON: String
  ) throws -> IOSClipboard.Content? {
    let itemJSON = try callGoString { eng.getHistoryItem(historyID, error: $0) }
    let item = try JSONSerialization.jsonObject(with: Data(itemJSON.utf8)) as? [String: Any]
    let payload: IOSClipboard.Content?
    if ticket["derive_png"] as? Bool == true {
      payload = try derivedClipboardImage(eng, ticketJSON: ticketJSON)
    } else if item?["kind"] as? String == "image" {
      let parts = item?["parts"] as? [[String: Any]]
      let firstImageMIME =
        parts?.first(where: { (($0["mime"] as? String)?.hasPrefix("image/") == true) })?["mime"] as? String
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
    return payload
  }
}
