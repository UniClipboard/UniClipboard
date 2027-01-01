import UIKit

enum KeyboardSendDeviceState: Equatable {
  case waiting
  case sending(progressPercent: Int?)
  case delivered
  case offline
  case failed

  var isActive: Bool {
    switch self {
    case .waiting, .sending: return true
    case .delivered, .offline, .failed: return false
    }
  }
}

struct KeyboardSendDeviceStatus: Equatable, Identifiable {
  let id: String
  let name: String
  let state: KeyboardSendDeviceState
}

enum KeyboardSendOverallPhase: Equatable {
  case connecting
  case sending
  case delivered
  case partial
}

struct KeyboardSendBatchState: Equatable {
  let historyID: String
  let clipTitle: String
  let devices: [KeyboardSendDeviceStatus]
  let lastHighlightText: String?
  let isConnectingOnly: Bool

  var totalCount: Int { devices.count }
  var deliveredCount: Int { devices.filter { $0.state == .delivered }.count }
  var failedCount: Int { devices.filter { $0.state == .failed }.count }
  var offlineCount: Int { devices.filter { $0.state == .offline }.count }
  var activeCount: Int { devices.filter { $0.state.isActive }.count }

  var overall: KeyboardSendOverallPhase {
    if isConnectingOnly || (totalCount > 0 && devices.allSatisfy { $0.state == .waiting }) {
      return .connecting
    }
    if activeCount > 0 {
      return .sending
    }
    if totalCount > 0 && deliveredCount == totalCount {
      return .delivered
    }
    return .partial
  }
}

/// Scheme A: Coalesced Dynamic Pill anchored above the bottom edit bar.
/// Aggregates multi-device send progress into a single in-place morphing pill
/// with an expandable per-device status popover and single-device retry.
@MainActor
final class KeyboardSendStatusPillView: UIView {
  var onRetryDevice: ((String, String) -> Void)?

  private(set) var isExpanded = false
  private(set) var isShowingBatch = false
  private var currentBatch: KeyboardSendBatchState?
  private var currentStrings = KeyboardStrings()
  private var autoHideTask: Task<Void, Never>?
  private var temporarilySuppressed = false

  // Popover (above pill)
  let popoverContainer = UIView()
  let popoverBlur = UIVisualEffectView(effect: UIBlurEffect(style: .systemChromeMaterial))
  let popoverHeaderTitle = UILabel()
  let popoverCloseButton = UIButton(type: .system)
  let popoverScroll = UIScrollView()
  let popoverRowsStack = UIStackView()
  var popoverScrollHeightConstraint: NSLayoutConstraint?

  // Floating pill
  let pillControl = UIControl()
  let pillStack = UIStackView()
  let spinner = UIActivityIndicatorView(style: .medium)
  let statusIcon = UIImageView()
  let titleLabel = UILabel()
  let subLabel = UILabel()
  let dotsContainer = UIView()
  let dotsStack = UIStackView()
  let chevronIcon = UIImageView()

  override init(frame: CGRect) {
    super.init(frame: frame)
    translatesAutoresizingMaskIntoConstraints = false
    isHidden = true
    buildHierarchy()
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  /// Pass through all touches outside the pill and visible popover so underlying clip cards remain tappable.
  override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
    guard !isHidden, alpha > 0.01 else { return nil }
    if !popoverContainer.isHidden {
      let popPoint = convert(point, to: popoverContainer)
      if popoverContainer.bounds.contains(popPoint) {
        return popoverContainer.hitTest(popPoint, with: event)
      }
    }
    if !pillControl.isHidden {
      let pillPoint = convert(point, to: pillControl)
      if pillControl.bounds.contains(pillPoint) {
        return pillControl.hitTest(pillPoint, with: event)
      }
    }
    return nil
  }

  func update(batch: KeyboardSendBatchState, strings: KeyboardStrings) {
    currentStrings = strings
    let wasVisible = isShowingBatch && !isHidden
    let isNewHistory = currentBatch?.historyID != batch.historyID
    currentBatch = batch
    isShowingBatch = true

    if isNewHistory && isExpanded {
      setExpanded(false, animated: false)
    }

    renderPill(batch: batch, strings: strings)
    if isExpanded {
      renderPopoverRows(batch: batch, strings: strings)
    }

    if !wasVisible {
      isHidden = false
      if !temporarilySuppressed {
        pillControl.alpha = 0
        pillControl.transform = CGAffineTransform(translationX: 0, y: 6).scaledBy(x: 0.95, y: 0.95)
        UIView.animate(withDuration: 0.2, delay: 0, usingSpringWithDamping: 0.86, initialSpringVelocity: 0.4) {
          self.pillControl.alpha = 1
          self.pillControl.transform = .identity
        }
      }
    } else if !temporarilySuppressed {
      UIView.animate(withDuration: 0.16) {
        self.pillControl.alpha = 1
        self.pillControl.transform = .identity
        self.layoutIfNeeded()
      }
    }

    scheduleAutoHideIfNeeded(for: batch)
  }

