import UIKit
import UnicCore

extension KeyboardEngineSession {
  // MARK: - Events, Peer Flush & Live Receive -> System Pasteboard

  func handleEngineEvent(_ eventJSON: String, generation: UInt64) {
    queue.async { [weak self] in
      guard let self, self.activeGeneration == generation, self.engine != nil else { return }
      if eventJSON.contains("\"settings\""), let eng = self.engine, !self.allowsAutomaticFlush(eng) {
        self.pendingFlushes.removeAll()
      }
      let devicesChanged = eventJSON.contains("\"devices\"")
      let relayFailed = eventJSON.contains("\"operations\"") && self.pollActiveSendOperationsLocked()
      if devicesChanged || relayFailed {
        self.refreshPeersAndFlush()
      }
      if eventJSON.contains("\"received\"") {
        self.handleIncomingReceivedLocked()
      }
      if eventJSON.contains("\"history\"") || eventJSON.contains("\"received\"") || eventJSON.contains("\"devices\"") {
        self.scheduleHistoryRefresh(delay: 0.12)
      }
    }
  }

  func startActiveSendBatchLocked(
    historyID: String,
    clipTitle: String,
    initialOperationID: String?
  ) {
    var order = trustedDeviceOrder
    var states: [String: KeyboardSendDeviceState] = [:]
    for devID in order {
      states[devID] = .waiting
    }
    var opIDs: [String] = []
    var dispatchedDeviceIDs = Set<String>()
    var failedRelayDeviceIDs = Set<String>()

    if let opID = initialOperationID, !opID.isEmpty {
      opIDs.append(opID)
      if let eng = self.engine {
        for target in parseOperationTargets(eng: eng, opID: opID) {
          let devID = target.deviceID
          if !order.contains(devID) { order.append(devID) }
          states[devID] = target.state
          dispatchedDeviceIDs.insert(devID)
          if target.retryableRelayFailure { failedRelayDeviceIDs.insert(devID) }
        }
      }
    }

    // Track in pendingFlushes so any trusted peers that connect a moment later also receive
    // this item and fold into the exact same aggregated send pill.
    pendingFlushes.removeAll { $0.historyID == historyID }
    pendingFlushes.append(PendingFlush(historyID: historyID, dispatchedDeviceIDs: dispatchedDeviceIDs))
    if pendingFlushes.count > Self.maxPendingFlushItems {
      pendingFlushes.removeFirst(pendingFlushes.count - Self.maxPendingFlushItems)
    }

    activeSendBatch = ActiveSendBatch(
      historyID: historyID,
      clipTitle: clipTitle,
      initialOperationID: initialOperationID,
      operationIDs: opIDs,
      deviceOrder: order,
      deviceStates: states,
      failedRelayDeviceIDs: failedRelayDeviceIDs,
      lastHighlightText: nil,
      graceExpired: false
    )
    scheduleSendOfflineGraceLocked(historyID: historyID)
    emitActiveSendBatchLocked()
  }

