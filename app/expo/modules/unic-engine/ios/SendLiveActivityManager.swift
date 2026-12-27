import Foundation

#if canImport(ActivityKit)
import ActivityKit
#endif

struct BackgroundSend: Decodable {
  struct Target: Decodable {
    struct Progress: Decodable {
      let bytesSent, totalBytes: Int64
    }
    let progress: Progress?
    let transportRoute: String?
  }

  let id, kind, phase: String
  let targets: [Target]?

  var finished: Bool { ["completed", "succeeded", "failed"].contains(phase) }

  var byteCounts: (sent: Int64, total: Int64) {
    var sent: Int64 = 0
    var total: Int64 = 0
    for target in targets ?? [] {
      guard let bytes = target.progress, bytes.totalBytes > 0 else { continue }
      total += bytes.totalBytes
      sent += min(bytes.totalBytes, max(0, bytes.bytesSent))
    }
    return (sent, total)
  }
}

/// Payload decoded from JS when updating the iOS Dynamic Island transfer Live Activity.
struct SendLiveActivityPayload: Decodable {
  let contentTitle: String
  let contentKind: String
  let direction: String?
  let phase: String
  let progress: Double
  let targetSummary: String
  let targetCount: Int
  let succeededCount: Int
  let failedCount: Int
  let route: String
  let detailText: String?
  let etaText: String?
}

#if canImport(ActivityKit)
@available(iOS 16.2, *)
public struct SendActivityAttributes: ActivityAttributes {
  public struct ContentState: Codable, Hashable {
    public var direction: String
    public var phase: String
    public var progress: Double
    public var targetSummary: String
    public var targetCount: Int
    public var succeededCount: Int
    public var failedCount: Int
    public var route: String
    public var detailText: String
    public var etaText: String
  }

  public var contentTitle: String
  public var contentKind: String
}

@available(iOS 16.2, *)
final class SendLiveActivityManager {
  static let shared = SendLiveActivityManager()

  private var currentActivity: Activity<SendActivityAttributes>?
  private var pendingUpdate: Task<Void, Never>?
  private var lastState: SendActivityAttributes.ContentState?

  private init() {}

  func startOrUpdate(payload: SendLiveActivityPayload) -> Bool {
    guard payload.phase == "sending" || payload.phase == "confirming" else {
      endAll()
      return true
    }
    guard payload.targetCount > 0, ActivityAuthorizationInfo().areActivitiesEnabled else { return false }
    let state = SendActivityAttributes.ContentState(
      direction: payload.direction ?? "send",
      phase: payload.phase,
      progress: payload.progress.isFinite ? min(1, max(0, payload.progress)) : 0,
      targetSummary: payload.targetSummary,
      targetCount: payload.targetCount,
      succeededCount: payload.succeededCount,
      failedCount: payload.failedCount,
      route: payload.route,
      detailText: payload.detailText ?? "",
      etaText: payload.etaText ?? ""
    )

    if let active = currentActivity, active.activityState == .active {
      update(active, state: state)
      return true
    }

    let attributes = SendActivityAttributes(
      contentTitle: payload.contentTitle,
      contentKind: payload.contentKind
    )
    let content = ActivityContent(state: state, staleDate: nil)
    do {
      currentActivity = try Activity.request(
        attributes: attributes,
        content: content,
        pushType: nil
      )
      lastState = state
      return true
    } catch {
      return false
    }
  }

  private func update(_ activity: Activity<SendActivityAttributes>, state: SendActivityAttributes.ContentState) {
    guard state != lastState else { return }
    lastState = state
    let previous = pendingUpdate
    previous?.cancel()
    pendingUpdate = Task {
      await previous?.value
      guard !Task.isCancelled else { return }
      await activity.update(ActivityContent(state: state, staleDate: nil))
    }
  }

  func updateBackground(_ sends: [BackgroundSend]) {
    guard let active = currentActivity, var state = lastState, !sends.isEmpty else { return }
    var routes = Set<String>()
    var sent: Int64 = 0
    var total: Int64 = 0
    var progress = 0.0
    for send in sends {
      for target in send.targets ?? [] { routes.insert(target.transportRoute ?? "") }
      let counts = send.byteCounts
      guard counts.total > 0 else { continue }
      sent += counts.sent
      total += counts.total
      progress += Double(counts.sent) / Double(counts.total)
    }
    state.route = routes.contains("") ? "" : (routes.count > 1 ? "hybrid" : routes.first ?? "")
    state.direction = "send"
    state.progress = progress / Double(sends.count)
    if total > 0 {
      let written = ByteCountFormatter.string(fromByteCount: sent, countStyle: .file)
      let size = ByteCountFormatter.string(fromByteCount: total, countStyle: .file)
      state.detailText = "\(written) / \(size)"
    } else {
      state.detailText = ""
    }
    state.etaText = ""
    update(active, state: state)
  }

  func endAll(completion: @escaping () -> Void = {}) {
    let previous = pendingUpdate
    previous?.cancel()
    pendingUpdate = nil
    lastState = nil
    let active = currentActivity
    currentActivity = nil
    let activities = Activity<SendActivityAttributes>.activities
    guard active != nil || !activities.isEmpty else {
      completion()
      return
    }
    Task {
      await previous?.value
      if let active {
        await active.end(nil, dismissalPolicy: .immediate)
      }
      for activity in activities where activity.id != active?.id {
        await activity.end(nil, dismissalPolicy: .immediate)
      }
      completion()
    }
  }
}
#endif

enum SendLiveActivityBridge {
  static func update(payloadJSON: String) -> Bool {
    #if canImport(ActivityKit)
    guard #available(iOS 16.2, *),
          let data = payloadJSON.data(using: .utf8),
          let payload = try? JSONDecoder().decode(SendLiveActivityPayload.self, from: data)
    else {
      return false
    }
    return SendLiveActivityManager.shared.startOrUpdate(payload: payload)
    #else
    return false
    #endif
  }

  static func updateBackground(_ sends: [BackgroundSend]) {
    #if canImport(ActivityKit)
    if #available(iOS 16.2, *) {
      SendLiveActivityManager.shared.updateBackground(sends)
    }
    #endif
  }

  @discardableResult
  static func end(completion: @escaping () -> Void = {}) -> Bool {
    #if canImport(ActivityKit)
    if #available(iOS 16.2, *) {
      SendLiveActivityManager.shared.endAll(completion: completion)
      return true
    }
    #endif
    completion()
    return false
  }
}
