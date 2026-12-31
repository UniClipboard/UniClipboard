import UIKit

/// Shared surface for the image preview, word picker and device list.
@MainActor
final class KeyboardSheet: UIView {
  static func styleButton(_ button: UIButton, primary: Bool) {
    button.translatesAutoresizingMaskIntoConstraints = false
    button.backgroundColor = primary ? KeyboardTheme.accent : KeyboardTheme.fill
    button.tintColor = primary ? KeyboardTheme.onAccent : .label
    button.setTitleColor(button.tintColor, for: .normal)
    button.titleLabel?.font = .systemFont(ofSize: 12.5, weight: .semibold)
    button.titleLabel?.adjustsFontSizeToFitWidth = true
    button.setPreferredSymbolConfiguration(.init(pointSize: 12.5, weight: .semibold), forImageIn: .normal)
    button.layer.cornerRadius = 11
    button.layer.cornerCurve = .continuous
  }

  func install(in host: UIView, content: UIView) {
    translatesAutoresizingMaskIntoConstraints = false
    backgroundColor = KeyboardTheme.glassOverlayBackground
    layer.cornerRadius = 18
    layer.cornerCurve = .continuous
    layer.borderWidth = 0.5
    layer.borderColor = KeyboardTheme.cardBorder.cgColor
    clipsToBounds = true
    host.addSubview(self)

    let blur = UIVisualEffectView(effect: UIBlurEffect(style: .systemThickMaterial))
    blur.frame = bounds
    blur.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    addSubview(blur)
    content.translatesAutoresizingMaskIntoConstraints = false
    addSubview(content)
    NSLayoutConstraint.activate([
      leadingAnchor.constraint(equalTo: host.leadingAnchor, constant: 6),
      trailingAnchor.constraint(equalTo: host.trailingAnchor, constant: -6),
      topAnchor.constraint(equalTo: host.topAnchor, constant: 6),
      bottomAnchor.constraint(equalTo: host.bottomAnchor, constant: -6),
      content.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 14),
      content.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -14),
      content.topAnchor.constraint(equalTo: topAnchor, constant: 12),
      content.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -12)
    ])
  }

  override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
    super.traitCollectionDidChange(previousTraitCollection)
    layer.borderColor = KeyboardTheme.cardBorder.cgColor
  }
}

extension KeyboardSuggestion {
  @MainActor
  func button(insert: @escaping () -> Void) -> UIButton {
    var config = UIButton.Configuration.plain()
    config.title = value
    config.image = UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 12))
    config.imagePadding = 4
    config.baseForegroundColor = KeyboardTheme.accent
    config.background.backgroundColor = KeyboardTheme.fill
    config.cornerStyle = .capsule
    config.imageColorTransformer = UIConfigurationColorTransformer { _ in KeyboardTheme.tintText }
    config.titleLineBreakMode = .byTruncatingTail
    config.contentInsets = NSDirectionalEdgeInsets(top: 7, leading: 6, bottom: 7, trailing: 6)
    config.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { attributes in
      var result = attributes
      result.font = .systemFont(ofSize: 13, weight: .medium)
      return result
    }
    let button = UIButton(configuration: config, primaryAction: UIAction { _ in insert() })
    button.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
    button.accessibilityLabel = value
    return button
  }
}
