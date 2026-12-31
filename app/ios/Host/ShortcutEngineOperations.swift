import UIKit
import UnicCore
import os

extension UnicShortcutSyncCoordinator {
  // MARK: - Engine Helpers

  func importPayload(engine: MobileEngine, payload: UnicShortcutSyncPayload) -> String? {
    var err: NSError?
    let hJSON: String
    switch payload {
    case .text(let text):
      hJSON = engine.importText(text, html: "", obsKey: "", error: &err)
    case .image(let data, let mimeType):
      guard data.count <= Self.maxImageBytes,
            let selectedMIME = Self.selectedImageMIME(mimeType) else {
        return nil
      }
      // fileName MUST be empty so Engine stores as clipboard image representation.
      hJSON = engine.importBytes(selectedMIME, fileName: "", data: data, error: &err)
    case .file(let data, let mimeType, let fileName):
      let safeName = fileName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "clipboard-item" : fileName
      let safeMime = mimeType.isEmpty ? "application/octet-stream" : mimeType
      hJSON = engine.importBytes(safeMime, fileName: safeName, data: data, error: &err)
    }
    guard err == nil,
          let data = hJSON.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let leaseID = obj["lease_id"] as? String,
          !leaseID.isEmpty else {
      return nil
    }
    return leaseID
  }

  static func selectedImageMIME(_ token: String) -> String? {
    let request: [String: Any] = [
      "offers": [["token": token]],
      "supported": IOSClipboardFormats.images,
      "owner_ordered": false,
      "bitmap_available": false,
      "host_max_bytes": maxImageBytes
    ]
    guard let payload = try? JSONSerialization.data(withJSONObject: request) else { return nil }
    var error: NSError?
    let raw: String? = MobileDecideImageCapture(String(bytes: payload, encoding: .utf8) ?? "", &error)
    guard error == nil, let data = raw?.data(using: .utf8),
          let choice = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          choice["action"] as? String == "read_encoded" else { return nil }
    return choice["mime"] as? String
  }

  struct CommitOutcome {
    let historyID: String
    let syncDisposition: String
    let targetCount: Int
  }

  func commitLease(engine: MobileEngine, leaseID: String, deviceIDs: [String]?) -> CommitOutcome? {
    var req: [String: Any] = [
      "request_id": "ios-shortcut-\(UUID().uuidString)",
      "lease_id": leaseID
    ]
    if let ids = deviceIDs, !ids.isEmpty {
      req["device_ids"] = ids
    }
    guard let reqData = try? JSONSerialization.data(withJSONObject: req),
          let reqJSON = String(data: reqData, encoding: .utf8) else {
      return nil
    }
    var err: NSError?
    let subJSON = engine.commitContent(nil, reqJSON: reqJSON, error: &err)
    guard err == nil else { return nil }
    return Self.parseSubmission(subJSON)
  }

  func resendHistory(engine: MobileEngine, historyID: String, deviceIDs: [String]) -> CommitOutcome? {
    let req: [String: Any] = [
      "request_id": "ios-shortcut-resend-\(UUID().uuidString)",
      "history_id": historyID,
      "device_ids": deviceIDs
    ]
    guard let reqData = try? JSONSerialization.data(withJSONObject: req),
          let reqJSON = String(data: reqData, encoding: .utf8) else {
      return nil
    }
    var err: NSError?
    let subJSON = engine.resendHistoryItem(nil, reqJSON: reqJSON, error: &err)
    guard err == nil else { return nil }
    return Self.parseSubmission(subJSON)
  }

  private static func parseSubmission(_ subJSON: String) -> CommitOutcome {
    guard let data = subJSON.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
      return CommitOutcome(historyID: "", syncDisposition: "", targetCount: 0)
    }
    let historyID = (obj["history_id"] as? String) ?? ""
    let syncDisposition = (obj["sync_disposition"] as? String) ?? ""
    let targets = (obj["targets"] as? [[String: Any]]) ?? []
    return CommitOutcome(
      historyID: historyID,
      syncDisposition: syncDisposition,
      targetCount: targets.count
    )
  }

  func readTrustedDeviceIDs(engine: MobileEngine) -> [String] {
    var err: NSError?
    let raw = engine.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
      return []
    }
    return list.compactMap { item in
      guard let id = item["id"] as? String, !id.isEmpty,
            (item["trust"] as? String) == "trusted" else {
        return nil
      }
      return id
    }
  }

  func connectedTrustedDeviceIDs(engine: MobileEngine, filter: [String]?) -> [String] {
    var err: NSError?
    let raw = engine.listDevices(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
      return []
    }
    let allowed = filter.map(Set.init)
    var connected: [String] = []
    for item in list {
      guard let id = item["id"] as? String, !id.isEmpty,
            (item["trust"] as? String) == "trusted" else {
        continue
      }
      if let allowed, !allowed.contains(id) {
        continue
      }
      if let bindings = item["bindings"] as? [[String: Any]] {
        let isConnected = bindings.contains { binding in
          (binding["connection"] as? String) == "connected" && (binding["sync_enabled"] as? Bool ?? true)
        }
        if isConnected {
          connected.append(id)
        }
      }
    }
    return connected
  }
}
