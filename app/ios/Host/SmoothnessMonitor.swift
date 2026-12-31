import Foundation
import QuartzCore
import UIKit

/// Foreground-only in-process iOS smoothness monitor backed by CADisplayLink.
/// Adapts dynamically to 60Hz / 80Hz / 120Hz ProMotion frame budgets via
/// `targetTimestamp - timestamp` and tracks overall + per-screen Hitch Time Ratio,
/// janky/frozen frames, and bounded P95/P99 frame durations without background overhead.
final class SmoothnessMonitor: NSObject, @unchecked Sendable {
  private static let maxSampleRing = 512
  private static let frozenThresholdMs = 700.0
  private static let jankGraceMultiplier = 1.15
  private static let maxValidGapSeconds = 2.0

  private final class Bucket {
    var totalFrames: Int = 0
    var jankyFrames: Int = 0
    var frozenFrames: Int = 0
    var hitchMs: Double = 0
    var elapsedSeconds: Double = 0
    var maxFrameMs: Double = 0
    var samples: [Double] = []
    var sampleCursor: Int = 0

    func record(frameMs: Double, budgetMs: Double) {
      totalFrames += 1
      elapsedSeconds += frameMs / 1000.0
      if frameMs > maxFrameMs {
        maxFrameMs = frameMs
      }
      if frameMs > budgetMs * SmoothnessMonitor.jankGraceMultiplier {
        jankyFrames += 1
        hitchMs += max(0, frameMs - budgetMs)
      }
      if frameMs > SmoothnessMonitor.frozenThresholdMs {
        frozenFrames += 1
      }
      if samples.count < SmoothnessMonitor.maxSampleRing {
        samples.append(frameMs)
      } else {
        samples[sampleCursor] = frameMs
        sampleCursor = (sampleCursor + 1) % SmoothnessMonitor.maxSampleRing
      }
    }

    func toDict() -> [String: Any] {
      let sorted = samples.sorted()
      func percentile(_ fraction: Double) -> Double {
        guard !sorted.isEmpty else { return 0 }
        let idx = min(sorted.count - 1, max(0, Int(ceil(Double(sorted.count) * fraction)) - 1))
        return (sorted[idx] * 100.0).rounded() / 100.0
      }
      let jankyPct = totalFrames > 0 ? ((Double(jankyFrames) / Double(totalFrames)) * 10000.0).rounded() / 100.0 : 0.0
      let hitchRatio = elapsedSeconds > 0 ? ((hitchMs / elapsedSeconds) * 100.0).rounded() / 100.0 : 0.0
      return [
        "total_frames": totalFrames,
        "janky_frames": jankyFrames,
        "janky_pct": jankyPct,
        "frozen_frames": frozenFrames,
        "hitch_ms": (hitchMs * 100.0).rounded() / 100.0,
        "elapsed_seconds": (elapsedSeconds * 100.0).rounded() / 100.0,
        "hitch_time_ratio_ms_per_sec": hitchRatio,
        "p95_ms": percentile(0.95),
        "p99_ms": percentile(0.99),
        "max_frame_ms": (maxFrameMs * 100.0).rounded() / 100.0
      ]
    }
  }

  private let lock = NSLock()
  private var displayLink: CADisplayLink?
  private var lastTimestamp: CFTimeInterval = 0
  private var lastBudgetMs: Double = 1000.0 / 60.0
  private var currentScreen: String = "Main"
  private var overall = Bucket()
  private var screens: [String: Bucket] = [:]
  private var observers: [NSObjectProtocol] = []
  private var started = false

  func start() {
    DispatchQueue.main.async { [weak self] in
      guard let self, !self.started else { return }
      self.started = true
      let center = NotificationCenter.default
      self.observers.append(
        center.addObserver(
          forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main
        ) { [weak self] _ in
          self?.resumeDisplayLink()
        }
      )
      self.observers.append(
        center.addObserver(
          forName: UIApplication.willResignActiveNotification, object: nil, queue: .main
        ) { [weak self] _ in
          self?.pauseDisplayLink()
        }
      )
      if UIApplication.shared.applicationState == .active {
        self.resumeDisplayLink()
      }
    }
  }

  func stop() {
    DispatchQueue.main.async { [weak self] in
      guard let self else { return }
      self.pauseDisplayLink()
      for obs in self.observers {
        NotificationCenter.default.removeObserver(obs)
      }
      self.observers.removeAll()
      self.started = false
    }
  }

  func setScreen(_ screen: String) {
    let normalized = screen.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !normalized.isEmpty else { return }
    lock.lock()
    currentScreen = String(normalized.prefix(64))
    lock.unlock()
  }

  func reset() {
    lock.lock()
    overall = Bucket()
    screens.removeAll()
    lastTimestamp = 0
    lock.unlock()
  }

  func snapshotJSON() -> String {
    lock.lock()
    let budgetMs = lastBudgetMs > 0 ? lastBudgetMs : (1000.0 / 60.0)
    let refreshHz = ((1000.0 / budgetMs) * 100.0).rounded() / 100.0
    var screenMap: [String: Any] = [:]
    for (name, bucket) in screens {
      screenMap[name] = bucket.toDict()
    }
    let payload: [String: Any] = [
      "platform": "ios",
      "active_screen": currentScreen,
      "refresh_rate_hz": refreshHz,
      "frame_budget_ms": (budgetMs * 100.0).rounded() / 100.0,
      "overall": overall.toDict(),
      "screens": screenMap
    ]
    lock.unlock()

    guard let data = try? JSONSerialization.data(withJSONObject: payload),
          let text = String(data: data, encoding: .utf8) else {
      return "{}"
    }
    return text
  }

  private func resumeDisplayLink() {
    guard displayLink == nil else { return }
    lastTimestamp = 0
    let link = CADisplayLink(target: self, selector: #selector(handleFrame(_:)))
    link.add(to: .main, forMode: .common)
    displayLink = link
  }

  private func pauseDisplayLink() {
    displayLink?.invalidate()
    displayLink = nil
    lock.lock()
    lastTimestamp = 0
    lock.unlock()
  }

  @objc private func handleFrame(_ link: CADisplayLink) {
    let now = link.timestamp
    let expected = link.targetTimestamp - link.timestamp
    let budgetMs = (expected > 0.002 && expected < 0.1) ? (expected * 1000.0) : (1000.0 / 60.0)

    lock.lock()
    defer { lock.unlock() }
    lastBudgetMs = budgetMs
    guard lastTimestamp > 0 else {
      lastTimestamp = now
      return
    }
    let interval = now - lastTimestamp
    lastTimestamp = now
    guard interval > 0 && interval < Self.maxValidGapSeconds else { return }

    let frameMs = interval * 1000.0
    overall.record(frameMs: frameMs, budgetMs: budgetMs)
    let screenBucket = screens[currentScreen] ?? {
      let bucket = Bucket()
      screens[currentScreen] = bucket
      return bucket
    }()
    screenBucket.record(frameMs: frameMs, budgetMs: budgetMs)
  }
}
