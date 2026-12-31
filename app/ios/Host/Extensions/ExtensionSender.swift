import Foundation
import UnicCore

/// Each host runs a short synchronous Engine access on its existing actor or queue.
/// No host is held across a connection wait, event wait or UI callback.
protocol ExtensionSendHost: AnyObject {
  func withSendEngine<T: Sendable>(
    _ sender: ExtensionSender,
    _ body: @escaping @Sendable (MobileEngine) throws -> T) async throws -> T
}

/// One event sink per Engine. An event wakes readers, it never establishes delivery.
final class ExtensionSender: NSObject, MobileEventSinkProtocol, @unchecked Sendable {
  enum Failure: Error { case trustChanged }
  private let source: ExtensionEngine.Host
  private let event: ((String) -> Void)?
  private let resync: (() -> Void)?
  let devices = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
  private let lock = NSLock()
  private var observers = [String: AsyncStream<Void>.Continuation]()

  init(_ source: ExtensionEngine.Host, onEvent: ((String) -> Void)? = nil, onResync: (() -> Void)? = nil) {
    self.source = source
    event = onEvent
    resync = onResync
  }

  private func wakeObservers() {
    let listeners = lock.withLock { Array(observers.values) }
    for listener in listeners { listener.yield() }
  }

  func onEvent(_ json: String?) {
    guard let json else { return }
    if json.contains("\"devices\"") || json.contains("\"settings\"") { devices.continuation.yield() }
    if json.contains("\"operations\"") { wakeObservers() }
    event?(json)
  }

  func onResyncRequired(_ reason: String?) {
    devices.continuation.yield()
    wakeObservers()
    resync?()
  }

  static func decoder() -> JSONDecoder {
    let decoder = JSONDecoder()
    decoder.keyDecodingStrategy = .convertFromSnakeCase
    return decoder
  }
  struct Destination: Sendable {
    let history: String
    let device: String
  }

  private struct Operation {
    let id: String
    let request: String
    let destination: Destination
  }

  static func submit(_ engine: MobileEngine, to destination: Destination, request: String,
                     token: MobileCancelToken?, source: ExtensionEngine.Host) throws -> Submission? {
    let history = destination.history
    let device = destination.device
    var payload: [String: Any] = ["request_id": request, "history_id": history, "device_ids": [device]]
    if token != nil { payload["cancel_on_context"] = true }
    if source == .share { payload["send_intent"] = "share" }
    let data = try JSONSerialization.data(withJSONObject: payload)
    var error: NSError?
    let raw = engine.resendHistoryItem(token, reqJSON: String(bytes: data, encoding: .utf8) ?? "", error: &error)
    let submitted = error == nil ? raw : engine.getSubmission(request, error: nil)
    guard let result = try? decoder().decode(Submission.self, from: Data(submitted.utf8)),
          result.requestId == request, result.historyId == history else { return nil }
    return result
  }

