import UIKit

@MainActor
final class RailItemButton: UIControl {
  private let iconView = UIImageView()
  private let titleLabel = UILabel()
  private let badgeLabel = UILabel()
  private let statusDot = UIView()
  private var isCurrentlySelected = false

  override init(frame: CGRect) {
    super.init(frame: frame)
    translatesAutoresizingMaskIntoConstraints = false
    layer.cornerRadius = 11
    layer.cornerCurve = .continuous

    iconView.translatesAutoresizingMaskIntoConstraints = false
    iconView.contentMode = .scaleAspectFit
    iconView.preferredSymbolConfiguration = UIImage.SymbolConfiguration(pointSize: 13.5, weight: .semibold)

    titleLabel.translatesAutoresizingMaskIntoConstraints = false
    titleLabel.font = .systemFont(ofSize: 9, weight: .semibold)
    titleLabel.textAlignment = .center

    badgeLabel.translatesAutoresizingMaskIntoConstraints = false
    badgeLabel.font = .systemFont(ofSize: 8.5, weight: .bold)
    badgeLabel.textAlignment = .center
    badgeLabel.layer.cornerRadius = 6.5
    badgeLabel.clipsToBounds = true
    badgeLabel.isHidden = true

    statusDot.translatesAutoresizingMaskIntoConstraints = false
    statusDot.layer.cornerRadius = 3
    statusDot.layer.borderWidth = 1.2
    statusDot.layer.borderColor = KeyboardTheme.cardBackground.cgColor
    statusDot.isHidden = true

    let stack = UIStackView(arrangedSubviews: [iconView, titleLabel])
    stack.axis = .vertical
    stack.alignment = .center
    stack.spacing = 2
    stack.isUserInteractionEnabled = false
    stack.translatesAutoresizingMaskIntoConstraints = false
    addSubview(stack)
    addSubview(badgeLabel)
    addSubview(statusDot)

    let buttonHeight = heightAnchor.constraint(equalToConstant: KeyboardLayoutMetrics.railButtonSize.height)
    buttonHeight.priority = .required - 1
    NSLayoutConstraint.activate([
      widthAnchor.constraint(equalToConstant: KeyboardLayoutMetrics.railButtonSize.width),
      buttonHeight,
      stack.centerXAnchor.constraint(equalTo: centerXAnchor),
      stack.centerYAnchor.constraint(equalTo: centerYAnchor),
      iconView.heightAnchor.constraint(equalToConstant: 16),

      badgeLabel.topAnchor.constraint(equalTo: topAnchor, constant: 2),
      badgeLabel.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -2),
      badgeLabel.widthAnchor.constraint(greaterThanOrEqualToConstant: 13),
      badgeLabel.heightAnchor.constraint(equalToConstant: 13),

      statusDot.topAnchor.constraint(equalTo: topAnchor, constant: 5),
      statusDot.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -5),
      statusDot.widthAnchor.constraint(equalToConstant: 6),
      statusDot.heightAnchor.constraint(equalToConstant: 6)
    ])
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  override var isHighlighted: Bool {
    didSet {
      UIView.animate(withDuration: 0.1) {
        self.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.93, y: 0.93) : .identity
        if !self.isCurrentlySelected {
          self.backgroundColor = self.isHighlighted ? KeyboardTheme.fill : .clear
        }
      }
    }
  }

  func configure(
    symbol: String,
    title: String,
    selected: Bool,
    badgeCount: Int,
    statusDotColor: UIColor?
  ) {
    isCurrentlySelected = selected
    iconView.image = UIImage(systemName: symbol)
    titleLabel.text = title
    accessibilityLabel = title
    accessibilityTraits = selected ? [.button, .selected] : [.button]

    backgroundColor = .clear
    let foreground: UIColor = selected ? KeyboardTheme.onAccent : .secondaryLabel
    iconView.tintColor = foreground
    titleLabel.textColor = foreground

    if badgeCount > 0 {
      badgeLabel.isHidden = false
      badgeLabel.text = badgeCount > 9 ? "9+" : "\(badgeCount)"
      badgeLabel.backgroundColor = selected ? KeyboardTheme.onAccent : KeyboardTheme.tintPin
      badgeLabel.textColor = selected ? KeyboardTheme.accent : .white
    } else {
      badgeLabel.isHidden = true
    }

    if let dotColor = statusDotColor {
      statusDot.isHidden = false
      statusDot.backgroundColor = dotColor
      statusDot.layer.borderColor = KeyboardTheme.cardBackground.cgColor
    } else {
      statusDot.isHidden = true
    }
  }

  func setSpinning(_ spinning: Bool) {
    let key = "unic.spin"
    if spinning {
      guard iconView.layer.animation(forKey: key) == nil else { return }
      let anim = CABasicAnimation(keyPath: "transform.rotation.z")
      anim.toValue = Double.pi * 2
      anim.duration = 0.85
      anim.repeatCount = .infinity
      iconView.layer.add(anim, forKey: key)
    } else {
      iconView.layer.removeAnimation(forKey: key)
    }
  }
}
