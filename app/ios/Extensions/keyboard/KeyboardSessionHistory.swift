import UIKit
import UnicCore

extension KeyboardEngineSession {
  func togglePin(historyID: String, pinned: Bool, completion: @escaping @MainActor (Bool) -> Void) {
    queue.async { [weak self] in
      guard let self, let eng = self.engine else {
        Task { @MainActor in completion(false) }
        return
      }
      var itemErr: NSError?
      let itemJSON = eng.getHistoryItem(historyID, error: &itemErr)
      guard itemErr == nil,
            let data = itemJSON.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            let rev = obj["revision"] else {
        Task { @MainActor in completion(false) }
        return
      }
      var tags = (obj["tags"] as? [String]) ?? []
      if pinned {
        if !tags.contains("pinned") { tags.append("pinned") }
      } else {
        tags.removeAll { $0 == "pinned" }
      }
      let updateReq: [String: Any] = [
        "id": historyID,
        "expected_revision": rev,
        "tags": tags
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: updateReq),
            let reqStr = String(data: reqData, encoding: .utf8) else {
        Task { @MainActor in completion(false) }
        return
      }
      var updateErr: NSError?
      _ = eng.updateHistoryItem(reqStr, error: &updateErr)
      let succeeded = (updateErr == nil)
      if succeeded {
        self.refreshHistoryLocked(eng)
      }
      Task { @MainActor in completion(succeeded) }
    }
  }

  // MARK: - Live History Loading & Snapshot Mirroring

  func scheduleHistoryRefresh(delay: TimeInterval) {
    refreshWorkItem?.cancel()
    guard let gen = activeGeneration else { return }
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.activeGeneration == gen, let eng = self.engine else { return }
      self.refreshHistoryLocked(eng)
    }
    refreshWorkItem = work
    queue.asyncAfter(deadline: .now() + delay, execute: work)
  }

  func refreshHistoryLocked(_ eng: MobileEngine) {
    guard engine === eng else { return }
    store.ensureMediaDirs()
    guard let thumbsDir = store.thumbnailsDir, let imgsDir = store.imagesDir else { return }

    var names = KeyboardDeviceNames(local: selfDeviceName, peers: deviceNames)
    names.refresh(eng)
    selfDeviceName = names.local
    deviceNames = names.peers
    let page = try? KeyboardHistory.load { limit, pinned in
      var error: NSError?
      let json = eng.listKeyboardHistory(limit, pinned: pinned, error: &error)
      if let error { throw error }
      return json
    }
    guard let page else { return }
    var builder = KeyboardSnapshotBuilder(engine: eng, thumbs: thumbsDir, images: imgsDir, names: names, live: true)
    for raw in page.items {
      guard engine === eng else { return }
      builder.append(raw)
    }
    guard engine === eng else { return }
    store.saveSnapshot(
      items: builder.items,
      historyRevision: page.revision,
      selfDeviceName: selfDeviceName,
      keepThumbs: builder.keepThumbs,
      keepImages: builder.keepImages
    )

    let captured = builder.items.map { item in
      item.clip(kind: KeyboardItemKind(rawValue: item.kind) ?? .text, pinned: item.pinned)
    }
    Task { @MainActor [weak self] in
      self?.onItemsUpdated?(captured)
    }
  }
}
