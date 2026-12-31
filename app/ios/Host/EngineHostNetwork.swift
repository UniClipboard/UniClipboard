import Network
import UIKit
import UnicCore

extension EngineHost {
  final class EngineEventBridge: NSObject, MobileHostSinkProtocol, @unchecked Sendable {
    weak var owner: EngineHost?
    init(_ owner: EngineHost) { self.owner = owner }

    func onEvent(_ eventJSON: String?) {
      guard let owner, let eventJSON else { return }
      owner.sendEvent("onEngineEvent", ["event": eventJSON])
      if eventJSON.contains("history") || eventJSON.contains("received") || eventJSON.contains("device") {
        owner.engineQueue.async { [weak owner] in
          owner?.scheduleKeyboardSnapshotPublish(delay: 0.35)
        }
      }
    }

    func onResyncRequired(_ reason: String?) {
      guard let owner else { return }
      owner.sendEvent("onEngineResync", ["reason": reason ?? "overflow"])
      owner.engineQueue.async { [weak owner] in
        owner?.scheduleKeyboardSnapshotPublish(delay: 0.35)
      }
    }

    func clipboardAvailable() -> Bool { owner?.isForeground == true }
    func dispatchClipboard(_ request: MobileClipboardRequest?) {
      guard let owner, let request else { return }
      owner.engineQueue.async { [weak owner] in
        guard let owner, request.active(), owner.isForeground, let eng = owner.engine,
              !owner.isShareSessionActiveLocked(),
              (try? owner.externalClipboard(eng, request)) == true else {
          request.complete("", text: "", html: "", png: nil)
          return
        }
      }
    }
  }

  private func resumeLogin(_ reqJSON: String, promise: HostReply) throws {
    guard self.pendingCloudLogin == nil else {
      throw UnicModuleException(
        "[unic:invalid_state] {\"code\":\"invalid_state\","
          + "\"message\":\"cloud sign-in is already waiting for the app to return to the foreground\"}"
      )
    }
    if !self.isForeground && self.engineShouldResumeOnForeground {
      // The browser callback can arrive before the foreground lifecycle event.
      let deadline = DispatchTime.now() + Self.cloudLoginForegroundWaitSeconds
      let timeout = DispatchWorkItem { [weak self] in
        self?.settlePendingCloudLogin(.failure(UnicModuleException(Self.cloudLoginForegroundTimeoutError)))
      }
      self.pendingCloudLogin = PendingCloudLogin(
        request: reqJSON, promise: promise, deadline: deadline, timeout: timeout)
      self.engineQueue.asyncAfter(deadline: deadline, execute: timeout)
      return
    }
    let eng = try self.requireEngine()
    try self.finishCloudLogin(reqJSON, using: eng, promise: promise)
  }

  private func finishCloudLogin(_ request: String, using eng: MobileEngine, promise: HostReply) throws {
    promise.resolve(try callGoString { eng.finishCloudLogin(request, error: $0) })
  }

  func settlePendingCloudLogin(_ result: Result<MobileEngine, Error>) {
    guard let pending = self.pendingCloudLogin else { return }
    self.pendingCloudLogin = nil
    pending.timeout.cancel()
    do {
      let eng = try result.get()
      guard DispatchTime.now() < pending.deadline else {
        throw UnicModuleException(Self.cloudLoginForegroundTimeoutError)
      }
      try self.finishCloudLogin(pending.request, using: eng, promise: pending.promise)
    } catch {
      pending.promise.reject((error as? UnicModuleException) ?? UnicModuleException(formatGoError(error)))
    }
  }

  private static func networkPathSignature(_ path: NWPath) -> String {
    let status: String
    switch path.status {
    case .satisfied: status = "satisfied"
    case .unsatisfied: status = "unsatisfied"
    case .requiresConnection: status = "requires_connection"
    @unknown default: status = "unknown"
    }
    // Only real transports matter: AWDL/low-latency-WLAN, utun and other
    // virtual interfaces flap constantly without changing reachability.
    let ifaces = path.availableInterfaces
      .filter { $0.type == .wifi || $0.type == .cellular || $0.type == .wiredEthernet }
      .map { "\($0.name):\($0.type)" }
      .sorted()
      .joined(separator: ",")
    return "\(status)|\(ifaces)|v4:\(path.supportsIPv4)|v6:\(path.supportsIPv6)"
  }

  func startNetworkMonitor() {
    guard pathMonitor == nil else { return }
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      guard let self = self else { return }
      let sig = Self.networkPathSignature(path)
      self.engineQueue.async {
        guard self.isForeground else { return }
        let prev = self.lastNetworkPathSignature
        self.lastNetworkPathSignature = sig
        guard prev != nil, prev != sig else { return }
        self.scheduleNetworkChangeNotification()
      }
    }
    monitor.start(queue: DispatchQueue(label: "app.uniclipboard.netmon"))
    pathMonitor = monitor
  }

  /// Coalesces path changes into at most one engine notification per
  /// `networkChangeMinInterval`, delivered after a `networkChangeDebounce` quiet
  /// period. Must run on engineQueue.
  private func scheduleNetworkChangeNotification() {
    networkChangeWorkItem?.cancel()
    var delay = Self.networkChangeDebounce
    let now = ProcessInfo.processInfo.systemUptime
    if let last = lastNetworkChangeNotifyUptime {
      delay = max(delay, last + Self.networkChangeMinInterval - now)
    }
    let item = DispatchWorkItem { [weak self] in
      guard let self, self.isForeground else { return }
      self.networkChangeWorkItem = nil
      self.lastNetworkChangeNotifyUptime = ProcessInfo.processInfo.systemUptime
      try? self.engine?.notifyNetworkChanged()
    }
    networkChangeWorkItem = item
    engineQueue.asyncAfter(deadline: .now() + delay, execute: item)
  }

  func stopNetworkMonitor() {
    pathMonitor?.cancel()
    pathMonitor = nil
    lastNetworkPathSignature = nil
    networkChangeWorkItem?.cancel()
    networkChangeWorkItem = nil
    lastNetworkChangeNotifyUptime = nil
  }

  func completeLogin(_ payload: String) async throws {
    let _: String = try await withCheckedThrowingContinuation { result in
      engineQueue.async {
        do { try self.resumeLogin(payload, promise: HostReply(result)) } catch { result.resume(throwing: error) }
      }
    }
  }
}