  private func scheduleSendOfflineGraceLocked(historyID: String) {
    sendGraceWorkItem?.cancel()
    guard let gen = activeGeneration else { return }
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.activeGeneration == gen, self.isVisible(gen) else { return }
      guard var batch = self.activeSendBatch, batch.historyID == historyID else { return }
      batch.graceExpired = true
      var changed = false
      for devID in batch.deviceOrder where batch.deviceStates[devID] == .waiting {
        batch.deviceStates[devID] = .offline
        changed = true
      }
      self.activeSendBatch = batch
      if changed || batch.deviceOrder.isEmpty {
        self.emitActiveSendBatchLocked()
      }
    }
    sendGraceWorkItem = work
    queue.asyncAfter(deadline: .now() + Self.sendOfflineGraceSeconds, execute: work)
  }

  @discardableResult
  func pollActiveSendOperationsLocked() -> Bool {
    guard let eng = self.engine, var batch = self.activeSendBatch, !batch.operationIDs.isEmpty else { return false }
    var changed = false
    var newRelayFailure = false
    for opID in batch.operationIDs {
      let targets = parseOperationTargets(eng: eng, opID: opID)
      for target in targets {
        let devID = target.deviceID
        let newState = target.state
        if opID == batch.initialOperationID && target.retryableRelayFailure &&
            !batch.retriedDeviceIDs.contains(devID) && batch.failedRelayDeviceIDs.insert(devID).inserted {
          newRelayFailure = true
        }
        if !batch.deviceOrder.contains(devID) {
          batch.deviceOrder.append(devID)
          changed = true
        }
        let prev = batch.deviceStates[devID]
        // Do not let an older operation overwrite a newer retry or already-delivered state.
        if prev == .delivered && newState != .delivered {
          continue
        }
        if prev != newState {
          batch.deviceStates[devID] = newState
          changed = true
          if newState == .delivered {
            let name = deviceNames[devID] ?? String(devID.prefix(8))
            batch.lastHighlightText = "\(name) ✓"
          }
        }
      }
    }
    if changed || newRelayFailure {
      self.activeSendBatch = batch
    }
    if changed {
      self.emitActiveSendBatchLocked()
    }
    return newRelayFailure
  }

  private struct OperationTarget {
    let deviceID: String
    let state: KeyboardSendDeviceState
    let retryableRelayFailure: Bool
  }

  private func parseOperationTargets(eng: MobileEngine, opID: String) -> [OperationTarget] {
    var err: NSError?
    let raw = eng.getOperation(opID, error: &err)
    guard err == nil,
          let data = raw.data(using: .utf8),
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let targets = obj["targets"] as? [[String: Any]] else { return [] }

    var result: [OperationTarget] = []
    for target in targets {
      let devID = (target["target_id"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        ?? (target["peer_id"] as? String)
      guard let devID, !devID.isEmpty else { continue }
      let rawState = (target["state"] as? String) ?? ""
      switch rawState {
      case "queued":
        result.append(OperationTarget(
          deviceID: devID, state: .sending(progressPercent: nil), retryableRelayFailure: false))
      case "sending":
        var pct: Int?
        if let prog = target["progress"] as? [String: Any],
           let sent = (prog["bytes_sent"] as? NSNumber)?.int64Value,
           let total = (prog["total_bytes"] as? NSNumber)?.int64Value,
           total > 0 {
          pct = max(1, min(99, Int((Double(sent) / Double(total)) * 100.0)))
        }
        result.append(OperationTarget(
          deviceID: devID, state: .sending(progressPercent: pct), retryableRelayFailure: false))
      case "sent", "discarded":
        result.append(OperationTarget(deviceID: devID, state: .delivered, retryableRelayFailure: false))
      case "failed":
        let error = target["error"] as? [String: Any]
        let retryableRelayFailure =
          (target["transport_route"] as? String) == "relay" && error?["retryable"] as? Bool == true
        result.append(OperationTarget(deviceID: devID, state: .failed, retryableRelayFailure: retryableRelayFailure))
      default:
        break
      }
    }
    return result
  }

  func emitActiveSendBatchLocked() {
    guard let batch = self.activeSendBatch else {
      emitSendBatch(nil)
      return
    }
    let devices: [KeyboardSendDeviceStatus] = batch.deviceOrder.map { devID in
      let name = deviceNames[devID] ?? String(devID.prefix(8))
      let state = batch.deviceStates[devID] ?? (batch.graceExpired ? .offline : .waiting)
      return KeyboardSendDeviceStatus(id: devID, name: name, state: state)
    }
    let isConnectingOnly = devices.isEmpty && !batch.graceExpired
    let dto = KeyboardSendBatchState(
      historyID: batch.historyID,
      clipTitle: batch.clipTitle,
      devices: devices,
      lastHighlightText: batch.lastHighlightText,
      isConnectingOnly: isConnectingOnly
    )
    emitSendBatch(dto)
  }
}