  /// The same token covers the wait, submission and operation. A queued or ambiguous
  /// submission never re-enters the connection loop.
  func send(using host: ExtensionSendHost, history: String, to device: String,
            report: @MainActor (ShareDelivery) -> Void) async throws -> ShareDelivery {
    guard !history.isEmpty, !device.isEmpty else { return .blocked }
    guard let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.unavailable }
    let destination = Destination(history: history, device: device)
    return try await withTaskCancellationHandler {
      defer { token.cancel() }
      let deadline = ContinuousClock.now.advanced(by: .seconds(30))
      var waitingFor: ExtensionDevice?
      while true {
        try Task.checkCancellation()
        let previous = waitingFor
        let decision = try await host.withSendEngine(self) { [self] engine in
          try prepare(engine, destination: destination, previous: previous, token: token, deadline: deadline)
        }
        switch decision {
        case .observe(let request, let id):
          let operation = Operation(id: id, request: request, destination: destination)
          return await observe(host, operation: operation, token: token, report: report)
        case .finish(let state):
          return state
        case .wait(let current):
          if waitingFor == nil { await report(.connecting) }
          waitingFor = current
          try await Task.sleep(for: .milliseconds(500))
        }
      }
    } onCancel: { token.cancel() }
  }

  private enum Decision: Sendable {
    case wait(ExtensionDevice)
    case observe(String, String)
    case finish(ShareDelivery)
  }

  // Read and submit on the same host executor. No sleeping inside the Engine queue.
  private func prepare(
    _ engine: MobileEngine, destination: Destination, previous: ExtensionDevice?,
    token: MobileCancelToken, deadline: ContinuousClock.Instant
  ) throws -> Decision {
    let device = destination.device
    guard let current = try ExtensionDevice.list(engine).first(where: { $0.id == device }) else {
      throw Failure.trustChanged
    }
    if let previous, previous.lanGrant != current.lanGrant { throw Failure.trustChanged }
    if ContinuousClock.now >= deadline { return .finish(.timedOut) }

    // A cold LAN-only path can return a terminal lan_unreachable immediately.
    // Wait before creating an operation, only for this device's existing grant.
    if current.route == .unknown && current.lanGrant != nil { return .wait(current) }
    if let previous, current.route == .unknown || current.route == previous.route {
      return current.canConnect ? .wait(current) : .finish(.unavailable)
    }

    let request = UUID().uuidString.lowercased()
    guard let result = try Self.submit(engine, to: destination, request: request, token: token, source: source)
    else { return .finish(.unconfirmed) }
    return decide(result, current: current, request: request)
  }

  private func decide(_ result: Submission, current: ExtensionDevice, request: String) -> Decision {
    if result.phase == "committed", result.syncDisposition == "queued",
       let id = result.operationId, !id.isEmpty {
      return .observe(request, id)
    }
    guard result.operationId?.isEmpty != false, result.phase != "processing" else { return .finish(.unconfirmed) }
    switch result.syncDisposition {
    case "queued": return .finish(.unconfirmed)
    case "no_targets":
      guard result.phase == "committed" else { return .finish(.unconfirmed) }
      return current.canConnect ? .wait(current) : .finish(.unavailable)
    case "no_backend", "disabled", "policy_filtered": return .finish(.blocked)
    default:
      if result.syncError?.code == "unsupported" { return .finish(.unsupported) }
      if result.syncError?.code == "limit_exceeded" { return .finish(.tooLarge) }
      return .finish(result.syncError?.retryable == true ? .failed : .blocked)
    }
  }

  private func observe(
    _ host: ExtensionSendHost, operation: Operation, token: MobileCancelToken,
    report: @MainActor (ShareDelivery) -> Void
  ) async -> ShareDelivery {
    let id = operation.id
    let request = operation.request
    let history = operation.destination.history
    let device = operation.destination.device
    let (updates, wake) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
    lock.withLock { observers[request] = wake }
    let ticks = Task {
      while !Task.isCancelled {
        try await Task.sleep(for: .milliseconds(750))
        wake.yield()
      }
    }
    defer {
      lock.withLock { observers[request] = nil }
      ticks.cancel()
      wake.finish()
    }
    var previous = ShareDelivery.queued
    await report(previous)
    var deadline = ContinuousClock.now.advanced(by: .seconds(30))
    var iterator = updates.makeAsyncIterator()
    repeat {
      let stopping = Task.isCancelled || ContinuousClock.now >= deadline
      if stopping { token.cancel() }
      let operation = try? await host.withSendEngine(self) { engine -> SendOperation in
        var error: NSError?
        let raw = engine.getOperation(id, error: &error)
        if let error { throw error }
        return try Self.decoder().decode(SendOperation.self, from: Data(raw.utf8))
      }
      guard let operation, operation.matches(operation: id, request: request, history: history) else { break }
      let ended = operation.done || stopping
      if let next = operation.delivery(for: device, ended: ended),
         previous != next && previous != .received && (previous != .stored || next == .received) {
        deadline = ContinuousClock.now.advanced(by: .seconds(30))
        previous = next
        await report(next)
      }
      if ended { break }
      _ = await iterator.next()
    } while true
    return previous.active ? .unconfirmed : previous
  }
}
