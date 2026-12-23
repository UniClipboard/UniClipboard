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
  case preparing, queued, sending(Double?), confirming
  case received, stored, unconfirmed, declined, tooLarge, failed, blocked, unavailable, notSaved, stopped

  var active: Bool {
    switch self {
    case .preparing, .queued, .sending, .confirming: true
    default: false
    }
  }

  var retryable: Bool { self == .failed || self == .unavailable }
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
  let operations = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))

  func onEvent(_ event: String?) {
    guard let event else { return }
    if event.contains("\"devices\"") || event.contains("\"settings\"") { devices.continuation.yield() }
    if event.contains("\"operations\"") { operations.continuation.yield() }
  }

  func onResyncRequired(_ reason: String?) {
    devices.continuation.yield()
    operations.continuation.yield()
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

  func start() async throws -> AsyncStream<Void> {
    guard engine == nil, let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.busy }
    let eng = try ExtensionEngine.open(for: .share) { !Task.isCancelled }
    engine = eng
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

  func devices() throws -> [ShareDevice] {
    guard let engine else { throw ExtensionEngine.Failure.unavailable }
    var relayAllowed: Bool?
    return try trustedDevices(engine).map { id, row in
      let bindings = row["bindings"] as? [Object] ?? []
      let connected = bindings.contains { $0["connection"] as? String == "connected" }
      let relay = bindings.contains { $0["relay_route_ready"] as? Bool == true }
      if !connected, relay, relayAllowed == nil {
        let state = engine.getState(nil)
        let settings = (try? JSONSerialization.jsonObject(with: Data(state.utf8)) as? Object)?["settings"] as? Object
        let sync = (settings?["value"] as? Object)?["sync"] as? Object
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

  func send(history: String, to ids: Set<String>,
            report: @MainActor ([String: ShareDelivery]) -> Void) async throws {
    guard let engine, let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.unavailable }
    let request = UUID().uuidString.lowercased()
    let payload = try JSONSerialization.data(withJSONObject: [
      "request_id": request, "history_id": history, "device_ids": ids.sorted(), "cancel_on_context": true,
    ])
    try validate(ids)
    try Task.checkCancellation()
    await withTaskCancellationHandler {
      defer { token.cancel() }
      var error: NSError?
      let raw = engine.resendHistoryItem(token, reqJSON: String(decoding: payload, as: UTF8.self), error: &error)
      // Cancellation can race with queue admission. Recover the original
      // submission from this instance without issuing another send.
      let submitted = error == nil ? raw : engine.getSubmission(request, error: nil)
      guard let result = try? decoder.decode(Submission.self, from: Data(submitted.utf8)),
            result.requestId == request, result.historyId == history else {
        await report(ids.states(.unconfirmed))
        return
      }
      guard result.phase == "committed", result.syncDisposition == "queued",
            let id = result.operationId, !id.isEmpty else {
        let delivery: ShareDelivery
        switch result.syncDisposition {
        case "queued": delivery = .unconfirmed
        case "no_targets": delivery = .unavailable
        case "no_backend", "disabled", "policy_filtered": delivery = .blocked
        default:
          if result.syncError?.code == "limit_exceeded" { delivery = .tooLarge }
          else { delivery = result.syncError?.retryable == true ? .failed : .blocked }
        }
        await report(ids.states(delivery))
        return
      }
      await observe(engine, id: id, request: request, history: history, ids: ids, token: token, report: report)
    } onCancel: { token.cancel() }
  }

  private func observe(_ engine: MobileEngine, id: String, request: String, history: String,
                       ids: Set<String>, token: MobileCancelToken,
                       report: @MainActor ([String: ShareDelivery]) -> Void) async {
    // A bounded reconciliation tick recovers dropped notifications. It exists
    // only while waiting for this operation in this exact Engine instance.
    let ticks = Task { [events] in
      while !Task.isCancelled {
        try await Task.sleep(for: .milliseconds(750))
        events.operations.continuation.yield()
      }
    }
    defer { ticks.cancel() }
    var previous = ids.states(.queued)
    var deadline = ContinuousClock.now.advanced(by: .seconds(30))
    var iterator = events.operations.stream.makeAsyncIterator()
    repeat {
      // Read once after requesting cancellation. Keep any verified receipts
      // that arrived during the race, including on an inactivity timeout.
      let stopping = Task.isCancelled || ContinuousClock.now >= deadline
      if stopping { token.cancel() }
      var error: NSError?
      let raw = engine.getOperation(id, error: &error)
      guard error == nil, let op = try? decoder.decode(SendOperation.self, from: Data(raw.utf8)),
            op.id == id, op.requestId == request, op.kind == "send",
            op.historyId == nil || op.historyId == history else { break }
      let ended = op.done || stopping
      var current = previous
      for target in op.targets ?? [] {
        guard let device = target.targetId ?? target.peerId, ids.contains(device) else { continue }
        let next = target.delivery(ended: ended)
        if current[device] == .received || (current[device] == .stored && next != .received) { continue }
        current[device] = next
      }
      if current != previous {
        deadline = ContinuousClock.now.advanced(by: .seconds(30))
        previous = current
        await report(current)
      }
      if ended { break }
      // Cancellation can finish the stream. A later targeted retry must
      // continue polling at the same bounded cadence.
      if await iterator.next() == nil && !Task.isCancelled {
        try? await Task.sleep(for: .milliseconds(750))
      }
    } while true
    await report(previous.mapValues { $0.active ? .unconfirmed : $0 })
  }
}

private extension Set where Element == String {
  func states(_ state: ShareDelivery) -> [String: ShareDelivery] {
    Dictionary(uniqueKeysWithValues: map { ($0, state) })
  }
}
