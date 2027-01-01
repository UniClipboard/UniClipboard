import UIKit

extension KeyboardSendStatusPillView {
  // MARK: - Rendering

  func renderPill(batch: KeyboardSendBatchState, strings: KeyboardStrings) {
    let overall = batch.overall
    switch overall {
    case .connecting, .sending:
      statusIcon.isHidden = true
      spinner.isHidden = false
      if !spinner.isAnimating { spinner.startAnimating() }
    case .delivered:
      spinner.stopAnimating()
      spinner.isHidden = true
      statusIcon.isHidden = false
      statusIcon.image = UIImage(systemName: "checkmark.circle.fill")
      statusIcon.tintColor = KeyboardTheme.tintGreen
    case .partial:
      spinner.stopAnimating()
      spinner.isHidden = true
      statusIcon.isHidden = false
      statusIcon.image = UIImage(systemName: "exclamationmark.circle.fill")
      statusIcon.tintColor = KeyboardTheme.tintAmber
    }

    titleLabel.text = strings.sendPillHeadline(for: batch)

    if overall == .sending, batch.totalCount > 1, let highlight = batch.lastHighlightText, !highlight.isEmpty {
      subLabel.text = "· \(highlight)"
      subLabel.isHidden = false
    } else {
      subLabel.text = nil
      subLabel.isHidden = true
    }

    // Multi-device status dot cluster (only when >1 target devices)
    if batch.totalCount > 1 {
      dotsContainer.isHidden = false
      for subview in dotsStack.arrangedSubviews {
        dotsStack.removeArrangedSubview(subview)
        subview.removeFromSuperview()
      }
      for dev in batch.devices.prefix(6) {
        let dot = UIView()
        dot.translatesAutoresizingMaskIntoConstraints = false
        dot.layer.cornerRadius = 2.75
        dot.backgroundColor = dotColor(for: dev.state)
        NSLayoutConstraint.activate([
          dot.widthAnchor.constraint(equalToConstant: 5.5),
          dot.heightAnchor.constraint(equalToConstant: 5.5)
        ])
        dotsStack.addArrangedSubview(dot)
      }
    } else {
      dotsContainer.isHidden = true
    }

    let canExpand = !batch.devices.isEmpty
    chevronIcon.isHidden = !canExpand
    pillControl.isUserInteractionEnabled = canExpand
  }

  func renderPopoverRows(batch: KeyboardSendBatchState, strings: KeyboardStrings) {
    popoverHeaderTitle.text = strings.sendDetailHeader(clipTitle: batch.clipTitle)
    var closeCfg = popoverCloseButton.configuration ?? .filled()
    closeCfg.title = strings.sendDetailClose
    popoverCloseButton.configuration = closeCfg

    for subview in popoverRowsStack.arrangedSubviews {
      popoverRowsStack.removeArrangedSubview(subview)
      subview.removeFromSuperview()
    }

    for dev in batch.devices {
      let row = makeDeviceRow(historyID: batch.historyID, device: dev, strings: strings)
      popoverRowsStack.addArrangedSubview(row)
    }

    let rowCount = max(1, batch.devices.count)
    let idealHeight = CGFloat(rowCount) * 24 + CGFloat(max(0, rowCount - 1)) * 7
    popoverScrollHeightConstraint?.constant = min(132, idealHeight)
  }

  private func makeDeviceRow(
    historyID: String,
    device: KeyboardSendDeviceStatus,
    strings: KeyboardStrings
  ) -> UIView {
    let iconBadge = UIView()
    iconBadge.translatesAutoresizingMaskIntoConstraints = false
    iconBadge.backgroundColor = KeyboardTheme.fill
    iconBadge.layer.cornerRadius = 5

    let iconImg = UIImageView(
      image: UIImage(
        systemName: symbolName(for: device.name),
        withConfiguration: UIImage.SymbolConfiguration(pointSize: 10, weight: .semibold)
      )
    )
    iconImg.translatesAutoresizingMaskIntoConstraints = false
    iconImg.tintColor = .secondaryLabel
    iconImg.contentMode = .scaleAspectFit
    iconBadge.addSubview(iconImg)

    let nameLabel = UILabel()
    nameLabel.font = .systemFont(ofSize: 11.5, weight: .semibold)
    nameLabel.textColor = .label
    nameLabel.lineBreakMode = .byTruncatingTail
    nameLabel.text = device.name
    nameLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

    let stateLabel = UILabel()
    stateLabel.font = .systemFont(ofSize: 10.5, weight: .semibold)
    stateLabel.textColor = stateTextColor(for: device.state)
    stateLabel.text = strings.sendDeviceStateLabel(device.state)
    stateLabel.setContentCompressionResistancePriority(.required, for: .horizontal)

    let spacer = UIView()
    spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

    let row = UIStackView(arrangedSubviews: [iconBadge, nameLabel, spacer, stateLabel])
    row.axis = .horizontal
    row.alignment = .center
    row.spacing = 6

    if device.state == .failed || device.state == .offline {
      addRetry(to: row, device: device, historyID: historyID, strings: strings)
    }

    NSLayoutConstraint.activate([
      iconBadge.widthAnchor.constraint(equalToConstant: 20),
      iconBadge.heightAnchor.constraint(equalToConstant: 20),
      iconImg.centerXAnchor.constraint(equalTo: iconBadge.centerXAnchor),
      iconImg.centerYAnchor.constraint(equalTo: iconBadge.centerYAnchor),
      row.heightAnchor.constraint(greaterThanOrEqualToConstant: 24)
    ])
    return row
  }

  private func addRetry(
    to row: UIStackView, device: KeyboardSendDeviceStatus, historyID: String, strings: KeyboardStrings
  ) {
    var retryConfig = UIButton.Configuration.filled()
    retryConfig.title = strings.sendRetrySingle
    retryConfig.baseBackgroundColor = KeyboardTheme.accent
    retryConfig.baseForegroundColor = KeyboardTheme.onAccent
    retryConfig.cornerStyle = .small
    retryConfig.contentInsets = NSDirectionalEdgeInsets(top: 2.5, leading: 7, bottom: 2.5, trailing: 7)
    retryConfig.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
      var out = incoming
      out.font = .systemFont(ofSize: 10, weight: .semibold)
      return out
    }
    let retryBtn = UIButton(configuration: retryConfig)
    retryBtn.setContentCompressionResistancePriority(.required, for: .horizontal)
    let devID = device.id
    retryBtn.addAction(UIAction { [weak self] _ in
      self?.onRetryDevice?(historyID, devID)
    }, for: .touchUpInside)
    row.addArrangedSubview(retryBtn)
  }
}
