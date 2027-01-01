import Foundation
import UnicCore

// Each sheet owns one actor. All Go calls except Cancel stay off the main actor.
// Keep this instance alive until the controller has confirmed Close.
actor ShareEngine: ExtensionSendHost {
  enum Failure: Error { case notSaved, notRetained }
  private var engine: MobileEngine?
  private let sender = ExtensionSender(.share)

  func withSendEngine<T: Sendable>(
    _ sender: ExtensionSender,
    _ body: @escaping @Sendable (MobileEngine) throws -> T) async throws -> T {
    guard sender === self.sender, let engine else { throw ExtensionEngine.Failure.unavailable }
    return try body(engine)
  }

  func start(paired: (@MainActor ([ExtensionDevice]) -> Void)? = nil) async throws -> AsyncStream<Void> {
    guard engine == nil, let token = MobileNewCancelToken() else { throw ExtensionEngine.Failure.busy }
    let eng = try ExtensionEngine.open(for: .share) { !Task.isCancelled }
    engine = eng
    // Local trusted devices can be queried before networking starts.
    if let paired, let initial = try? devices(), !initial.isEmpty { await paired(initial) }
    var error: NSError?
    _ = eng.subscribe(sender, error: &error)
    if let error { throw error }
    try await withTaskCancellationHandler {
      try Task.checkCancellation()
      try eng.setRuntimeState("active")
      try eng.start(token)
    } onCancel: { token.cancel() }
    sender.devices.continuation.yield()
    return sender.devices.stream
  }

  func close() throws {
    // MobileEngine.Close also tears down its event subscription.
    try engine?.close(nil)
    engine = nil
  }

  func devices() throws -> [ExtensionDevice] {
    guard let engine else { throw ExtensionEngine.Failure.unavailable }
    return try ExtensionDevice.list(engine)
  }

  func validate(_ ids: Set<String>) throws {
    guard !ids.isEmpty, try ids.isSubset(of: devices().map(\.id)) else {
      throw ExtensionSender.Failure.trustChanged
    }
  }

  func commit(_ item: ShareItem) throws -> String {
    try Task.checkCancellation()
    guard let engine else { throw Failure.notSaved }
    var error: NSError?
    // Empty string is the bridge's explicit local-only import, never a broadcast.
    let json = engine.commitSharedItem(item.directory.path, deviceIDsJSON: "", error: &error)
    guard error == nil, let saved = try? ExtensionSender.decoder().decode(Submission.self, from: Data(json.utf8)),
          saved.requestId == "mobile-share-" + item.id, saved.phase == "committed" else { throw Failure.notSaved }
    guard let history = saved.historyId, !history.isEmpty else { throw Failure.notRetained }
    return history
  }

  func send(history: String, to device: String,
            report: @MainActor (ShareDelivery) -> Void) async throws -> ShareDelivery {
    try await sender.send(using: self, history: history, to: device, report: report)
  }
}
