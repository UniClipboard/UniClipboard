import UIKit

@MainActor
final class KeyboardRailView: UIView {
  var onSelectFilter: ((KeyboardCategoryFilter) -> Void)?
  var onTapRefresh: (() -> Void)?

  private let container = UIView()
  private let blurView = UIVisualEffectView(effect: UIBlurEffect(style: .systemChromeMaterial))
  private let scrollView = UIScrollView()
  private let stack = UIStackView()
  private let selectionIndicator = UIView()
  private var filterButtons: [KeyboardCategoryFilter: RailItemButton] = [:]
  private let refreshButton = RailItemButton()
  private let separator = UIView()
  private var selectionCenterY: NSLayoutConstraint?
  private var viewportHeight: CGFloat = 0
  private var selectedFilter: KeyboardCategoryFilter = .all

  override init(frame: CGRect) {
    super.init(frame: frame)
    buildHierarchy()
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

  func configure(
    selectedFilter: KeyboardCategoryFilter,
    pinnedCount: Int,
    syncState: KeyboardEngineSession.ConnectionState,
    refreshing: Bool,
    hasFullAccess: Bool,
    strings: KeyboardStrings
  ) {
    let selectionChanged = self.selectedFilter != selectedFilter
    if selectionChanged {
      layoutIfNeeded()
    }
    self.selectedFilter = selectedFilter
    filterButtons[.image]?.isHidden = !hasFullAccess
    separator.isHidden = !hasFullAccess
    refreshButton.isHidden = !hasFullAccess

    configureFilters(pinnedCount: pinnedCount, strings: strings)

    let dotColor: UIColor?
    let description: String
    switch syncState {
    case .connected(let count):
      dotColor = KeyboardTheme.tintGreen
      description = "\(strings.online) \(count)"
    case .connecting:
      dotColor = nil
      description = strings.connecting
    case .offline, .idle:
      dotColor = .tertiaryLabel
      description = syncState == .idle ? strings.unknown : strings.offline
    case .unpaired:
      dotColor = .tertiaryLabel
      description = strings.noDevices
    case .paused, .noPath:
      dotColor = .tertiaryLabel
      description = syncState == .paused ? strings.paused : strings.noPath
    case .error, .degraded:
      dotColor = KeyboardTheme.tintAmber
      description = strings.unavailable
    }
    refreshButton.configure(
      symbol: "arrow.clockwise",
      title: syncState == .error ? strings.railRetry : strings.railSync,
      selected: false,
      badgeCount: 0,
      statusDotColor: refreshing ? nil : dotColor
    )
    refreshButton.accessibilityValue = description
    refreshButton.setSpinning(refreshing || syncState == .connecting)

    if selectionChanged, let button = filterButtons[selectedFilter] {
      positionSelection(on: button)
      let animated = window != nil && !UIAccessibility.isReduceMotionEnabled
      if animated {
        UIView.animate(
          withDuration: 0.18,
          delay: 0,
          options: [.beginFromCurrentState, .allowUserInteraction, .curveEaseInOut]
        ) {
          self.layoutIfNeeded()
        }
      } else {
        layoutIfNeeded()
      }
      revealSelection(animated: animated)
    }
  }

  private func buildHierarchy() {
    translatesAutoresizingMaskIntoConstraints = false

    container.translatesAutoresizingMaskIntoConstraints = false
    container.backgroundColor = KeyboardTheme.railBackground
    container.layer.cornerRadius = 16
    container.layer.cornerCurve = .continuous
    container.layer.borderWidth = 0.5
    container.layer.borderColor = KeyboardTheme.cardBorder.cgColor
    container.clipsToBounds = true
    addSubview(container)

    blurView.translatesAutoresizingMaskIntoConstraints = false
    container.addSubview(blurView)

    buildFilterList()

    let sidebarStack = makeSidebarStack()

    let separatorHeight = separator.heightAnchor.constraint(equalToConstant: 0.5)
    separatorHeight.priority = .required - 1
    let content = scrollView.contentLayoutGuide
    let frame = scrollView.frameLayoutGuide
    NSLayoutConstraint.activate([
      widthAnchor.constraint(equalToConstant: KeyboardLayoutMetrics.railWidth),
      container.leadingAnchor.constraint(equalTo: leadingAnchor),
      container.trailingAnchor.constraint(equalTo: trailingAnchor),
      container.topAnchor.constraint(equalTo: topAnchor),
      container.bottomAnchor.constraint(equalTo: bottomAnchor),

      blurView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
      blurView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
      blurView.topAnchor.constraint(equalTo: container.topAnchor),
      blurView.bottomAnchor.constraint(equalTo: container.bottomAnchor),

      sidebarStack.leadingAnchor.constraint(equalTo: container.leadingAnchor),
      sidebarStack.trailingAnchor.constraint(equalTo: container.trailingAnchor),
      sidebarStack.topAnchor.constraint(equalTo: container.topAnchor, constant: 4),
      sidebarStack.bottomAnchor.constraint(equalTo: container.bottomAnchor, constant: -4),
      scrollView.widthAnchor.constraint(equalTo: sidebarStack.widthAnchor),

      content.widthAnchor.constraint(equalTo: frame.widthAnchor),
      stack.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 4),
      stack.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -4),
      stack.topAnchor.constraint(equalTo: content.topAnchor),
      stack.bottomAnchor.constraint(equalTo: content.bottomAnchor),

      selectionIndicator.centerXAnchor.constraint(equalTo: stack.centerXAnchor),
      selectionIndicator.widthAnchor.constraint(equalToConstant: KeyboardLayoutMetrics.railButtonSize.width),
      selectionIndicator.heightAnchor.constraint(equalToConstant: KeyboardLayoutMetrics.railButtonSize.height),
      separator.widthAnchor.constraint(equalToConstant: 24),
      separatorHeight
    ])
  }

  private func configureFilters(pinnedCount: Int, strings: KeyboardStrings) {
    filterButtons[.all]?.configure(
      symbol: "square.grid.2x2",
      title: strings.railAll,
      selected: selectedFilter == .all,
      badgeCount: 0,
      statusDotColor: nil
    )
    filterButtons[.pinned]?.configure(
      symbol: "pin",
      title: strings.railPinned,
      selected: selectedFilter == .pinned,
      badgeCount: pinnedCount,
      statusDotColor: nil
    )
    filterButtons[.url]?.configure(
      symbol: "link",
      title: strings.railLinks,
      selected: selectedFilter == .url,
      badgeCount: 0,
      statusDotColor: nil
    )
    filterButtons[.image]?.configure(
      symbol: "photo",
      title: strings.railImages,
      selected: selectedFilter == .image,
      badgeCount: 0,
      statusDotColor: nil
    )
  }

  private func buildFilterList() {
    scrollView.translatesAutoresizingMaskIntoConstraints = false
    scrollView.contentInsetAdjustmentBehavior = .never
    scrollView.showsVerticalScrollIndicator = false
    scrollView.showsHorizontalScrollIndicator = false
    scrollView.scrollsToTop = false
    scrollView.delaysContentTouches = false
    #if compiler(>=6.2)
    if #available(iOS 26.0, *) {
      scrollView.topEdgeEffect.isHidden = true
      scrollView.bottomEdgeEffect.isHidden = true
      scrollView.leftEdgeEffect.isHidden = true
      scrollView.rightEdgeEffect.isHidden = true
    }
    #endif
    // The sidebar recognizes discrete selection gestures. Only selection moves its content.
    scrollView.panGestureRecognizer.isEnabled = false
    let pan = UIPanGestureRecognizer(target: self, action: #selector(handlePan(_:)))
    pan.maximumNumberOfTouches = 1
    addGestureRecognizer(pan)

    selectionIndicator.translatesAutoresizingMaskIntoConstraints = false
    selectionIndicator.backgroundColor = KeyboardTheme.accent
    selectionIndicator.layer.cornerRadius = 11
    selectionIndicator.layer.cornerCurve = .continuous
    selectionIndicator.isUserInteractionEnabled = false
    scrollView.addSubview(selectionIndicator)

    stack.axis = .vertical
    stack.alignment = .center
    stack.spacing = 3
    stack.translatesAutoresizingMaskIntoConstraints = false
    scrollView.addSubview(stack)

    for filter in KeyboardCategoryFilter.allCases {
      let button = RailItemButton()
      button.tag = filter.rawValue
      button.addTarget(self, action: #selector(handleFilterTap(_:)), for: .touchUpInside)
      filterButtons[filter] = button
      stack.addArrangedSubview(button)
    }
    if let first = filterButtons[.all] {
      positionSelection(on: first)
    }
  }

  private func makeSidebarStack() -> UIStackView {
    separator.translatesAutoresizingMaskIntoConstraints = false
    separator.backgroundColor = KeyboardTheme.separator

    refreshButton.addTarget(self, action: #selector(handleRefreshTap), for: .touchUpInside)

    let sidebarStack = UIStackView(arrangedSubviews: [scrollView, separator, refreshButton])
    sidebarStack.translatesAutoresizingMaskIntoConstraints = false
    sidebarStack.axis = .vertical
    sidebarStack.alignment = .center
    sidebarStack.spacing = 3
    container.addSubview(sidebarStack)
    return sidebarStack
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    let height = scrollView.bounds.height
    guard height != viewportHeight else { return }
    viewportHeight = height
    revealSelection(animated: false)
  }

  private func positionSelection(on button: RailItemButton) {
    selectionCenterY?.isActive = false
    let centerY = selectionIndicator.centerYAnchor.constraint(equalTo: button.centerYAnchor)
    centerY.isActive = true
    selectionCenterY = centerY
  }

  private func revealSelection(animated: Bool) {
    guard viewportHeight > 0, let button = filterButtons[selectedFilter], !button.isHidden else { return }
    let selectedBounds = button.convert(button.bounds, to: scrollView)
    scrollView.scrollRectToVisible(selectedBounds, animated: animated)
  }

  @objc private func handlePan(_ pan: UIPanGestureRecognizer) {
    guard pan.state == .ended else { return }
    let travel = pan.translation(in: self)
    guard abs(travel.y) >= 20, abs(travel.y) > abs(travel.x) else { return }

    let availableFilters = KeyboardCategoryFilter.allCases.filter { filterButtons[$0]?.isHidden == false }
    guard let selectedIndex = availableFilters.firstIndex(of: selectedFilter) else { return }
    let next = selectedIndex + (travel.y > 0 ? 1 : -1)
    guard availableFilters.indices.contains(next) else { return }
    onSelectFilter?(availableFilters[next])
  }

  override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
    super.traitCollectionDidChange(previousTraitCollection)
    container.layer.borderColor = KeyboardTheme.cardBorder.cgColor
  }

  @objc private func handleFilterTap(_ sender: UIControl) {
    guard let filter = KeyboardCategoryFilter(rawValue: sender.tag) else { return }
    onSelectFilter?(filter)
  }

  @objc private func handleRefreshTap() {
    onTapRefresh?()
  }
}
