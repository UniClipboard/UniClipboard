import Foundation

enum ShareDelivery: Equatable {
  case preparing, connecting, queued, sending(Double?), confirming, timedOut
  case received, stored, unconfirmed, declined, tooLarge, unsupported, failed, blocked, unavailable, notSaved, stopped

  var active: Bool {
    switch self {
    case .preparing, .connecting, .queued, .sending, .confirming: true
    default: false
    }
  }

  var retryable: Bool { self == .failed || self == .unavailable || self == .timedOut }
}

struct Submission: Decodable {
  let requestId: String
  let phase: String
  let historyId: String?
  let syncDisposition: String?
  let operationId: String?
  let syncError: SendOperation.Failure?
}

struct SendOperation: Decodable {
  struct Progress: Decodable { let bytesSent, totalBytes: Int64 }
  struct Failure: Decodable { let code: String; let retryable: Bool? }
  struct Target: Decodable {
    let targetId, peerId, targetKind, receiptStage, transportRoute: String?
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
      return transferState(ended: ended)
    }

    private func transferState(ended: Bool) -> ShareDelivery {
      switch state {
      case "discarded": return error?.code == "limit_exceeded" ? .tooLarge : .declined
      // An explicit extension send can only be superseded while queued.
      // Any receipt from an offered transfer takes precedence above.
      case "superseded": return .failed
      case "interrupted": return .unconfirmed
      case "failed":
        return failure
      default: break
      }
      return progressState(ended: ended)
    }

    private var failure: ShareDelivery {
      if error?.code == "unsupported" { return .unsupported }
      if error?.code == "limit_exceeded" { return .tooLarge }
      if ["timeout", "cancelled", "incomplete"].contains(error?.code) { return .unconfirmed }
      return error?.retryable == true ? .failed : .blocked
    }

    private func progressState(ended: Bool) -> ShareDelivery {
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

  func matches(operation: String, request: String, history: String) -> Bool {
    id == operation && requestId == request && kind == "send" && (historyId == nil || historyId == history)
  }

  func delivery(for device: String, ended: Bool) -> ShareDelivery? {
    targets?.first(where: { ($0.targetId ?? $0.peerId) == device })?.delivery(ended: ended)
  }
}
