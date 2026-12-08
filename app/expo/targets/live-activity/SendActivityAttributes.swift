import ActivityKit
import Foundation

/// Shared ActivityKit attributes for Unic send & receive progress Live Activities.
/// Keep fields and types strictly identical to the copy in
/// `modules/unic-engine/ios/SendLiveActivityManager.swift`.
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

    public init(
      direction: String = "send",
      phase: String,
      progress: Double,
      targetSummary: String,
      targetCount: Int,
      succeededCount: Int,
      failedCount: Int,
      route: String,
      detailText: String = "",
      etaText: String = ""
    ) {
      self.direction = direction
      self.phase = phase
      self.progress = progress
      self.targetSummary = targetSummary
      self.targetCount = targetCount
      self.succeededCount = succeededCount
      self.failedCount = failedCount
      self.route = route
      self.detailText = detailText
      self.etaText = etaText
    }
  }

  public var contentTitle: String
  public var contentKind: String

  public init(contentTitle: String, contentKind: String) {
    self.contentTitle = contentTitle
    self.contentKind = contentKind
  }
}
