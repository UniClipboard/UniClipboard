import Foundation
import UnicCore

struct ShareDevice: Identifiable, Equatable {
  enum Route { case connected, relay, unknown }
  let id: String
  let name: String
  let kind: String
  let cat: DeviceCat.Features
  let route: Route
}

enum ShareDelivery: Equatable {
  case preparing, connecting, queued, sending(Double?), confirming, timedOut
  case received, stored, unconfirmed, declined, tooLarge, failed, blocked, unavailable, notSaved, stopped

  var active: Bool {
    switch self {
    case .preparing, .connecting, .queued, .sending, .confirming: true
    default: false
    }
  }

  var retryable: Bool { self == .failed || self == .unavailable || self == .timedOut }
}

private struct Submission: Decodable {
  let requestId: String
  let phase: String
  let historyId: String?
  let syncDisposition: String?
  let operationId: String?
  let syncError: SendOperation.Target.Failure?
}

private struct SendOperation: Decodable {
  struct Target: Decodable {
    struct Progress: Decodable { let bytesSent, totalBytes: Int64 }
    struct Failure: Decodable { let code: String; let retryable: Bool? }
    let targetId, peerId, receiptStage: String?
    let state: String
    let progress: Progress?
    let error: Failure?

    func delivery(ended: Bool) -> ShareDelivery {
      switch receiptStage {
      case "remote_received": return .received
      case "remote_discarded": return error?.code == "limit_exceeded" ? .tooLarge : .declined
      case "relay_stored": return .stored
      case "local_written": return ended ? .unconfirmed : .confirming
      default: break
      }
      switch state {
      case "discarded": return error?.code == "limit_exceeded" ? .tooLarge : .declined
      case "interrupted", "superseded": return .unconfirmed
      case "failed":
        if error?.code == "limit_exceeded" { return .tooLarge }
        if ["timeout", "cancelled", "incomplete"].contains(error?.code) { return .unconfirmed }
        return error?.retryable == true ? .failed : .blocked
      default: break
      }
      if ended { return .unconfirmed }
      if state == "sent" { return .confirming }
      if state == "queued" { return .queued }
      guard let progress, progress.totalBytes > 0 else { return .sending(nil) }
      if progress.bytesSent >= progress.totalBytes { return .confirming }
      return .sending(max(0, Double(progress.bytesSent) / Double(progress.totalBytes)))
    }
  }

  let id, requestId, kind, phase: String
  let historyId: String?
  let targets: [Target]?
  var done: Bool { ["completed", "failed", "succeeded"].contains(phase) }
}

// Callbacks only invalidate reads. A callback payload never supplies a receipt.
private final class ShareEvents: NSObject, MobileEventSinkProtocol {
  let devices = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
  // Each concurrent send needs its own wake-up, including when another recipient stops.
  private let lock = NSLock()
  private var observers = [String: AsyncStream<Void>.Continuation]()

  func observe(_ id: String, _ continuation: AsyncStream<Void>.Continuation?) {
    lock.withLock { observers[id] = continuation }
  }

  private func wakeObservers() {
    let listeners = lock.withLock { observers.values }
    for listener in listeners { listener.yield() }
  }

  func onEvent(_ event: String?) {
    guard let event else { return }
    if event.contains("\"devices\"") || event.contains("\"settings\"") { devices.continuation.yield() }
    if event.contains("\"operations\"") { wakeObservers() }
  }

  func onResyncRequired(_ reason: String?) {
    devices.continuation.yield()
    wakeObservers()
  }
}

