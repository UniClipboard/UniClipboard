import UIKit

/// In-keyboard Liquid Glass full-content preview sheet triggered by long-pressing an image.
@MainActor
final class KeyboardPreviewOverlayView: UIView {
  var onClose: (() -> Void)?
  var onTogglePin: ((KeyboardClipItem) -> Void)?
  var onPrimaryAction: ((KeyboardClipItem) -> Void)?

  private let sheetContainer = KeyboardSheet()
  private let metaLabel = UILabel()
  private let pinnedBadge = UILabel()
  private let closeButton = UIButton(type: .system)
  private let imagePreviewContainer = UIView()
  private let imagePreviewView = UIImageView()
  private let imageMetaLabel = UILabel()
  private let pinButton = UIButton(type: .system)
  private let primaryButton = UIButton(type: .system)

  private var currentItem: KeyboardClipItem?

  override init(frame: CGRect) {
    super.init(frame: frame)
    isHidden = true
    buildHierarchy()
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  func present(item: KeyboardClipItem, image: UIImage?, allowsPinning: Bool, strings: KeyboardStrings) {
    currentItem = item
    metaLabel.text = "\(item.deviceName) · \(strings.relativeTime(fromMs: item.createdAtMs))"
    pinnedBadge.isHidden = !item.pinned
    pinnedBadge.text = "★ \(strings.pinnedTag)"

    imagePreviewView.image = image ?? UIImage(systemName: "photo")
    imagePreviewView.contentMode = image != nil ? .scaleAspectFit : .center
    let meta = item.imageMeta.map { "\(item.title) · \($0)" } ?? item.title
    imageMetaLabel.text = meta
    primaryButton.setTitle(" \(strings.copyImage)", for: .normal)
    primaryButton.setImage(
      UIImage(systemName: "photo", withConfiguration: UIImage.SymbolConfiguration(pointSize: 12.5, weight: .semibold)),
      for: .normal
    )

    pinButton.isHidden = !allowsPinning
    pinButton.setTitle(" \(item.pinned ? strings.unpin : strings.pin)", for: .normal)
    pinButton.setImage(
      UIImage(
        systemName: item.pinned ? "pin.slash" : "pin",
        withConfiguration: UIImage.SymbolConfiguration(pointSize: 12.5, weight: .semibold)),
      for: .normal
    )

    isHidden = false
    sheetContainer.alpha = 0
    sheetContainer.transform = CGAffineTransform(scaleX: 0.96, y: 0.96)
    UIView.animate(withDuration: 0.16, delay: 0, options: [.curveEaseOut]) {
      self.sheetContainer.alpha = 1
      self.sheetContainer.transform = .identity
    }
  }

  func dismiss() {
    guard !isHidden else { return }
    currentItem = nil
    UIView.animate(withDuration: 0.12, animations: {
      self.sheetContainer.alpha = 0
      self.sheetContainer.transform = CGAffineTransform(scaleX: 0.97, y: 0.97)
    }, completion: { _ in
      self.isHidden = true
      self.sheetContainer.transform = .identity
    })
  }

  private func buildHierarchy() {
    translatesAutoresizingMaskIntoConstraints = false
    backgroundColor = .clear

    let headerStack = makeHeader()

    let contentSlot = makeContentSlot()

    KeyboardSheet.styleButton(pinButton, primary: false)
    pinButton.addTarget(self, action: #selector(handlePin), for: .touchUpInside)

    KeyboardSheet.styleButton(primaryButton, primary: true)
    primaryButton.addTarget(self, action: #selector(handlePrimary), for: .touchUpInside)

    let actionStack = UIStackView(arrangedSubviews: [pinButton, primaryButton])
    actionStack.axis = .horizontal
    actionStack.distribution = .fillEqually
    actionStack.spacing = 8
    actionStack.translatesAutoresizingMaskIntoConstraints = false

    let root = UIStackView(arrangedSubviews: [headerStack, contentSlot, actionStack])
    root.axis = .vertical
    root.spacing = 10
    root.translatesAutoresizingMaskIntoConstraints = false
    sheetContainer.install(in: self, content: root)

    NSLayoutConstraint.activate([
      closeButton.widthAnchor.constraint(equalToConstant: 26),
      closeButton.heightAnchor.constraint(equalToConstant: 26),

      imagePreviewContainer.leadingAnchor.constraint(equalTo: contentSlot.leadingAnchor),
      imagePreviewContainer.trailingAnchor.constraint(equalTo: contentSlot.trailingAnchor),
      imagePreviewContainer.topAnchor.constraint(equalTo: contentSlot.topAnchor),
      imagePreviewContainer.bottomAnchor.constraint(equalTo: contentSlot.bottomAnchor),

      imagePreviewView.leadingAnchor.constraint(equalTo: imagePreviewContainer.leadingAnchor),
      imagePreviewView.trailingAnchor.constraint(equalTo: imagePreviewContainer.trailingAnchor),
      imagePreviewView.topAnchor.constraint(equalTo: imagePreviewContainer.topAnchor),
      imagePreviewView.bottomAnchor.constraint(equalTo: imageMetaLabel.topAnchor, constant: -6),

      imageMetaLabel.leadingAnchor.constraint(equalTo: imagePreviewContainer.leadingAnchor),
      imageMetaLabel.trailingAnchor.constraint(equalTo: imagePreviewContainer.trailingAnchor),
      imageMetaLabel.bottomAnchor.constraint(equalTo: imagePreviewContainer.bottomAnchor),

      actionStack.heightAnchor.constraint(equalToConstant: 36)
    ])
  }

  @objc private func handleClose() { onClose?() }
  @objc private func handlePin() {
    guard let item = currentItem else { return }
    onTogglePin?(item)
  }
  @objc private func handlePrimary() {
    guard let item = currentItem else { return }
    onPrimaryAction?(item)
  }

  private func makeHeader() -> UIStackView {
    metaLabel.font = .systemFont(ofSize: 11, weight: .semibold)
    metaLabel.textColor = .secondaryLabel
    metaLabel.lineBreakMode = .byTruncatingTail

    pinnedBadge.font = .systemFont(ofSize: 11, weight: .semibold)
    pinnedBadge.textColor = KeyboardTheme.tintPin

    closeButton.translatesAutoresizingMaskIntoConstraints = false
    closeButton.setImage(
      UIImage(systemName: "xmark", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .bold)),
      for: .normal
    )
    closeButton.tintColor = .label
    closeButton.backgroundColor = KeyboardTheme.fill
    closeButton.layer.cornerRadius = 13
    closeButton.addTarget(self, action: #selector(handleClose), for: .touchUpInside)

    let headerStack = UIStackView(arrangedSubviews: [metaLabel, pinnedBadge, UIView(), closeButton])
    headerStack.axis = .horizontal
    headerStack.alignment = .center
    headerStack.spacing = 6
    headerStack.translatesAutoresizingMaskIntoConstraints = false
    return headerStack
  }

  private func makeContentSlot() -> UIView {
    imagePreviewContainer.translatesAutoresizingMaskIntoConstraints = false
    imagePreviewView.translatesAutoresizingMaskIntoConstraints = false
    imagePreviewView.layer.cornerRadius = 12
    imagePreviewView.layer.cornerCurve = .continuous
    imagePreviewView.clipsToBounds = true
    imagePreviewView.tintColor = .secondaryLabel
    imageMetaLabel.translatesAutoresizingMaskIntoConstraints = false
    imageMetaLabel.font = .systemFont(ofSize: 11)
    imageMetaLabel.textColor = .secondaryLabel
    imageMetaLabel.textAlignment = .center
    imageMetaLabel.lineBreakMode = .byTruncatingMiddle
    imagePreviewContainer.addSubview(imagePreviewView)
    imagePreviewContainer.addSubview(imageMetaLabel)

    let contentSlot = UIView()
    contentSlot.translatesAutoresizingMaskIntoConstraints = false
    contentSlot.addSubview(imagePreviewContainer)
    return contentSlot
  }
}
