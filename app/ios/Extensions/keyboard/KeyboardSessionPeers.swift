import UIKit
import UnicCore

extension KeyboardEngineSession {
  func seedExistingReceipts(_ eng: MobileEngine) {
    var err: NSError?
    let raw = eng.listReceived(&err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let list = try? JSONSerialization.jsonObject(with: data) as? [[String: Any]] else { return }
    for entry in list {
      if let rid = entry["receipt_id"] as? String {
        seenReceiptIDs.insert(rid)
      }
    }
  }

  func listSendTargets(completion: @escaping @MainActor ([ExtensionDevice]?) -> Void) {
    queue.async { [weak self] in
      guard let self, let generation = self.activeGeneration else {
        DispatchQueue.main.async { completion(nil) }
        return
      }
      let targets = self.trustedTargets()
      DispatchQueue.main.async {
        if self.isVisible(generation) { completion(targets) }
      }
    }
  }

  // Keep Go calls serialized with stop(). A task from an old keyboard cannot
  // access a replacement Engine, even if the same history row is still visible.
  func withSendEngine<T: Sendable>(
    _ sender: ExtensionSender,
    _ body: @escaping @Sendable (MobileEngine) throws -> T) async throws -> T {
    try await withCheckedThrowingContinuation { continuation in
      queue.async(execute: DispatchWorkItem { [weak self] in
        guard let self, self.sender === sender, let engine = self.engine else {
          continuation.resume(throwing: CancellationError())
          return
        }
        continuation.resume(with: Result { try body(engine) })
      })
    }
  }

  func send(historyID: String, deviceID: String, report: @escaping KeyboardSendProgress.Report) {
    queue.async { [weak self] in
      guard let self, let sender = self.sender, let generation = self.activeGeneration, self.isVisible(generation)
      else {
        DispatchQueue.main.async { report(.unavailable) }
        return
      }
      let id = UUID()
      self.manualSends[id] = Task {
        defer { self.queue.async(execute: DispatchWorkItem { self.manualSends[id] = nil }) }
        let result: ShareDelivery
        do {
          result = try await sender.send(using: self, history: historyID, to: deviceID) { state in
            if self.isVisible(generation) { report(state) }
          }
        } catch is CancellationError {
          return
        } catch ExtensionSender.Failure.trustChanged {
          result = .blocked
        } catch {
          result = .unavailable
        }
        await MainActor.run {
          if self.isVisible(generation) { report(result) }
        }
      }
    }
  }

  private func trustedTargets() -> [ExtensionDevice]? {
    guard let eng = engine, let targets = try? ExtensionDevice.list(eng) else { return nil }
    for target in targets { deviceNames[target.id] = target.name }
    return targets
  }

  func refreshPeersAndFlush() {
    guard let eng = engine else { return }
    guard let targets = trustedTargets() else {
      emitState(.error)
      return
    }
    let trustedIDs = targets.map(\.id)
    trustedDeviceOrder = trustedIDs

    includeNewTargets(trustedIDs)

    let state = KeyboardConnection.summary(targets.lazy.map(\.connection))
    emitState(state, targets: targets)
    if case .connected = state {
      flushPending(eng, connectedIDs: targets.compactMap { $0.connection == .online ? $0.id : nil })
    }
  }

  private func includeNewTargets(_ trustedIDs: [String]) {
    // Ensure active batch reflects newly discovered trusted devices.
    if var batch = self.activeSendBatch {
      var batchChanged = false
      for id in trustedIDs where !batch.deviceOrder.contains(id) {
        batch.deviceOrder.append(id)
        batch.deviceStates[id] = batch.graceExpired ? .offline : .waiting
        batchChanged = true
      }
      if batchChanged {
        self.activeSendBatch = batch
        self.emitActiveSendBatchLocked()
      }
    }
  }

  private func flushPending(_ eng: MobileEngine, connectedIDs: [String]) {
    guard !pendingFlushes.isEmpty else { return }
    guard allowsAutomaticFlush(eng) else {
      pendingFlushes.removeAll()
      return
    }
    let connectedSet = Set(connectedIDs)
    var updatedActiveBatch = false
    for idx in pendingFlushes.indices {
      guard engine === eng else { return }
      let historyID = pendingFlushes[idx].historyID
      let unsent = remainingTargets(connectedSet, index: idx, historyID: historyID)
      guard !unsent.isEmpty else { continue }
      let req: [String: Any] = [
        "request_id": "ios-kb-flush-\(UUID().uuidString)",
        "history_id": historyID,
        "device_ids": unsent.sorted()
      ]
      guard let reqData = try? JSONSerialization.data(withJSONObject: req),
            let reqJSON = String(data: reqData, encoding: .utf8) else { continue }
      var sendErr: NSError?
      let resJSON = eng.resendHistoryItem(nil, reqJSON: reqJSON, error: &sendErr)
      guard sendErr == nil,
            let data = resJSON.data(using: .utf8),
            let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
            let opID = obj["operation_id"] as? String, !opID.isEmpty else { continue }
      pendingFlushes[idx].dispatchedDeviceIDs.formUnion(unsent)
      if var batch = self.activeSendBatch, batch.historyID == historyID {
        if !batch.operationIDs.contains(opID) {
          batch.operationIDs.append(opID)
        }
        self.activeSendBatch = batch
        updatedActiveBatch = true
      }
    }
    if updatedActiveBatch {
      pollActiveSendOperationsLocked()
    }
  }

  private func remainingTargets(_ connectedSet: Set<String>, index idx: Int, historyID: String) -> Set<String> {
    var unsent = connectedSet.subtracting(pendingFlushes[idx].dispatchedDeviceIDs)
    if var batch = activeSendBatch, batch.historyID == historyID {
      // A relay job can fail before the peer finishes connecting. Give the
      // current capture one more attempt once that peer has a live session.
      let recovery = connectedSet.intersection(batch.failedRelayDeviceIDs)
        .subtracting(batch.retriedDeviceIDs)
        .filter { batch.deviceStates[$0] == .failed }
      unsent.formUnion(recovery)
      batch.retriedDeviceIDs.formUnion(recovery)
      activeSendBatch = batch
    }
    return unsent
  }

  func allowsAutomaticFlush(_ eng: MobileEngine) -> Bool {
    guard autoSyncEnabled, store.loadPreferences().autoSyncEnabled else { return false }
    var error: NSError?
    let state = eng.getState(&error)
    guard error == nil, let data = state.data(using: .utf8),
          let result = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let settings = result["settings"] as? [String: Any],
          let value = settings["value"] as? [String: Any],
          let sync = value["sync"] as? [String: Any] else { return false }
    return sync["enabled"] as? Bool == true && sync["automatic"] as? Bool == true
  }
}
