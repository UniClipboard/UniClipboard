import Foundation
import UnicCore

extension UnicShortcutSyncCoordinator {
  func commitAndWait(
    engine: MobileEngine,
    payload: UnicShortcutSyncPayload,
    targetDeviceID: String?,
    allowP2PConnectGrace: Bool,
    deadline: DispatchTime,
    isAvailable: () -> Bool = { true }
  ) -> UnicShortcutSyncOutcome {
    guard isAvailable(), .now() < deadline else { return .init(status: .busy) }
    guard let trusted = readTrustedDeviceIDs(engine: engine) else {
      return .init(status: .failed("devices_unavailable"))
    }
    if let targetDeviceID, !trusted.contains(targetDeviceID) { return .init(status: .targetUnavailable) }
    let recipients = Set(targetDeviceID.map { [$0] } ?? trusted)
    guard let leaseID = importPayload(engine: engine, payload: payload) else {
      return .init(status: .failed("import_failed"))
    }
    defer { try? engine.releaseContent(leaseID) }

    guard isAvailable(), .now() < deadline else { return .init(status: .busy) }
    guard var result = commit(engine, leaseID: leaseID, target: targetDeviceID, localOnly: recipients.isEmpty)
    else { return .init(status: .failed("commit_failed")) }

    let history = result.phase == "committed" ? result.historyId.flatMap { $0.isEmpty ? nil : $0 } : nil
    var submitted = recipients
    // Cold start only. A committed no-target decision created no operation.
    // Never resubmit queued, failed or ambiguous work, or widen the original selection.
    if !recipients.isEmpty, allowP2PConnectGrace, result.phase == "committed", result.syncDisposition == "no_targets",
       result.operationId == nil, result.syncError == nil, let history,
       let connected = waitForConnection(engine, recipients, deadline: deadline, isAvailable: isAvailable) {
      let fields: Fields = ["history_id": history, "device_ids": connected]
      guard let resend = submit(engine, fields: fields, send: {
        engine.resendHistoryItem(nil, reqJSON: $0, error: $1)
      }), resend.historyId == history else {
        return .init(status: .delivery(stored: 0, unconfirmed: recipients.count, failed: 0), historyID: history)
      }
      submitted = Set(connected)
      result = resend
    }

    if let outcome = immediateOutcome(result, history: history, localOnly: recipients.isEmpty) { return outcome }
    let deliveries = observeDelivery(
      engine, submission: result, submitted: submitted, deadline: deadline, isAvailable: isAvailable)
    return deliveryOutcome(deliveries, expected: recipients.count, history: history)
  }

  private func commit(
    _ engine: MobileEngine, leaseID: String, target: String?, localOnly: Bool
  ) -> Submission? {
    var fields: Fields = ["lease_id": leaseID]
    if let target { fields["device_ids"] = [target] }
    if localOnly { fields["local_only"] = true }
    return submit(engine, fields: fields, send: { engine.commitContent(nil, reqJSON: $0, error: $1) })
  }

  private func immediateOutcome(
    _ result: Submission, history: String?, localOnly: Bool
  ) -> UnicShortcutSyncOutcome? {
    if localOnly {
      guard result.phase == "committed", let history, result.syncDisposition == "not_requested",
            result.operationId == nil else { return .init(status: .failed("save_failed")) }
      return .init(status: .noDevices, historyID: history)
    }
    if result.phase == "failed" || result.syncDisposition == "failed" {
      return .init(status: .failed("send_failed"), historyID: history)
    }
    if result.phase == "committed", result.operationId == nil,
       ["not_requested", "no_targets", "no_backend", "disabled", "policy_filtered"].contains(result.syncDisposition) {
      guard let history else { return .init(status: .failed("not_saved")) }
      return .init(status: .savedLocally, historyID: history)
    }
    return nil
  }

  private func waitForConnection(
    _ engine: MobileEngine, _ recipients: Set<String>, deadline: DispatchTime, isAvailable: () -> Bool
  ) -> [String]? {
    let end = min(deadline, .now() + Self.p2pConnectGraceSeconds)
    while isAvailable(), .now() < end {
      guard let connected = readTrustedDeviceIDs(engine: engine, connectedTo: recipients) else { return nil }
      if !connected.isEmpty { return isAvailable() && .now() < end ? connected : nil }
      pause(until: end)
    }
    return nil
  }

  private func pause(until deadline: DispatchTime) {
    let now = DispatchTime.now().uptimeNanoseconds
    guard deadline.uptimeNanoseconds > now else { return }
    Thread.sleep(forTimeInterval: min(Self.drainPollSeconds, Double(deadline.uptimeNanoseconds - now) / 1e9))
  }

  private func observeDelivery(
    _ engine: MobileEngine, submission: Submission, submitted: Set<String>,
    deadline: DispatchTime, isAvailable: () -> Bool
  ) -> [String: ShareDelivery] {
    guard submission.phase == "committed", submission.syncDisposition == "queued",
          let id = submission.operationId, !id.isEmpty else { return [:] }
    var deliveries = [String: ShareDelivery]()
    while isAvailable(), .now() < deadline {
      var error: NSError?
      let raw = engine.getOperation(id, error: &error)
      guard error == nil, let operation = try? decode(SendOperation.self, raw),
            operation.matches(operation: id, request: submission.requestId, history: submission.historyId ?? "")
      else { break }
      for target in operation.targets ?? [] {
        guard target.targetKind == nil || target.targetKind == "device",
              let peer = target.targetId ?? target.peerId, submitted.contains(peer),
              target.peerId == nil || target.peerId == peer else { continue }
        let next = target.delivery(ended: operation.done)
        if deliveries[peer] != .received && (deliveries[peer] != .stored || next == .received) {
          deliveries[peer] = next
        }
      }
      if operation.done || !isAvailable() { break }
      pause(until: deadline)
    }
    return deliveries
  }

  private func deliveryOutcome(
    _ deliveries: [String: ShareDelivery], expected: Int, history: String?
  ) -> UnicShortcutSyncOutcome {
    var received = 0, stored = 0, failed = 0
    for delivery in deliveries.values {
      switch delivery {
      case .received: received += 1
      case .stored: stored += 1
      case .declined, .tooLarge, .unsupported, .failed, .blocked: failed += 1
      default: break
      }
    }
    let unconfirmed = expected - received - stored - failed
    let status: UnicShortcutSyncOutcome.Status = received == expected
      ? .synced : .delivery(stored: stored, unconfirmed: unconfirmed, failed: failed)
    return .init(status: status, targetCount: received, historyID: history)
  }
}