// Each sheet owns one actor. All Go calls except Cancel stay off the main actor.
// Keep this instance alive until the controller has confirmed Close.
actor ShareEngine {
  enum Failure: Error { case trustChanged, notSaved, notRetained }
  private var engine: MobileEngine?
  private let events = ShareEvents()
  private let decoder: JSONDecoder = {
    let decoder = JSONDecoder()
    decoder.keyDecodingStrategy = .convertFromSnakeCase
    return decoder
  }()

  func start(paired: (@MainActor ([ShareDevice]) -> Void)? = nil) async throws -> AsyncStream<Void> {
    guard engine == nil, let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.busy }
    let eng = try ExtensionEngine.open(for: .share) { !Task.isCancelled }
    engine = eng
    // Local trusted devices can be queried before networking starts.
    if let paired, let initial = try? devices(), !initial.isEmpty { await paired(initial) }
    var error: NSError?
    _ = eng.subscribe(events, error: &error)
    if let error { throw error }
    try await withTaskCancellationHandler {
      try Task.checkCancellation()
      try eng.setRuntimeState("active")
      try eng.start(token)
    } onCancel: { token.cancel() }
    events.devices.continuation.yield()
    return events.devices.stream
  }

  func close() throws {
    // MobileEngine.Close also tears down its event subscription.
    try engine?.close(nil)
    engine = nil
  }

  private typealias Object = [String: Any]

  private func trustedDevices(_ engine: MobileEngine) throws -> [(id: String, row: Object)] {
    var error: NSError?
    let json = engine.listDevices(&error)
    if let error { throw error }
    guard let list = try JSONSerialization.jsonObject(with: Data(json.utf8)) as? [Object] else {
      throw ExtensionEngine.Failure.unavailable
    }
    return list.compactMap { row in
      guard row["trust"] as? String == "trusted", let id = row["id"] as? String, !id.isEmpty else { return nil }
      return (id, row)
    }
  }

  private func syncSettings(_ engine: MobileEngine) -> Object? {
    let state = engine.getState(nil)
    let settings = (try? JSONSerialization.jsonObject(with: Data(state.utf8)) as? Object)?["settings"] as? Object
    return (settings?["value"] as? Object)?["sync"] as? Object
  }

  func devices() throws -> [ShareDevice] {
    guard let engine else { throw ExtensionEngine.Failure.unavailable }
    var relayAllowed: Bool?
    return try trustedDevices(engine).map { id, row in
      let bindings = row["bindings"] as? [Object] ?? []
      let connected = bindings.contains { $0["connection"] as? String == "connected" }
      let relay = bindings.contains { $0["relay_route_ready"] as? Bool == true }
      if !connected, relay, relayAllowed == nil {
        let sync = syncSettings(engine)
        let policy = sync?["transport_policy"] as? Object
        relayAllowed = (sync?["relay"] as? Object)?["enabled"] as? Bool == true &&
          (policy?["enabled"] as? Bool != true || policy?["cloud"] as? Bool == true)
      }
      let name = [row["name"], row["reported_name"]].compactMap { ($0 as? String)?
        .trimmingCharacters(in: .whitespacesAndNewlines) }.first { !$0.isEmpty } ?? String(id.prefix(8))
      return ShareDevice(id: id, name: name, kind: (row["device_info"] as? Object)?["kind"] as? String ?? "",
                         cat: .init(fingerprint: row["fingerprint"] as? String, id: id),
                         route: connected ? .connected : relay && relayAllowed == true ? .relay : .unknown)
    }
  }

  func validate(_ ids: Set<String>) throws {
    guard let engine, !ids.isEmpty, try ids.isSubset(of: trustedDevices(engine).map(\.id)) else {
      throw Failure.trustChanged
    }
  }

  func commit(_ item: ShareItem) throws -> String {
    try Task.checkCancellation()
    guard let engine else { throw Failure.notSaved }
    var error: NSError?
    // Empty string is the bridge's explicit local-only import, never a broadcast.
    let json = engine.commitSharedItem(item.directory.path, deviceIDsJSON: "", error: &error)
    guard error == nil, let saved = try? decoder.decode(Submission.self, from: Data(json.utf8)),
          saved.requestId == "mobile-share-" + item.id, saved.phase == "committed" else { throw Failure.notSaved }
    guard let history = saved.historyId, !history.isEmpty else { throw Failure.notRetained }
    return history
  }

  func send(history: String, to device: String,
            report: @MainActor (ShareDelivery) -> Void) async throws -> ShareDelivery {
    guard let engine else { throw ExtensionEngine.Failure.unavailable }
    // Always try the Engine first. LAN Direct and Relay can work without a live P2P link.
    let deadline = ContinuousClock.now.advanced(by: .seconds(30))
    var attemptedRoute: ShareDevice.Route?
    while true {
      try Task.checkCancellation()
      let delivery = try await attempt(engine, history: history, device: device, report: report)
      guard delivery == .connecting else { return delivery }
      let policy = syncSettings(engine)?["transport_policy"] as? Object
      if policy?["enabled"] as? Bool == true && policy?["p2p"] as? Bool != true { return .unavailable }
      await report(.connecting)
      // Only a definitive no_targets without an operation can reach this loop.
      // Do not resubmit a queued send, lost result or missing receipt.
      while true {
        try await Task.sleep(for: .milliseconds(500))
        guard ContinuousClock.now < deadline else { return .timedOut }
        guard let current = try devices().first(where: { $0.id == device }) else { return .blocked }
        if current.route == .unknown {
          attemptedRoute = nil
        } else if current.route != attemptedRoute {
          attemptedRoute = current.route
          break
        }
      }
    }
  }

  private func attempt(_ engine: MobileEngine, history: String, device: String,
                       report: @MainActor (ShareDelivery) -> Void) async throws -> ShareDelivery {
    guard let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.unavailable }
    let request = UUID().uuidString.lowercased()
    let payload = try JSONSerialization.data(withJSONObject: [
      "request_id": request, "history_id": history, "device_ids": [device], "cancel_on_context": true, "send_intent": "share",
    ])
    try validate([device])
    try Task.checkCancellation()
    return await withTaskCancellationHandler {
      defer { token.cancel() }
      var error: NSError?
      let raw = engine.resendHistoryItem(token, reqJSON: String(decoding: payload, as: UTF8.self), error: &error)
      let submitted = error == nil ? raw : engine.getSubmission(request, error: nil)
      guard let result = try? decoder.decode(Submission.self, from: Data(submitted.utf8)),
            result.requestId == request, result.historyId == history else { return .unconfirmed }
      guard result.phase == "committed", result.syncDisposition == "queued",
            let id = result.operationId, !id.isEmpty else {
        switch result.syncDisposition {
        case "queued": return .unconfirmed
        case "no_targets":
          guard result.phase == "committed", result.operationId?.isEmpty != false else { return .unconfirmed }
          return .connecting
        case "no_backend", "disabled", "policy_filtered": return .blocked
        default:
          if result.syncError?.code == "limit_exceeded" { return .tooLarge }
          return result.syncError?.retryable == true ? .failed : .blocked
        }
      }
      return await observe(engine, id: id, request: request, history: history, device: device, token: token, report: report)
    } onCancel: { token.cancel() }
  }

  private func observe(_ engine: MobileEngine, id: String, request: String, history: String,
                       device: String, token: MobileCancelToken,
                       report: @MainActor (ShareDelivery) -> Void) async -> ShareDelivery {
    let (updates, wake) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
    events.observe(id, wake)
    let ticks = Task {
      while !Task.isCancelled {
        try await Task.sleep(for: .milliseconds(750))
        wake.yield()
      }
    }
    defer {
      events.observe(id, nil)
      ticks.cancel()
      wake.finish()
    }
    var previous = ShareDelivery.queued
    await report(previous)
    var deadline = ContinuousClock.now.advanced(by: .seconds(30))
    var iterator = updates.makeAsyncIterator()
    repeat {
      // Preserve receipts that win the cancellation race.
      let stopping = Task.isCancelled || ContinuousClock.now >= deadline
      if stopping { token.cancel() }
      var error: NSError?
      let raw = engine.getOperation(id, error: &error)
      guard error == nil, let op = try? decoder.decode(SendOperation.self, from: Data(raw.utf8)),
            op.id == id, op.requestId == request, op.kind == "send",
            op.historyId == nil || op.historyId == history else { break }
      let ended = op.done || stopping
      if let target = op.targets?.first(where: { ($0.targetId ?? $0.peerId) == device }) {
        let next = target.delivery(ended: ended)
        if previous != next && previous != .received && (previous != .stored || next == .received) {
          deadline = ContinuousClock.now.advanced(by: .seconds(30))
          previous = next
          await report(next)
        }
      }
      if ended { break }
      _ = await iterator.next()
    } while true
    return previous.active ? .unconfirmed : previous
  }
}
