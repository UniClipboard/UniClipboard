import UIKit

extension KeyboardSendStatusPillView {
  // MARK: - Hierarchy

  func buildHierarchy() {
    let popoverClip = buildPopover()

    let headerRow = makeHeaderRow()

    let divider = UIView()
    divider.translatesAutoresizingMaskIntoConstraints = false
    divider.backgroundColor = KeyboardTheme.separator

    configureScrollView()

    popoverClip.addSubview(headerRow)
    popoverClip.addSubview(divider)
    popoverClip.addSubview(popoverScroll)

    configurePill()
    buildPillStack()

    let scrollHeight = popoverScroll.heightAnchor.constraint(equalToConstant: 24)
    scrollHeight.priority = .defaultHigh
    popoverScrollHeightConstraint = scrollHeight

    NSLayoutConstraint.activate(pillConstraints() + [
      // Popover anchored 6pt above pill
      popoverContainer.bottomAnchor.constraint(equalTo: pillControl.topAnchor, constant: -6),
      popoverContainer.centerXAnchor.constraint(equalTo: centerXAnchor),
      popoverContainer.widthAnchor.constraint(lessThanOrEqualToConstant: 296),
      popoverContainer.leadingAnchor.constraint(greaterThanOrEqualTo: leadingAnchor),
      popoverContainer.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor),
      popoverContainer.topAnchor.constraint(greaterThanOrEqualTo: topAnchor),

      popoverClip.leadingAnchor.constraint(equalTo: popoverContainer.leadingAnchor),
      popoverClip.trailingAnchor.constraint(equalTo: popoverContainer.trailingAnchor),
      popoverClip.topAnchor.constraint(equalTo: popoverContainer.topAnchor),
      popoverClip.bottomAnchor.constraint(equalTo: popoverContainer.bottomAnchor),

      popoverBlur.leadingAnchor.constraint(equalTo: popoverClip.leadingAnchor),
      popoverBlur.trailingAnchor.constraint(equalTo: popoverClip.trailingAnchor),
      popoverBlur.topAnchor.constraint(equalTo: popoverClip.topAnchor),
      popoverBlur.bottomAnchor.constraint(equalTo: popoverClip.bottomAnchor),

      headerRow.leadingAnchor.constraint(equalTo: popoverClip.leadingAnchor, constant: 11),
      headerRow.trailingAnchor.constraint(equalTo: popoverClip.trailingAnchor, constant: -10),
      headerRow.topAnchor.constraint(equalTo: popoverClip.topAnchor, constant: 9),

      divider.leadingAnchor.constraint(equalTo: popoverClip.leadingAnchor, constant: 11),
      divider.trailingAnchor.constraint(equalTo: popoverClip.trailingAnchor, constant: -11),
      divider.topAnchor.constraint(equalTo: headerRow.bottomAnchor, constant: 6),
      divider.heightAnchor.constraint(equalToConstant: 0.5),

      popoverScroll.leadingAnchor.constraint(equalTo: popoverClip.leadingAnchor, constant: 11),
      popoverScroll.trailingAnchor.constraint(equalTo: popoverClip.trailingAnchor, constant: -11),
      popoverScroll.topAnchor.constraint(equalTo: divider.bottomAnchor, constant: 7),
      popoverScroll.bottomAnchor.constraint(equalTo: popoverClip.bottomAnchor, constant: -9),
      popoverScroll.widthAnchor.constraint(greaterThanOrEqualToConstant: 248),
      scrollHeight,

      popoverRowsStack.leadingAnchor.constraint(equalTo: popoverScroll.contentLayoutGuide.leadingAnchor),
      popoverRowsStack.trailingAnchor.constraint(equalTo: popoverScroll.contentLayoutGuide.trailingAnchor),
      popoverRowsStack.topAnchor.constraint(equalTo: popoverScroll.contentLayoutGuide.topAnchor),
      popoverRowsStack.bottomAnchor.constraint(equalTo: popoverScroll.contentLayoutGuide.bottomAnchor),
      popoverRowsStack.widthAnchor.constraint(equalTo: popoverScroll.frameLayoutGuide.widthAnchor)
    ])
  }

  private func buildPopover() -> UIView {
    // Popover card (above pill)
    popoverContainer.translatesAutoresizingMaskIntoConstraints = false
    popoverContainer.backgroundColor = KeyboardTheme.glassOverlayBackground
    popoverContainer.layer.cornerRadius = 15
    popoverContainer.layer.cornerCurve = .continuous
    popoverContainer.layer.borderWidth = 0.5
    popoverContainer.layer.borderColor = KeyboardTheme.cardBorder.cgColor
    popoverContainer.layer.shadowColor = UIColor.black.cgColor
    popoverContainer.layer.shadowOpacity = 0.18
    popoverContainer.layer.shadowRadius = 14
    popoverContainer.layer.shadowOffset = CGSize(width: 0, height: 6)
    popoverContainer.isHidden = true
    addSubview(popoverContainer)

    let popoverClip = UIView()
    popoverClip.translatesAutoresizingMaskIntoConstraints = false
    popoverClip.layer.cornerRadius = 15
    popoverClip.layer.cornerCurve = .continuous
    popoverClip.clipsToBounds = true
    popoverContainer.addSubview(popoverClip)

    popoverBlur.translatesAutoresizingMaskIntoConstraints = false
    popoverClip.addSubview(popoverBlur)
    return popoverClip
  }

  private func makeHeaderRow() -> UIStackView {
    popoverHeaderTitle.font = .systemFont(ofSize: 11.5, weight: .bold)
    popoverHeaderTitle.textColor = .label
    popoverHeaderTitle.lineBreakMode = .byTruncatingTail
    popoverHeaderTitle.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

    var closeConfig = UIButton.Configuration.filled()
    closeConfig.baseBackgroundColor = KeyboardTheme.fill
    closeConfig.baseForegroundColor = .secondaryLabel
    closeConfig.cornerStyle = .small
    closeConfig.contentInsets = NSDirectionalEdgeInsets(top: 2.5, leading: 7, bottom: 2.5, trailing: 7)
    closeConfig.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
      var out = incoming
      out.font = .systemFont(ofSize: 10.5, weight: .semibold)
      return out
    }
    popoverCloseButton.configuration = closeConfig
    popoverCloseButton.addTarget(self, action: #selector(handleCollapseTap), for: .touchUpInside)
    popoverCloseButton.setContentCompressionResistancePriority(.required, for: .horizontal)

    let headerRow = UIStackView(arrangedSubviews: [popoverHeaderTitle, popoverCloseButton])
    headerRow.axis = .horizontal
    headerRow.alignment = .center
    headerRow.spacing = 8
    headerRow.translatesAutoresizingMaskIntoConstraints = false
    return headerRow
  }

  private func configureScrollView() {
    popoverScroll.translatesAutoresizingMaskIntoConstraints = false
    popoverScroll.showsVerticalScrollIndicator = false
    popoverScroll.alwaysBounceVertical = false
    popoverScroll.contentInsetAdjustmentBehavior = .never
    #if compiler(>=6.2)
    if #available(iOS 26.0, *) {
      popoverScroll.topEdgeEffect.isHidden = true
      popoverScroll.bottomEdgeEffect.isHidden = true
      popoverScroll.leftEdgeEffect.isHidden = true
      popoverScroll.rightEdgeEffect.isHidden = true
    }
    #endif

    popoverRowsStack.axis = .vertical
    popoverRowsStack.spacing = 7
    popoverRowsStack.translatesAutoresizingMaskIntoConstraints = false
    popoverScroll.addSubview(popoverRowsStack)
  }

  private func configurePill() {
    // Floating Coalesced Pill
    pillControl.translatesAutoresizingMaskIntoConstraints = false
    pillControl.backgroundColor = KeyboardTheme.accent
    pillControl.layer.cornerRadius = 15
    pillControl.layer.cornerCurve = .continuous
    pillControl.layer.shadowColor = UIColor.black.cgColor
    pillControl.layer.shadowOpacity = 0.22
    pillControl.layer.shadowRadius = 10
    pillControl.layer.shadowOffset = CGSize(width: 0, height: 4)
    pillControl.addTarget(self, action: #selector(handlePillTap), for: .touchUpInside)
    addSubview(pillControl)

    spinner.translatesAutoresizingMaskIntoConstraints = false
    spinner.color = KeyboardTheme.onAccent
    spinner.transform = CGAffineTransform(scaleX: 0.68, y: 0.68)
    spinner.hidesWhenStopped = true

    statusIcon.translatesAutoresizingMaskIntoConstraints = false
    statusIcon.contentMode = .scaleAspectFit
    statusIcon.preferredSymbolConfiguration = UIImage.SymbolConfiguration(pointSize: 12, weight: .bold)

    titleLabel.font = .systemFont(ofSize: 11.5, weight: .semibold)
    titleLabel.textColor = KeyboardTheme.onAccent
    titleLabel.lineBreakMode = .byTruncatingTail
    titleLabel.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)

    subLabel.font = .systemFont(ofSize: 10.5, weight: .medium)
    subLabel.textColor = KeyboardTheme.onAccent.withAlphaComponent(0.68)
    subLabel.lineBreakMode = .byTruncatingTail
    subLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

  }

  private func buildPillStack() {
    dotsContainer.translatesAutoresizingMaskIntoConstraints = false
    dotsContainer.backgroundColor = KeyboardTheme.onAccent.withAlphaComponent(0.14)
    dotsContainer.layer.cornerRadius = 6
    dotsStack.axis = .horizontal
    dotsStack.alignment = .center
    dotsStack.spacing = 3.5
    dotsStack.translatesAutoresizingMaskIntoConstraints = false
    dotsContainer.addSubview(dotsStack)

    chevronIcon.translatesAutoresizingMaskIntoConstraints = false
    chevronIcon.image = UIImage(
      systemName: "chevron.up", withConfiguration: UIImage.SymbolConfiguration(pointSize: 9.5, weight: .bold))
    chevronIcon.tintColor = KeyboardTheme.onAccent.withAlphaComponent(0.66)
    chevronIcon.contentMode = .scaleAspectFit

    pillStack.axis = .horizontal
    pillStack.alignment = .center
    pillStack.spacing = 6
    pillStack.isUserInteractionEnabled = false
    pillStack.translatesAutoresizingMaskIntoConstraints = false
    pillStack.addArrangedSubview(spinner)
    pillStack.addArrangedSubview(statusIcon)
    pillStack.addArrangedSubview(titleLabel)
    pillStack.addArrangedSubview(subLabel)
    pillStack.addArrangedSubview(dotsContainer)
    pillStack.addArrangedSubview(chevronIcon)
    pillControl.addSubview(pillStack)
  }

  private func pillConstraints() -> [NSLayoutConstraint] {
    [
      // Pill anchored centered at bottom of wrapper
      pillControl.bottomAnchor.constraint(equalTo: bottomAnchor),
      pillControl.centerXAnchor.constraint(equalTo: centerXAnchor),
      pillControl.leadingAnchor.constraint(greaterThanOrEqualTo: leadingAnchor),
      pillControl.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor),
      pillControl.heightAnchor.constraint(equalToConstant: 30),

      pillStack.leadingAnchor.constraint(equalTo: pillControl.leadingAnchor, constant: 10),
      pillStack.trailingAnchor.constraint(equalTo: pillControl.trailingAnchor, constant: -10),
      pillStack.centerYAnchor.constraint(equalTo: pillControl.centerYAnchor),

      spinner.widthAnchor.constraint(equalToConstant: 14),
      spinner.heightAnchor.constraint(equalToConstant: 14),
      statusIcon.widthAnchor.constraint(equalToConstant: 14),
      statusIcon.heightAnchor.constraint(equalToConstant: 14),

      dotsStack.leadingAnchor.constraint(equalTo: dotsContainer.leadingAnchor, constant: 5),
      dotsStack.trailingAnchor.constraint(equalTo: dotsContainer.trailingAnchor, constant: -5),
      dotsStack.topAnchor.constraint(equalTo: dotsContainer.topAnchor, constant: 3.5),
      dotsStack.bottomAnchor.constraint(equalTo: dotsContainer.bottomAnchor, constant: -3.5),

      chevronIcon.widthAnchor.constraint(equalToConstant: 10),
      chevronIcon.heightAnchor.constraint(equalToConstant: 10)
    ]
  }
}
