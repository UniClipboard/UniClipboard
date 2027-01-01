import UIKit
import UnicCore

extension EngineHost {
  func recordLocalClipboardWrite(_ eng: MobileEngine, result: IOSClipboard.WriteResult) {
    switch result {
    case .unavailable:
      return
    case .unconfirmed(let snapshot):
      self.retainUnconfirmedClipboardWrite(eng, readback: snapshot)
    case .applied(let snapshot):
      self.unconfirmedClipboardWrite = nil
      self.lastObservedPasteboardVersion = snapshot.version
      self.lastProbedPasteboardMetadata = snapshot.metadata
      self.keyboardBridge.recordPasteboardState(snapshot.version, handling: .applied)
    }
  }

  private func completeClipboardApply(
    _ eng: MobileEngine, token: String, result: IOSClipboard.WriteResult, pngLease: String?
  ) throws -> Bool {
    switch result {
    case .unavailable:
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
      return false
    case .unconfirmed(let snapshot):
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
      self.retainUnconfirmedClipboardWrite(eng, readback: snapshot)
      return false
    case .applied(let snapshot):
      self.recordLocalClipboardWrite(eng, result: result)
      // IOSClipboard.write verified the marker, generation and exact PNG bytes.
      // Reuse the staged lease only after this check. The caller owns its release.
      let baseline: String
      if let pngLease {
        baseline = pngLease
      } else if let content = snapshot.content,
                let staged = try IOSClipboard.stage(content, in: eng, copyID: snapshot.version.copyID) {
        baseline = staged
      } else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "unavailable", outcome: "deferred")
        return false
      }
      defer { if pngLease == nil { try? eng.releaseContent(baseline) } }
      let current = DispatchQueue.main.sync { IOSClipboard.version(of: UIPasteboard.general) }
      guard current == snapshot.version else {
        IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
        if current != nil {
          self.probePasteboardIfNeededLocked()
        } else {
          self.retainUnconfirmedClipboardWrite(eng, readback: nil)
        }
        return false
      }
      try self.clipboardObservation.reportApplied(eng, token: token, leaseID: baseline, version: snapshot.version)
      return true
    }
  }

  private var pendingShare: Bool {
    IncomingShare.hasHandoff() || IncomingShare().ids().contains {
      !offeredShareIDs.contains($0) && !deferredShareIDs.contains($0)
    }
  }

  func isShareSessionActiveLocked() -> Bool {
    if !shareSessionActive && pendingShare { shareSessionActive = true }
    return shareSessionActive
  }

  func endShareSessionLocked() {
    guard shareSessionActive else { return }
    if pendingShare {
      sendEvent("onIncomingShare", [:])
      return
    }
    if let eng = self.engine, let raw = try? callGoString({ eng.listReceived($0) }),
       let entries = try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [[String: Any]] {
      self.shareReceipts = Set(entries.compactMap { $0["receipt_id"] as? String })
    }
    self.shareSessionActive = false
    self.shareExitProbePending = true
    self.probePasteboardIfNeededLocked()
  }

  private func mayWriteReceivedClipboard(
    _ clipboard: UIPasteboard, version: IOSClipboard.Version, automatic: Bool, catchup: Bool
  ) -> Bool {
    guard automatic else { return true }
    guard self.isForeground, !self.isShareSessionActiveLocked(),
      self.unconfirmedClipboardWrite?.includes(version) != true
    else { return false }
    let handling = self.keyboardBridge.pasteboardHandling(for: version)
    let known = version == self.lastObservedPasteboardVersion || handling == .captured || handling == .applied
    return (known || clipboard.numberOfItems == 0) && !(catchup && self.localClipboardChanged)
  }

  func probePasteboardIfNeededLocked(consumeShortcutRequest: Bool = false) {
    guard self.isForeground, self.initialClipboardProbeReady, self.engine != nil,
          !self.isShareSessionActiveLocked() else { return }
    let forcedShortcutSync =
      consumeShortcutRequest && UnicShortcutSyncCoordinator.shared.consumePendingForegroundClipboardSync()
    guard self.automaticCapture || forcedShortcutSync else { return }
    // The UI probe only reads metadata. Content and the private write marker
    // are read when the host actually handles an observation or application.
    let metadata = DispatchQueue.main.sync { IOSClipboard.metadata(of: UIPasteboard.general) }
    guard let metadata else { return }
    let changeCount = metadata.changeCount
    // Only foreground probes need to reconcile a share that ran in another
    // process. The extension never posts an inbox entry for a direct send.
    let nativeShareExit = consumeShortcutRequest && self.manualClipboardChangeCount != changeCount &&
      mobileShareRequiresManualCapture(changeCount)
    let manualOnly = self.shareExitProbePending || nativeShareExit
    self.shareExitProbePending = false
    if manualOnly { self.manualClipboardChangeCount = changeCount }
    let state = self.keyboardBridge.pasteboardState()
    let alreadyHandled = state.map { $0.handling != .unconfirmed && metadata.matches($0.version) } ?? false
    let known = self.lastObservedPasteboardVersion.map(metadata.matches) == true || alreadyHandled
    if !known
      && (metadata.hasStrings || metadata.hasImages
        || (metadata.isEmpty && self.lastObservedPasteboardVersion != nil)) {
      self.localClipboardChanged = true
    }
    if metadata.isEmpty {
      self.lastObservedPasteboardVersion = IOSClipboard.Version(changeCount: changeCount, writeID: nil)
    }
    if !forcedShortcutSync && (alreadyHandled ||
       (!manualOnly && metadata == self.lastProbedPasteboardMetadata) ||
       (manualOnly && known)) {
      self.lastProbedPasteboardMetadata = metadata
      return
    }
    self.lastProbedPasteboardMetadata = metadata
    guard metadata.hasStrings || metadata.hasImages else { return }
    self.sendEvent("onClipboardChanged", [
      "changeCount": changeCount,
      "hasStrings": metadata.hasStrings,
      "hasImages": metadata.hasImages,
      "manualOnly": manualOnly
    ])
  }

  func startPasteboardObserver() {
    guard pasteboardObserver == nil else { return }
    pasteboardObserver = NotificationCenter.default.addObserver(
      forName: UIPasteboard.changedNotification,
      object: nil,
      queue: nil
    ) { [weak self] _ in
      guard let self = self else { return }
      self.engineQueue.async {
        self.probePasteboardIfNeededLocked()
      }
    }
  }

  func stopPasteboardObserver() {
    if let obs = pasteboardObserver {
      NotificationCenter.default.removeObserver(obs)
      pasteboardObserver = nil
    }
  }

  func applyClipboardContent(
    _ eng: MobileEngine, token: String, content: IOSClipboard.Content, expectedVersion: IOSClipboard.Version,
    automatic: Bool = false, catchup: Bool = false, pngLease: String? = nil
  ) throws -> Bool {
    let write = DispatchQueue.main.sync { () -> IOSClipboard.WriteResult? in
      let board = UIPasteboard.general
      guard IOSClipboard.version(of: board) == expectedVersion,
        self.mayWriteReceivedClipboard(board, version: expectedVersion, automatic: automatic, catchup: catchup)
      else {
        return nil
      }
      return IOSClipboard.write(content, to: board, expected: expectedVersion)
    }
    guard let write else {
      IOSClipboardObservation.endApply(eng, token: token, errorCode: "conflict", outcome: "deferred")
      self.probePasteboardIfNeededLocked()
      return false
    }
    return try self.completeClipboardApply(eng, token: token, result: write, pngLease: pngLease)
  }

  private func copyLocalClipboardText(_ text: String, expires: Date? = nil) throws {
    let eng = try self.requireEngine()
    if let expires, expires <= Date() {
      throw UnicModuleException("[unic:expired] {\"code\":\"expired\",\"message\":\"pairing ticket expired\"}")
    }
    let result = DispatchQueue.main.sync {
      IOSClipboard.write(.text(text), to: UIPasteboard.general, expires: expires)
    }
    self.recordLocalClipboardWrite(eng, result: result)
    guard case .applied = result else {
      throw UnicModuleException(
        "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"clipboard write could not be confirmed\"}")
    }
  }

  func copyLocalText(_ text: String, expires: Date? = nil) async throws {
    try await withEngine { _ in try self.copyLocalClipboardText(text, expires: expires) }
  }

  func copyHistory(_ id: String) async throws {
    _ = try await withEngine { _ in try self.applyHistoryToClipboard(id) }
  }

  func applyReceipt(_ id: String, automatic: Bool) async throws {
    _ = try await withEngine { _ in try self.applyReceivedToClipboard(id, automatic: automatic) }
  }
}
