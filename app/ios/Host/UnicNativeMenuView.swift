import UIKit

/// Transparent window-level shield inserted strictly above the root container
/// and strictly below UIKit's `_UIContextMenuContainerView` while a pull-down `UIMenu` is open.
/// Absorbs the dismissal tap UIKit forwards on outside taps so underlying cards
/// never receive a pass-through press.
private final class MenuDismissShieldView: UIView {
  override init(frame: CGRect) {
    super.init(frame: frame)
    backgroundColor = .clear
    isUserInteractionEnabled = true
    autoresizingMask = [.flexibleWidth, .flexibleHeight]
  }

  required init?(coder: NSCoder) {
    fatalError("init(coder:) has not been implemented")
  }

  override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {}
  override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {}
  override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {}
  override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {}
}

private final class MenuAnchorButton: UIButton {

  private weak var shieldView: MenuDismissShieldView?
  private var shieldToken: UInt64 = 0

  override init(frame: CGRect) {
    super.init(frame: frame)
    showsMenuAsPrimaryAction = true
    isAccessibilityElement = true
    accessibilityTraits = .button
  }

  required init?(coder: NSCoder) {
    fatalError("init(coder:) has not been implemented")
  }

  deinit {
    removeShieldImmediately()
  }

  override func didMoveToWindow() {
    super.didMoveToWindow()
    if window == nil {
      removeShieldImmediately()
    }
  }

  override func contextMenuInteraction(
    _ interaction: UIContextMenuInteraction,
    willDisplayMenuFor configuration: UIContextMenuConfiguration,
    animator: (any UIContextMenuInteractionAnimating)?
  ) {
    super.contextMenuInteraction(interaction, willDisplayMenuFor: configuration, animator: animator)
    installShield()
  }

  override func contextMenuInteraction(
    _ interaction: UIContextMenuInteraction,
    willEndFor configuration: UIContextMenuConfiguration,
    animator: (any UIContextMenuInteractionAnimating)?
  ) {
    super.contextMenuInteraction(interaction, willEndFor: configuration, animator: animator)
    let token = shieldToken
    if let animator {
      animator.addCompletion { [weak self] in
        self?.removeShield(ifTokenMatches: token)
      }
      // Safety upper bound in case a dismissal animator never invokes completion.
      DispatchQueue.main.asyncAfter(deadline: .now() + 0.65) { [weak self] in
        self?.removeShield(ifTokenMatches: token)
      }
    } else {
      // Keep the shield alive across the current touch sequence before removing.
      DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in
        self?.removeShield(ifTokenMatches: token)
      }
    }
  }

  private func installShield() {
    removeShieldImmediately()
    guard let window else { return }

    // Find the direct subview of `window` containing this button (the root or transition view)
    // so the shield sits strictly above the application content and strictly
    // below UIKit's context menu container.
    var container: UIView = self
    while let parent = container.superview, parent !== window {
      container = parent
    }

    let shield = MenuDismissShieldView(frame: window.bounds)
    if container.superview === window {
      window.insertSubview(shield, aboveSubview: container)
    } else {
      window.addSubview(shield)
    }
    shieldToken &+= 1
    shieldView = shield
  }

  private func removeShield(ifTokenMatches token: UInt64) {
    guard token == shieldToken else { return }
    removeShieldImmediately()
  }

  private func removeShieldImmediately() {
    shieldView?.removeFromSuperview()
    shieldView = nil
  }
}

/// Native iOS 26 header actions: two detached 44×44 Liquid Glass circular buttons
/// (`Search` and `More` pull-down `UIMenu`) backed by `UIButton.Configuration.glass()`.
/// The `⋯` circle natively morphs into the expanding `UIMenu` bubble and collapses back
/// into place while `Search` stays untouched beside it and `MenuDismissShieldView` prevents
/// outside-tap pass-through to underlying cards.
public final class UnicNativeMenuView: UIView {
  var onPressSearch: (() -> Void)?

