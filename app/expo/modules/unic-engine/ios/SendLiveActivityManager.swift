import Foundation

#if canImport(ActivityKit)
import ActivityKit
#endif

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

  private let lock = NSLock()
  private var currentActivity: Activity<SendActivityAttributes>?
  private var dismissTask: Task<Void, Never>?

  private init() {}

  func startOrUpdate(payload: SendLiveActivityPayload) -> Bool {
    guard ActivityAuthorizationInfo().areActivitiesEnabled else {
      return false
    }

    let clamped = payload.progress.isFinite ? min(1, max(0, payload.progress)) : 0
    let state = SendActivityAttributes.ContentState(
      direction: payload.direction ?? "send",
      phase: payload.phase,
      progress: clamped,
      targetSummary: payload.targetSummary,
      targetCount: payload.targetCount,
      succeededCount: payload.succeededCount,
      failedCount: payload.failedCount,
      route: payload.route,
      detailText: payload.detailText ?? "",
      etaText: payload.etaText ?? ""
    )

    let isTerminal =
      payload.phase == "success" ||
      payload.phase == "relay_stored" ||
      payload.phase == "failed" ||
      payload.phase == "unconfirmed"

    lock.lock()
    dismissTask?.cancel()
    dismissTask = nil
    var activity = currentActivity
    if let existing = activity, existing.activityState != .active {
      activity = nil
      currentActivity = nil
    }
    lock.unlock()

    if let active = activity {
      let content = ActivityContent(state: state, staleDate: nil)
      Task {
        await active.update(content)
      }
      if isTerminal {
        scheduleAutoDismiss(for: active, finalContent: content)
      }
      return true
    }

    guard payload.targetCount > 0 else { return false }

    let attributes = SendActivityAttributes(
      contentTitle: payload.contentTitle,
      contentKind: payload.contentKind
    )
    let content = ActivityContent(state: state, staleDate: nil)
    do {
      let created = try Activity.request(
        attributes: attributes,
        content: content,
        pushType: nil
      )
      lock.lock()
      currentActivity = created
      lock.unlock()

      if isTerminal {
        scheduleAutoDismiss(for: created, finalContent: content)
      }
      return true
    } catch {
      return false
    }
  }

  private func scheduleAutoDismiss(
    for activity: Activity<SendActivityAttributes>,
    finalContent: ActivityContent<SendActivityAttributes.ContentState>
  ) {
    let task = Task {
      try? await Task.sleep(nanoseconds: 5_000_000_000)
      guard !Task.isCancelled else { return }
      await activity.end(finalContent, dismissalPolicy: .immediate)
      self.clearIfMatching(activity.id)
    }
    lock.lock()
    dismissTask = task
    lock.unlock()
  }

  func endAll() {
    lock.lock()
    dismissTask?.cancel()
    dismissTask = nil
    let active = currentActivity
    currentActivity = nil
    let activities = Activity<SendActivityAttributes>.activities
    lock.unlock()

    Task {
      if let active {
        await active.end(nil, dismissalPolicy: .immediate)
      }
      for activity in activities where activity.id != active?.id {
        await activity.end(nil, dismissalPolicy: .immediate)
      }
    }
  }

  private func clearIfMatching(_ id: String) {
    lock.lock()
    if currentActivity?.id == id {
      currentActivity = nil
    }
    lock.unlock()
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

  static func end() -> Bool {
    #if canImport(ActivityKit)
    guard #available(iOS 16.2, *) else { return false }
    SendLiveActivityManager.shared.endAll()
    return true
    #else
    return false
    #endif
  }
}
