import UIKit

/// Keep the button and its hit area in place for the entire transfer.
@MainActor
final class KeyboardDeviceButton: UIButton {
  private let icon = UIImageView()
  private let spinner = UIActivityIndicatorView(style: .medium)
  private let track = CAShapeLayer()
  private let ring = CAShapeLayer()
  private let strings: KeyboardStrings
  private(set) var target: ExtensionDevice

  init(target: ExtensionDevice, strings: KeyboardStrings) {
    self.target = target
    self.strings = strings
    super.init(frame: .zero)
    var config = UIButton.Configuration.plain()
    config.background.backgroundColor = KeyboardTheme.fill
    config.background.cornerRadius = 12
    config.cornerStyle = .fixed
    config.contentInsets = .init(top: 4, leading: 45, bottom: 4, trailing: 8)
    config.titleAlignment = .leading
    config.titleLineBreakMode = .byTruncatingTail
    config.subtitleLineBreakMode = .byTruncatingTail
    config.titlePadding = 3
    configuration = config
    contentHorizontalAlignment = .leading

    icon.contentMode = .scaleAspectFit
    icon.translatesAutoresizingMaskIntoConstraints = false
    addSubview(icon)
    spinner.translatesAutoresizingMaskIntoConstraints = false
    spinner.color = KeyboardTheme.accent
    addSubview(spinner)
    NSLayoutConstraint.activate([
      icon.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 9),
      icon.centerYAnchor.constraint(equalTo: centerYAnchor),
      icon.widthAnchor.constraint(equalToConstant: 27),
      icon.heightAnchor.constraint(equalToConstant: 24),
      spinner.centerXAnchor.constraint(equalTo: icon.centerXAnchor),
      spinner.centerYAnchor.constraint(equalTo: icon.centerYAnchor)
    ])
    let circle = UIBezierPath(arcCenter: CGPoint(x: 13.5, y: 12), radius: 10,
                              startAngle: -.pi / 2, endAngle: 1.5 * .pi, clockwise: true)
    for layer in [track, ring] {
      layer.path = circle.cgPath
      layer.fillColor = nil
      layer.lineWidth = 2.5
      layer.lineCap = .round
      icon.layer.addSublayer(layer)
    }
    updateColors()
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError() }

  override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
    super.traitCollectionDidChange(previousTraitCollection)
    updateColors()
  }

  private func updateColors() {
    track.strokeColor = KeyboardTheme.separator.cgColor
    ring.strokeColor = KeyboardTheme.accent.cgColor
  }

  func render(target: ExtensionDevice, state: ShareDelivery?) {
    self.target = target
    let style = presentation(for: target, state: state)
    let (label, symbol, tint) = (style.label, style.symbol, style.tint)
    let (dot, fraction) = (style.dot, style.fraction)
    // Keep terminal results readable without applying UIButton's disabled tint.
    isUserInteractionEnabled = state?.retryable ?? true
    accessibilityTraits = isUserInteractionEnabled ? .button : [.button, .notEnabled]
    accessibilityLabel = target.name
    accessibilityValue = label
    icon.tintColor = tint
    icon.image = symbol.flatMap {
      UIImage(systemName: $0, withConfiguration: UIImage.SymbolConfiguration(pointSize: 17, weight: .medium))
    }
    if symbol == nil && fraction == nil { spinner.startAnimating() } else { spinner.stopAnimating() }
    CATransaction.begin()
    CATransaction.setDisableActions(true)
    track.isHidden = fraction == nil
    ring.isHidden = fraction == nil
    ring.strokeEnd = CGFloat(fraction ?? 0)
    CATransaction.commit()

    var config = configuration
    config?.attributedTitle = AttributedString(target.name, attributes: AttributeContainer()
      .font(.systemFont(ofSize: 13, weight: .semibold)).foregroundColor(KeyboardTheme.accent))
    var subtitle = AttributedString()
    if let dot {
      subtitle = AttributedString(
        "●  ", attributes: AttributeContainer().font(.systemFont(ofSize: 9)).foregroundColor(dot))
    }
    subtitle += AttributedString(label, attributes: AttributeContainer()
      .font(.systemFont(ofSize: 11, weight: state == nil ? .regular : .medium))
      .foregroundColor(state?.retryable == true ? .systemRed : .secondaryLabel))
    config?.attributedSubtitle = subtitle
    configuration = config
  }

  private struct Presentation {
    let label: String
    var symbol: String?
    var tint = KeyboardTheme.accent
    var dot: UIColor?
    var fraction: Double?
  }

  private func presentation(for target: ExtensionDevice, state: ShareDelivery?) -> Presentation {
    guard let state else { return idle(target) }
    switch state {
    case .preparing: return Presentation(label: strings.sending)
    case .connecting: return Presentation(label: strings.connecting)
    case .queued: return Presentation(label: strings.queued)
    case .sending(let value): return Presentation(label: strings.transferProgress(value), fraction: value)
    case .confirming: return Presentation(label: strings.confirming)
    case .received:
      return Presentation(label: strings.received, symbol: "checkmark.circle.fill", tint: KeyboardTheme.tintGreen)
    case .stored:
      return Presentation(label: strings.stored, symbol: "cloud.fill", tint: KeyboardTheme.tintText)
    default: return failure(state)
    }
  }

  private func failure(_ state: ShareDelivery) -> Presentation {
    switch state {
    case .failed, .timedOut, .unavailable:
      return Presentation(label: state == .unavailable ? strings.unavailableRetry : strings.failedRetry,
                          symbol: "arrow.clockwise.circle.fill", tint: .systemRed)
    case .unconfirmed, .stopped:
      return Presentation(label: strings.unconfirmed, symbol: "questionmark.circle", tint: KeyboardTheme.tintAmber)
    case .unsupported:
      return Presentation(label: strings.unsupported, symbol: "exclamationmark.circle", tint: KeyboardTheme.tintAmber)
    default:
      let label = state == .tooLarge ? strings.tooLarge : (state == .declined ? strings.declined : strings.notStarted)
      return Presentation(label: label, symbol: "exclamationmark.circle", tint: .systemRed)
    }
  }

  private func idle(_ target: ExtensionDevice) -> Presentation {
    let label: String
    let symbol: String
    let dot: UIColor
    switch target.kind {
    case "phone": symbol = "iphone"
    case "tablet": symbol = "ipad"
    case "computer": symbol = "laptopcomputer"
    default: symbol = "display"
    }
    switch target.connection {
    case .online: (label, dot) = (strings.online, KeyboardTheme.tintGreen)
    case .connecting: (label, dot) = (strings.connecting, KeyboardTheme.tintAmber)
    case .offline: (label, dot) = (strings.offline, .tertiaryLabel)
    case .unknown: (label, dot) = (strings.unknown, .tertiaryLabel)
    case .paused: (label, dot) = (strings.paused, .tertiaryLabel)
    case .noPath: (label, dot) = (strings.noPath, .tertiaryLabel)
    }
    return Presentation(label: label, symbol: symbol, dot: dot)
  }
}