  private let searchButton = UIButton(type: .system)
  private let menuButton = MenuAnchorButton(type: .system)
  private var searchFallbackBlur: UIVisualEffectView?
  private var menuFallbackBlur: UIVisualEffectView?

  private static let buttonSize: CGFloat = 44
  private static let buttonGap: CGFloat = 10

  public override init(frame: CGRect) {
    super.init(frame: frame)
    configureView()
  }

  public required init?(coder: NSCoder) { nil }

  private func configureView() {
    clipsToBounds = false
    backgroundColor = .clear

    if #unavailable(iOS 26.0) {
      let sBlur = Self.makeFallbackCircleBlur()
      let mBlur = Self.makeFallbackCircleBlur()
      searchFallbackBlur = sBlur
      menuFallbackBlur = mBlur
      addSubview(sBlur)
      addSubview(mBlur)
    }

    configureButtons()

    searchButton.addAction(
      UIAction { [weak self] _ in
        self?.onPressSearch?()
      },
      for: .touchUpInside
    )

    addSubview(searchButton)
    addSubview(menuButton)
  }

  private static func makeFallbackCircleBlur() -> UIVisualEffectView {
    let view = UIVisualEffectView(effect: UIBlurEffect(style: .systemUltraThinMaterial))
    view.isUserInteractionEnabled = false
    view.layer.cornerRadius = buttonSize / 2
    view.layer.masksToBounds = true
    view.layer.borderWidth = 0.5
    view.layer.borderColor = UIColor.separator.cgColor
    return view
  }

  private func configureButtons() {
    let symbolConfig = UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)
    let searchImage = UIImage(systemName: "magnifyingglass", withConfiguration: symbolConfig)
    let moreImage = UIImage(systemName: "ellipsis", withConfiguration: symbolConfig)

    if #available(iOS 26.0, *) {
      var searchCfg = UIButton.Configuration.glass()
      searchCfg.cornerStyle = .capsule
      searchCfg.image = searchImage
      searchCfg.baseForegroundColor = .label
      searchButton.configuration = searchCfg

      var moreCfg = UIButton.Configuration.glass()
      moreCfg.cornerStyle = .capsule
      moreCfg.image = moreImage
      moreCfg.baseForegroundColor = .label
      menuButton.configuration = moreCfg
    } else {
      var searchCfg = UIButton.Configuration.plain()
      searchCfg.image = searchImage
      searchCfg.baseForegroundColor = .label
      searchButton.configuration = searchCfg

      var moreCfg = UIButton.Configuration.plain()
      moreCfg.image = moreImage
      moreCfg.baseForegroundColor = .label
      menuButton.configuration = moreCfg
    }
  }

  public override func layoutSubviews() {
    super.layoutSubviews()
    let buttonHeight = bounds.height > 0 ? bounds.height : Self.buttonSize
    let buttonWidth = Self.buttonSize
    let searchFrame = CGRect(x: 0, y: 0, width: buttonWidth, height: buttonHeight)
    let menuFrame = CGRect(x: buttonWidth + Self.buttonGap, y: 0, width: buttonWidth, height: buttonHeight)
    searchFallbackBlur?.frame = searchFrame
    menuFallbackBlur?.frame = menuFrame
    searchButton.frame = searchFrame
    menuButton.frame = menuFrame
  }

  func setIsDark(_ isDark: Bool) {
    overrideUserInterfaceStyle = isDark ? .dark : .light
  }

  func setSearchAccessibilityLabel(_ label: String?) {
    searchButton.accessibilityLabel = label
  }

  func setSearchTestID(_ testID: String?) {
    searchButton.accessibilityIdentifier = testID
  }

  func setMenuAccessibilityLabel(_ label: String?) {
    menuButton.accessibilityLabel = label
  }

  func setMenuTestID(_ testID: String?) {
    menuButton.accessibilityIdentifier = testID
  }

  func setMenu(_ menu: UIMenu) {
    menuButton.menu = menu
  }
}
