import UIKit

/// 2-column visual media grid tile shown when rail filter == `.image`.
@MainActor
final class KeyboardImageTileCell: UICollectionViewCell {
  static let reuseIdentifier = "KeyboardImageTileCell"

  private let container = UIView()
  private let imageView = UIImageView()
  private let gradientLayer = CAGradientLayer()
  private let badgeLabel = PaddingPillLabel()
  private let nameLabel = UILabel()
  private let metaLabel = UILabel()

  override init(frame: CGRect) {
    super.init(frame: frame)
    buildHierarchy()
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  override var isHighlighted: Bool {
    didSet {
      UIView.animate(withDuration: 0.1) {
        self.container.transform = self.isHighlighted ? CGAffineTransform(scaleX: 0.96, y: 0.96) : .identity
      }
    }
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    gradientLayer.frame = CGRect(x: 0, y: container.bounds.height - 46, width: container.bounds.width, height: 46)
  }

  override func prepareForReuse() {
    super.prepareForReuse()
    imageView.image = nil
  }

  func configure(item: KeyboardClipItem, isActed: Bool, strings: KeyboardStrings, thumbnail: UIImage?) {
    imageView.image = thumbnail ?? UIImage(systemName: "photo")
    imageView.contentMode = thumbnail != nil ? .scaleAspectFill : .center
    imageView.tintColor = .secondaryLabel

    badgeLabel.text = isActed ? "✓ \(strings.copiedBadge)" : strings.tapToCopyImage
    badgeLabel.backgroundColor = isActed ? KeyboardTheme.tintGreen : UIColor.black.withAlphaComponent(0.55)

    nameLabel.text = item.title
    metaLabel.text = "\(item.deviceName) · \(strings.relativeTime(fromMs: item.createdAtMs))"
  }

  private func buildHierarchy() {
    container.translatesAutoresizingMaskIntoConstraints = false
    container.layer.cornerRadius = 14
    container.layer.cornerCurve = .continuous
    container.layer.borderWidth = 0.5
    container.layer.borderColor = KeyboardTheme.cardBorder.cgColor
    container.backgroundColor = KeyboardTheme.fill
    container.clipsToBounds = true
    contentView.addSubview(container)

    imageView.translatesAutoresizingMaskIntoConstraints = false
    imageView.clipsToBounds = true
    container.addSubview(imageView)

    gradientLayer.colors = [UIColor.clear.cgColor, UIColor.black.withAlphaComponent(0.72).cgColor]
    gradientLayer.locations = [0, 1]
    container.layer.addSublayer(gradientLayer)

    badgeLabel.translatesAutoresizingMaskIntoConstraints = false
    badgeLabel.font = .systemFont(ofSize: 9.5, weight: .semibold)
    badgeLabel.textColor = .white
    container.addSubview(badgeLabel)

    nameLabel.font = .systemFont(ofSize: 11, weight: .semibold)
    nameLabel.textColor = .white
    nameLabel.lineBreakMode = .byTruncatingTail

    metaLabel.font = .systemFont(ofSize: 9.5, weight: .regular)
    metaLabel.textColor = UIColor.white.withAlphaComponent(0.82)
    metaLabel.lineBreakMode = .byTruncatingTail

    let footStack = UIStackView(arrangedSubviews: [nameLabel, metaLabel])
    footStack.axis = .vertical
    footStack.spacing = 1
    footStack.translatesAutoresizingMaskIntoConstraints = false
    container.addSubview(footStack)

    NSLayoutConstraint.activate([
      container.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
      container.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
      container.topAnchor.constraint(equalTo: contentView.topAnchor),
      container.bottomAnchor.constraint(equalTo: contentView.bottomAnchor),

      imageView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
      imageView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
      imageView.topAnchor.constraint(equalTo: container.topAnchor),
      imageView.bottomAnchor.constraint(equalTo: container.bottomAnchor),

      badgeLabel.topAnchor.constraint(equalTo: container.topAnchor, constant: 6),
      badgeLabel.trailingAnchor.constraint(equalTo: container.trailingAnchor, constant: -6),

      footStack.leadingAnchor.constraint(equalTo: container.leadingAnchor, constant: 8),
      footStack.trailingAnchor.constraint(equalTo: container.trailingAnchor, constant: -8),
      footStack.bottomAnchor.constraint(equalTo: container.bottomAnchor, constant: -6)
    ])
  }
}

final class PaddingPillLabel: UILabel {
  private let insets = UIEdgeInsets(top: 1.5, left: 6, bottom: 1.5, right: 6)

  override init(frame: CGRect) {
    super.init(frame: frame)
    clipsToBounds = true
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  override func drawText(in rect: CGRect) {
    super.drawText(in: rect.inset(by: insets))
  }

  override var intrinsicContentSize: CGSize {
    let base = super.intrinsicContentSize
    return CGSize(width: base.width + insets.left + insets.right, height: base.height + insets.top + insets.bottom)
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    layer.cornerRadius = bounds.height / 2
  }
}
