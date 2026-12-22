import ExpoModulesCore
import UIKit

/// Transparent window-level shield inserted strictly above the React Native root container
/// and strictly below UIKit's `_UIContextMenuContainerView` while a pull-down `UIMenu` is open.
/// Absorbs the dismissal tap UIKit forwards on outside taps so underlying React Native cards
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
  var onMenuPresentationChange: ((Bool) -> Void)?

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
    onMenuPresentationChange?(true)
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
        self?.onMenuPresentationChange?(false)
        self?.removeShield(ifTokenMatches: token)
      }
      // Safety upper bound in case a dismissal animator never invokes completion.
      DispatchQueue.main.asyncAfter(deadline: .now() + 0.65) { [weak self] in
        self?.onMenuPresentationChange?(false)
        self?.removeShield(ifTokenMatches: token)
      }
    } else {
      // Keep the shield alive across the current touch sequence before removing.
      DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in
        self?.onMenuPresentationChange?(false)
        self?.removeShield(ifTokenMatches: token)
      }
    }
  }

  private func installShield() {
    removeShieldImmediately()
    guard let window else { return }

    // Find the direct subview of `window` containing this button (the RN root / transition view)
    // so the shield sits strictly above React Native (`RCTSurfaceTouchHandler`) and strictly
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

private func parseHexColor(_ hex: String?) -> UIColor? {
  guard var clean = hex?.trimmingCharacters(in: .whitespacesAndNewlines), !clean.isEmpty else {
    return nil
  }
  if clean.hasPrefix("#") {
    clean.removeFirst()
  }
  guard clean.count == 6, let rgb = UInt64(clean, radix: 16) else { return nil }
  let r = CGFloat((rgb >> 16) & 0xFF) / 255.0
  let g = CGFloat((rgb >> 8) & 0xFF) / 255.0
  let b = CGFloat(rgb & 0xFF) / 255.0
  return UIColor(red: r, green: g, blue: b, alpha: 1.0)
}

/// Native iOS 26 header actions: two detached 44×44 Liquid Glass circular buttons
/// (`Search` and `More` pull-down `UIMenu`) backed by `UIButton.Configuration.glass()`.
/// The `⋯` circle natively morphs into the expanding `UIMenu` bubble and collapses back
/// into place while `Search` stays untouched beside it and `MenuDismissShieldView` prevents
/// outside-tap pass-through to underlying React Native cards.
public final class UnicNativeMenuView: ExpoView {
  let onPressSearch = EventDispatcher()
  let onSelectItem = EventDispatcher()

  private let searchButton = UIButton(type: .system)
  private let menuButton = MenuAnchorButton(type: .system)
  private let badgeDot = UIView()
  private var searchFallbackBlur: UIVisualEffectView?
  private var menuFallbackBlur: UIVisualEffectView?
  private var rawItems: [[String: Any]] = []
  private var hasBadge = false
  private var isMenuPresented = false

  private static let buttonSize: CGFloat = 44
  private static let buttonGap: CGFloat = 10

  public required init(appContext: AppContext? = nil) {
    super.init(appContext: appContext)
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
        self?.onPressSearch([:])
      },
      for: .touchUpInside
    )

    menuButton.onMenuPresentationChange = { [weak self] presented in
      guard let self else { return }
      self.isMenuPresented = presented
      self.updateBadgeVisibility()
    }

    badgeDot.isUserInteractionEnabled = false
    badgeDot.layer.cornerRadius = 3.5
    badgeDot.layer.borderWidth = 1.5
    badgeDot.isHidden = true
    menuButton.addSubview(badgeDot)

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
    let h = bounds.height > 0 ? bounds.height : Self.buttonSize
    let w = Self.buttonSize
    let searchFrame = CGRect(x: 0, y: 0, width: w, height: h)
    let menuFrame = CGRect(x: w + Self.buttonGap, y: 0, width: w, height: h)
    searchFallbackBlur?.frame = searchFrame
    menuFallbackBlur?.frame = menuFrame
    searchButton.frame = searchFrame
    menuButton.frame = menuFrame
    badgeDot.frame = CGRect(x: w - 15, y: 9, width: 7, height: 7)
  }

  func setIsDark(_ isDark: Bool) {
    overrideUserInterfaceStyle = isDark ? .dark : .light
    badgeDot.layer.borderColor = (isDark ? UIColor(white: 0.11, alpha: 1) : UIColor.white).cgColor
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

  func setBadgeColorHex(_ hex: String?) {
    if let color = parseHexColor(hex) {
      badgeDot.backgroundColor = color
      hasBadge = true
    } else {
      hasBadge = false
    }
    updateBadgeVisibility()
  }

  private func updateBadgeVisibility() {
    badgeDot.isHidden = !hasBadge || isMenuPresented
  }

  func setItems(_ items: [[String: Any]]) {
    rawItems = items
    rebuildMenu()
  }

  private func rebuildMenu() {
    let elements = buildElements(from: rawItems)
    menuButton.menu = UIMenu(title: "", children: elements)
  }

  private func buildElements(from descriptors: [[String: Any]]) -> [UIMenuElement] {
    var result: [UIMenuElement] = []
    for item in descriptors {
      if let nested = item["items"] as? [[String: Any]] {
        let title = item["title"] as? String ?? ""
        let singleSelection = item["singleSelection"] as? Bool ?? false
        var options: UIMenu.Options = [.displayInline]
        if singleSelection {
          options.insert(.singleSelection)
        }
        let section = UIMenu(
          title: title,
          options: options,
          children: buildElements(from: nested)
        )
        if let testID = item["testID"] as? String, !testID.isEmpty {
          section.accessibilityIdentifier = testID
        }
        result.append(section)
        continue
      }

      guard let id = item["id"] as? String, !id.isEmpty else { continue }
      let title = item["title"] as? String ?? ""
      let systemImage = item["systemImage"] as? String
      let image = systemImage.flatMap { UIImage(systemName: $0) }
      let stateStr = item["state"] as? String
      let state: UIMenuElement.State = stateStr == "on" ? .on : .off
      let destructive = item["destructive"] as? Bool ?? false
      let attributes: UIMenuElement.Attributes = destructive ? [.destructive] : []

      let action = UIAction(
        title: title,
        image: image,
        identifier: UIAction.Identifier(id),
        attributes: attributes,
        state: state
      ) { [weak self] _ in
        self?.onSelectItem(["id": id])
      }
      if let testID = item["testID"] as? String, !testID.isEmpty {
        action.accessibilityIdentifier = testID
      }
      result.append(action)
    }
    return result
  }
}
