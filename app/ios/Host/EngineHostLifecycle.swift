import UIKit
import os
import UnicCore

extension EngineHost {
  func endBackgroundTaskLocked() {
    self.bgDrainWorkItem?.cancel()
    self.bgDrainWorkItem = nil
    self.backgroundTask?.end()
    self.backgroundTask = nil
  }

  func trackSendSubmission(_ result: String, resend: Bool = false) -> String {
    guard let submission = try? decode(SendSubmission.self, result), !submission.operationId.isEmpty,
          !trackedSends.contains(where: { $0.id == submission.operationId }) else { return result }
    trackedSends.append(TrackedSend(submission: submission, resend: resend))
    // The operation may already be terminal before registration.
    sendEvent("onSendSubmitted", [:])
    return result
  }

  // Keep the last snapshot across background drain. A closed instance can
  // never resolve a missing receipt by looking up its ID on the next Engine.
  private func refreshSendsLocked(_ eng: MobileEngine) {
    for index in trackedSends.indices where !trackedSends[index].ended {
      let item = trackedSends[index].submission
      do {
        let raw = try callGoString { eng.getOperation(item.operationId, error: $0) }
        let send = try decode(SendOperation.self, raw)
        guard send.id == item.operationId, send.kind == "send", !send.requestId.isEmpty,
              item.requestId == nil || item.requestId == send.requestId,
              send.historyId == nil || item.historyId?.isEmpty != false || item.historyId == send.historyId
        else { throw NativeFailure.malformed }
        trackedSends[index].operation = send
      } catch let error as UnicModuleException where !["resource_expired", "not_found"].contains(error.code) {
        // A temporary read failure says nothing about the running send.
        continue
      } catch {
        trackedSends[index].released = true
      }
    }
  }

  func refreshBackgroundSendsLocked(_ eng: MobileEngine) {
    refreshSendsLocked(eng)
    SendLiveActivityBridge.updateBackground(trackedSends.compactMap { $0.ended ? nil : $0.operation })
  }

  func sendSnapshots() async throws -> [TrackedSend] {
    try await queued {
      guard self.isForeground, let engine = self.engine else { throw CancellationError() }
      self.refreshSendsLocked(engine)
      return self.trackedSends
    }
  }

  func forgetSends(_ ids: Set<String>) {
    guard !ids.isEmpty else { return }
    engineQueue.async { self.trackedSends.removeAll { ids.contains($0.id) } }
  }

  func finishBackgroundReleaseLocked() {
    self.stopPasteboardObserver()
    self.stopNetworkMonitor()
    if let eng = engine { refreshBackgroundSendsLocked(eng) }
    let task = backgroundTask
    backgroundTask = nil
    bgDrainWorkItem?.cancel()
    bgDrainWorkItem = nil
    SendLiveActivityBridge.end { [engineQueue] in
      engineQueue.async { task?.end() }
    }
    self.shutdownEngineInternal(keepResumeIntent: true)
  }

  func scheduleBackgroundDrainPollLocked(eng: MobileEngine, deadline: DispatchTime) {
    let item = DispatchWorkItem { [weak self] in
      guard let self = self else { return }
      guard !self.isForeground else {
        self.endBackgroundTaskLocked()
        return
      }
      if self.backgroundTask?.isAvailable != true || self.engine !== eng ||
        .now() >= deadline || !eng.hasActiveSends() {
        self.finishBackgroundReleaseLocked()
        return
      }
      self.refreshBackgroundSendsLocked(eng)
      self.scheduleBackgroundDrainPollLocked(eng: eng, deadline: deadline)
    }
    self.bgDrainWorkItem = item
    self.engineQueue.asyncAfter(deadline: min(deadline, .now() + Self.bgDrainPollSeconds), execute: item)
  }

