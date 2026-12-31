import UIKit
import UnicCore
import os

extension UnicShortcutSyncCoordinator {
  func commitAndWait(
    engine: MobileEngine,
    payload: UnicShortcutSyncPayload,
    targetDeviceID: String?,
    allowP2PConnectGrace: Bool,
    deadline: DispatchTime,
    isAvailable: () -> Bool = { true }
  ) -> UnicShortcutSyncOutcome {
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
    let trustedDevices = self.readTrustedDeviceIDs(engine: engine)
    let explicitIDs: [String]?
    if let requestedID = targetDeviceID?.trimmingCharacters(in: .whitespacesAndNewlines), !requestedID.isEmpty {
      guard trustedDevices.contains(requestedID) else {
        return UnicShortcutSyncOutcome(status: .targetUnavailable)
      }
      explicitIDs = [requestedID]
    } else {
      if trustedDevices.isEmpty {
        return saveWithoutTargets(engine, payload: payload, isAvailable: isAvailable)
      }
      explicitIDs = nil
    }

    guard let leaseID = self.importPayload(engine: engine, payload: payload) else {
      return UnicShortcutSyncOutcome(status: .failed("import_failed"))
    }
    defer { try? engine.releaseContent(leaseID) }

    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
    guard let commitResult = self.commitLease(engine: engine, leaseID: leaseID, deviceIDs: explicitIDs) else {
      return UnicShortcutSyncOutcome(status: .failed("commit_failed"))
    }

    let historyID = commitResult.historyID
    var disposition = commitResult.syncDisposition
    var dispatchedTargets = commitResult.targetCount

    // If neither P2P nor Hybrid Relay dispatched immediately (e.g., relay disabled & P2P cold-starting),
    // wait briefly for P2P peer connection and issue a single resend.
    if allowP2PConnectGrace && disposition == "no_targets" && !historyID.isEmpty {
      if let resend = resendWhenConnected(
        engine, historyID: historyID, explicitIDs: explicitIDs, deadline: deadline, isAvailable: isAvailable) {
        disposition = resend.syncDisposition
        dispatchedTargets = max(dispatchedTargets, resend.targetCount)
      }
    }

    // Drain active sends (Hybrid Relay HTTPS upload or P2P stream) until completion or deadline.
    while isAvailable() && .now() < deadline && engine.hasActiveSends() {
      Thread.sleep(forTimeInterval: Self.drainPollSeconds)
    }

    return deliveryOutcome(
      disposition: disposition, historyID: historyID, dispatchedTargets: dispatchedTargets,
      expectedTargets: explicitIDs?.count ?? trustedDevices.count, available: isAvailable())
  }

  private func deliveryOutcome(
    disposition: String, historyID: String, dispatchedTargets: Int, expectedTargets: Int, available: Bool
  ) -> UnicShortcutSyncOutcome {
    if !available && disposition == "queued" {
      return UnicShortcutSyncOutcome(status: .savedLocally, historyID: historyID.isEmpty ? nil : historyID)
    }
    if disposition == "queued" || disposition == "sent" || dispatchedTargets > 0 {
      return UnicShortcutSyncOutcome(
        status: .synced,
        targetCount: max(dispatchedTargets, expectedTargets),
        historyID: historyID.isEmpty ? nil : historyID
      )
    }

    return UnicShortcutSyncOutcome(
      status: .savedLocally,
      targetCount: 0,
      historyID: historyID.isEmpty ? nil : historyID
    )
  }

  private func saveWithoutTargets(
    _ engine: MobileEngine, payload: UnicShortcutSyncPayload, isAvailable: () -> Bool
  ) -> UnicShortcutSyncOutcome {
    guard let leaseID = self.importPayload(engine: engine, payload: payload) else {
      return UnicShortcutSyncOutcome(status: .failed("import_failed"))
    }
    defer { try? engine.releaseContent(leaseID) }
    guard isAvailable() else { return UnicShortcutSyncOutcome(status: .busy) }
    _ = self.commitLease(engine: engine, leaseID: leaseID, deviceIDs: nil)
    return UnicShortcutSyncOutcome(status: .noDevices)
  }

  private func resendWhenConnected(
    _ engine: MobileEngine, historyID: String, explicitIDs: [String]?, deadline: DispatchTime, isAvailable: () -> Bool
  ) -> CommitOutcome? {
    let graceDeadline = min(deadline, .now() + Self.p2pConnectGraceSeconds)
    while isAvailable() && .now() < graceDeadline {
      let connected = self.connectedTrustedDeviceIDs(engine: engine, filter: explicitIDs)
      if !connected.isEmpty {
        return resendHistory(engine: engine, historyID: historyID, deviceIDs: explicitIDs ?? connected)
      }
      Thread.sleep(forTimeInterval: Self.drainPollSeconds)
    }
    return nil
  }
}
