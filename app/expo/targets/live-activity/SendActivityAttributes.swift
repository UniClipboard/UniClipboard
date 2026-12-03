import ActivityKit
import Foundation

/// Shared ActivityKit attributes for UniClipboard send progress Live Activities.
/// Keep fields and types strictly identical to the copy in
/// `modules/unic-engine/ios/SendLiveActivityManager.swift`.
public struct SendActivityAttributes: ActivityAttributes {
  public struct ContentState: Codable, Hashable {
    public var phase: String
    public var progress: Double
    public var targetSummary: String
    public var targetCount: Int
    public var succeededCount: Int
    public var failedCount: Int
    public var route: String

    public init(
      phase: String,
      progress: Double,
      targetSummary: String,
      targetCount: Int,
      succeededCount: Int,
      failedCount: Int,
      route: String
    ) {
      self.phase = phase
      self.progress = progress
      self.targetSummary = targetSummary
      self.targetCount = targetCount
      self.succeededCount = succeededCount
      self.failedCount = failedCount
      self.route = route
    }
  }

  public var contentTitle: String
  public var contentKind: String

  public init(contentTitle: String, contentKind: String) {
    self.contentTitle = contentTitle
    self.contentKind = contentKind
  }
}