  func shutdownEngineInternal(keepResumeIntent: Bool = false) {
    if keepResumeIntent {
      for index in trackedSends.indices { trackedSends[index].released = true }
    } else {
      trackedSends.removeAll()
      SendLiveActivityBridge.end()
      engineShouldResumeOnForeground = false
      initialClipboardProbeReady = false
      self.settlePendingCloudLogin(.failure(
          UnicModuleException(
            "[unic:invalid_state] {\"code\":\"invalid_state\","
              + "\"message\":\"engine was shut down during cloud sign-in\"}"
          )
      ))
    }
    keyboardSyncWorkItem?.cancel()
    keyboardSyncWorkItem = nil
    metricKitSubscriber.detachEngine()
    if let eng = engine {
      engine = nil
      closeOwnedEngineLocked(eng)
    }
    resourceCollector.resetOnSuspension()
  }

  func closeOwnedEngineLocked(_ eng: MobileEngine) {
    closingEngine = eng
    let started = DispatchTime.now()
    do {
      try eng.close(nil)
      closingEngine = nil
      let elapsed = (DispatchTime.now().uptimeNanoseconds - started.uptimeNanoseconds) / 1_000_000
      Self.lifecycleLog.notice("Foreground Engine released in \(elapsed, privacy: .public) ms")
    } catch {
      Self.lifecycleLog.error("Foreground Engine release could not be confirmed")
    }
  }

  func checkEngineReleased() throws {
    guard closingEngine == nil else {
      throw UnicModuleException(
        "[unic:unavailable] {\"code\":\"unavailable\",\"message\":\"engine shutdown could not be confirmed\"}")
    }
  }

  func scheduleKeyboardSnapshotPublish(delay: TimeInterval = 0.35) {
    keyboardSyncWorkItem?.cancel()
    let work = DispatchWorkItem { [weak self] in
      guard let self, self.isForeground, let eng = self.engine else { return }
      self.keyboardSyncWorkItem = nil
      _ = try? self.keyboardBridge.publishSnapshot(engine: eng)
      UnicShortcutSyncCoordinator.shared.publishTrustedDevices(engine: eng)
    }
    keyboardSyncWorkItem = work
    engineQueue.asyncAfter(deadline: .now() + delay, execute: work)
  }

  func runShortcutSyncIfEngineOpen(
    payload: UnicShortcutSyncPayload,
    targetDeviceID: String?
  ) -> UnicShortcutSyncOutcome? {
    let activeEngine: (MobileEngine, UInt64)? = engineQueue.sync {
      guard let eng = self.engine, let generation = self.foregroundAdmission else { return nil }
      return (eng, generation)
    }
    guard let (eng, generation) = activeEngine else { return nil }
    let deadline: DispatchTime = .now() + 12.0
    let outcome = UnicShortcutSyncCoordinator.shared.commitAndWait(
      engine: eng,
      payload: payload,
      targetDeviceID: targetDeviceID,
      allowP2PConnectGrace: false,
      deadline: deadline,
      isAvailable: { self.foregroundAdmission == generation }
    )
    engineQueue.async { [weak self] in
      self?.scheduleKeyboardSnapshotPublish(delay: 0.25)
    }
    return outcome
  }

  func updateActivity(_ payload: SendLiveActivityPayload?) {
    engineQueue.async {
      if let payload, self.engine != nil, self.foregroundAdmission != nil {
        _ = SendLiveActivityManager.shared.startOrUpdate(payload: payload)
      } else if payload == nil {
        SendLiveActivityBridge.end()
      }
    }
  }

  func submit(_ key: String, history: String, peer: String, share: Bool) async throws -> Submission {
    try await withEngine { engine in
      var fields: Fields = ["request_id": key, "history_id": history, "device_ids": [peer]]
      if share { fields["send_intent"] = "share" }
      let payload = try request(fields)
      var error: NSError?
      let raw = engine.resendHistoryItem(nil, reqJSON: payload, error: &error)
      let result = error == nil ? raw : try callGoString { engine.getSubmission(key, error: $0) }
      let item = try decode(Submission.self, result)
      guard item.requestId == key, item.historyId == history, item.phase == "committed" else {
        throw NativeFailure.malformed
      }
      if item.syncDisposition == "queued" {
        _ = self.trackSendSubmission(result, resend: true)
      }
      return item
    }
  }
}
