import Foundation
import UnicCore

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

  func submit(
    _ engine: MobileEngine, fields: Fields, send: (String, NSErrorPointer) -> String
  ) -> Submission? {
    let id = "ios-shortcut-\(UUID())"
    var fields = fields
    fields["request_id"] = id
    guard let json = try? request(fields) else { return nil }
    var error: NSError?
    let response = send(json, &error)
    // A lost reply does not authorize a second send. Query the original submission.
    let raw = error == nil ? response : engine.getSubmission(id, error: nil)
    guard let result = try? decode(Submission.self, raw), result.requestId == id else { return nil }
    return result
  }

  func readTrustedDeviceIDs(engine: MobileEngine, connectedTo selection: Set<String>? = nil) -> [String]? {
    var error: NSError?
    let raw = engine.listDevices(&error)
    guard error == nil,
          let devices = try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [Fields] else { return nil }
    return devices.compactMap { device in
      guard let id = device["id"] as? String, !id.isEmpty, device["trust"] as? String == "trusted" else {
        return nil
      }
      guard let selection else { return id }
      guard selection.contains(id), let bindings = device["bindings"] as? [Fields],
            bindings.contains(where: {
              $0["connection"] as? String == "connected" && $0["sync_enabled"] as? Bool == true
            }) else { return nil }
      return id
    }
  }
}