  func dismiss(animated: Bool = true) {
    autoHideTask?.cancel()
    autoHideTask = nil
    isShowingBatch = false
    currentBatch = nil
    setExpanded(false, animated: false)
    guard !isHidden else { return }
    if animated {
      UIView.animate(withDuration: 0.18, animations: {
        self.pillControl.alpha = 0
        self.pillControl.transform = CGAffineTransform(translationX: 0, y: 5)
      }, completion: { _ in
        if !self.isShowingBatch {
          self.isHidden = true
          self.pillControl.transform = .identity
        }
      })
    } else {
      isHidden = true
      pillControl.alpha = 0
      pillControl.transform = .identity
    }
  }

  func collapse() {
    guard isExpanded else { return }
    setExpanded(false, animated: true)
    if let batch = currentBatch {
      scheduleAutoHideIfNeeded(for: batch)
    }
  }

  /// Temporarily fades the pill while an ordinary one-off toast (e.g. Inserted / Received) is shown
  /// so at most one capsule ever appears above the edit bar.
  func setTemporarilySuppressed(_ suppressed: Bool) {
    temporarilySuppressed = suppressed
    guard isShowingBatch, !isHidden else { return }
    if suppressed && isExpanded {
      setExpanded(false, animated: false)
    }
    UIView.animate(withDuration: 0.14) {
      self.pillControl.alpha = suppressed ? 0 : 1
    }
  }

  private func setExpanded(_ expand: Bool, animated: Bool) {
    guard isExpanded != expand else { return }
    isExpanded = expand
    if expand {
      autoHideTask?.cancel()
      autoHideTask = nil
      if let batch = currentBatch {
        renderPopoverRows(batch: batch, strings: currentStrings)
      }
      popoverContainer.isHidden = false
      if animated {
        popoverContainer.alpha = 0
        popoverContainer.transform = CGAffineTransform(translationX: 0, y: 6).scaledBy(x: 0.96, y: 0.96)
        UIView.animate(withDuration: 0.2, delay: 0, usingSpringWithDamping: 0.88, initialSpringVelocity: 0.3) {
          self.popoverContainer.alpha = 1
          self.popoverContainer.transform = .identity
          self.chevronIcon.transform = CGAffineTransform(rotationAngle: .pi)
        }
      } else {
        popoverContainer.alpha = 1
        popoverContainer.transform = .identity
        chevronIcon.transform = CGAffineTransform(rotationAngle: .pi)
      }
    } else {
      if animated {
        UIView.animate(withDuration: 0.14, animations: {
          self.popoverContainer.alpha = 0
          self.popoverContainer.transform = CGAffineTransform(translationX: 0, y: 6).scaledBy(x: 0.96, y: 0.96)
          self.chevronIcon.transform = .identity
        }, completion: { _ in
          if !self.isExpanded {
            self.popoverContainer.isHidden = true
            self.popoverContainer.transform = .identity
          }
        })
      } else {
        popoverContainer.isHidden = true
        popoverContainer.alpha = 0
        popoverContainer.transform = .identity
        chevronIcon.transform = .identity
      }
    }
  }

  private func scheduleAutoHideIfNeeded(for batch: KeyboardSendBatchState) {
    autoHideTask?.cancel()
    autoHideTask = nil
    guard !isExpanded else { return }

    let delayMs: Int
    switch batch.overall {
    case .connecting, .sending:
      return
    case .delivered:
      delayMs = 1900
    case .partial:
      delayMs = 4800
    }

    let expectedID = batch.historyID
    autoHideTask = Task { @MainActor [weak self] in
      try? await Task.sleep(for: .milliseconds(delayMs))
      guard let self, !Task.isCancelled, !self.isExpanded, self.currentBatch?.historyID == expectedID else { return }
      self.dismiss(animated: true)
    }
  }

  @objc func handlePillTap() {
    guard currentBatch != nil else { return }
    setExpanded(!isExpanded, animated: true)
    if !isExpanded, let batch = currentBatch {
      scheduleAutoHideIfNeeded(for: batch)
    }
  }

  @objc func handleCollapseTap() {
    collapse()
  }

  override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
    super.traitCollectionDidChange(previousTraitCollection)
    popoverContainer.layer.borderColor = KeyboardTheme.cardBorder.cgColor
    spinner.color = KeyboardTheme.onAccent
    dotsContainer.backgroundColor = KeyboardTheme.onAccent.withAlphaComponent(0.14)
    chevronIcon.tintColor = KeyboardTheme.onAccent.withAlphaComponent(0.66)
    subLabel.textColor = KeyboardTheme.onAccent.withAlphaComponent(0.68)
  }

}
