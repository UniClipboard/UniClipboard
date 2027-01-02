import UIKit

@MainActor
final class KeyboardActionPanel: UIView {
  private let stack = UIStackView()
  private let strings: KeyboardStrings
  private let header = UIStackView()
  private let status = UILabel()
  private var buttons: [String: KeyboardDeviceButton] = [:]
  private(set) var updateDevices: (([ExtensionDevice]) -> Void)?
  func devicesUnavailable() {
    guard updateDevices != nil else { return }
    updateDevices?([])
    status.text = strings.unavailable
  }

  init(strings: KeyboardStrings, close: @escaping () -> Void) {
    self.strings = strings
    super.init(frame: .zero)
    translatesAutoresizingMaskIntoConstraints = false
    stack.axis = .vertical
    stack.spacing = 5
    backgroundColor = .systemGray5
    KeyboardSheet().install(in: self, content: stack)
    tintColor = KeyboardTheme.accent
    accessibilityViewIsModal = true
    header.alignment = .center
    header.spacing = 6
    let back = UIButton(type: .system)
    back.setImage(UIImage(systemName: "chevron.backward", withConfiguration:
      UIImage.SymbolConfiguration(pointSize: 13, weight: .semibold)), for: .normal)
    back.backgroundColor = KeyboardTheme.fill
    back.layer.cornerRadius = 15
    back.heightAnchor.constraint(equalToConstant: 30).isActive = true
    back.accessibilityLabel = strings.sendDetailClose
    back.widthAnchor.constraint(equalToConstant: 30).isActive = true
    back.addAction(UIAction { _ in close() }, for: .touchUpInside)
    header.addArrangedSubview(back)
    header.heightAnchor.constraint(equalToConstant: 34).isActive = true
    stack.addArrangedSubview(header)
  }

  @available(*, unavailable)
  required init(coder: NSCoder) { fatalError() }

  func showTextNotice(proceed: (() -> Void)?) {
    let message = UILabel()
    message.numberOfLines = 0
    message.textAlignment = .center
    message.font = .preferredFont(forTextStyle: .callout)
    message.adjustsFontSizeToFitWidth = true
    message.minimumScaleFactor = 0.65
    message.text = proceed == nil ? strings.copyInApp : strings.longTextWarning
    stack.addArrangedSubview(message)
    if let proceed {
      let button = UIButton(type: .system)
      KeyboardSheet.styleButton(button, primary: true)
      button.heightAnchor.constraint(equalToConstant: 44).isActive = true
      button.setTitle(strings.confirmInsertion, for: .normal)
      button.addAction(UIAction { _ in proceed() }, for: .touchUpInside)
      stack.addArrangedSubview(button)
    }
    UIAccessibility.post(notification: .screenChanged, argument: message)
  }

  func showWords(item: KeyboardClipItem, text: String, allowPin: Bool, pin: @escaping () -> Void,
                 insert: @escaping (String) -> Void) {
    let words = KeyboardWordView(text)
    let mode = UISegmentedControl(items: [strings.words, strings.characters])
    mode.selectedSegmentIndex = 0
    mode.selectedSegmentTintColor = KeyboardTheme.accent
    mode.setTitleTextAttributes([.foregroundColor: KeyboardTheme.onAccent], for: .selected)
    mode.setTitleTextAttributes([.foregroundColor: KeyboardTheme.accent], for: .normal)
    mode.addAction(UIAction { [weak mode] _ in
      words.render(characters: mode?.selectedSegmentIndex == 1)
    }, for: .valueChanged)
    let all = UIButton(type: .custom)
    all.setImage(UIImage(systemName: "checkmark.circle"), for: .normal)
    all.setImage(UIImage(systemName: "checkmark.circle.fill"), for: .selected)
    all.setPreferredSymbolConfiguration(.init(pointSize: 19, weight: .medium), forImageIn: .normal)
    all.widthAnchor.constraint(equalToConstant: 30).isActive = true
    all.heightAnchor.constraint(equalToConstant: 34).isActive = true
    all.addAction(UIAction { _ in words.toggleAll() }, for: .touchUpInside)
    header.addArrangedSubview(mode)
    header.addArrangedSubview(all)

    addSuggestions(item, insert: insert)

    stack.addArrangedSubview(words)
    let footer = UIStackView()
    footer.spacing = 8
    footer.heightAnchor.constraint(equalToConstant: 36).isActive = true
    addWordActions(item, to: footer, mode: mode, words: words, pin: allowPin ? pin : nil)
    let primary = UIButton(type: .system)
    KeyboardSheet.styleButton(primary, primary: true)
    primary.setImage(UIImage(systemName: "checkmark"), for: .normal)
    primary.addAction(UIAction { _ in insert(words.insertion()) }, for: .touchUpInside)
    words.onChange = { [weak words, weak all, weak primary, weak footer, strings] in
      guard let words else { return }
      for button in footer?.arrangedSubviews ?? [] where button.tag != 0 {
        (button as? UIButton)?.isEnabled = (0..<words.pageCount).contains(words.page + button.tag)
      }
      all?.isSelected = words.allSelected
      all?.accessibilityLabel = words.allSelected ? strings.deselect : strings.selectAll
      primary?.setTitle(" " + (words.hasSelection ? strings.insertSelected : strings.insertAll), for: .normal)
    }
    words.onChange?()
    footer.addArrangedSubview(primary)
    if allowPin, let pinButton = footer.arrangedSubviews.first {
      pinButton.widthAnchor.constraint(equalTo: primary.widthAnchor).isActive = true
    }
    stack.addArrangedSubview(footer)
  }

  private func addSuggestions(_ item: KeyboardClipItem, insert: @escaping (String) -> Void) {
    let chips = UIStackView()
    chips.spacing = 6
    let scroll = scrollable(chips, horizontal: true)
    let height = scroll.heightAnchor.constraint(equalToConstant: 34)
    height.priority = .defaultHigh
    height.isActive = true
    scroll.isHidden = true
    DispatchQueue.global(qos: .userInitiated).async { [weak self, weak chips, weak scroll] in
      let values = KeyboardSuggestions.extract(item, expanded: true)
      DispatchQueue.main.async { [weak self, weak chips, weak scroll] in
        guard self?.superview != nil, let chips else { return }
        for value in values {
          chips.addArrangedSubview(value.button { insert(value.value) })
        }
        scroll?.isHidden = values.isEmpty
      }
    }
  }

  private func addWordActions(
    _ item: KeyboardClipItem, to footer: UIStackView, mode: UISegmentedControl,
    words: KeyboardWordView, pin: (() -> Void)?
  ) {
    if let pin {
      let button = UIButton(type: .system)
      KeyboardSheet.styleButton(button, primary: false)
      button.setTitle(" " + (item.pinned ? strings.unpin : strings.pin), for: .normal)
      button.setImage(UIImage(systemName: item.pinned ? "pin.slash" : "pin"), for: .normal)
      button.addAction(UIAction { _ in pin() }, for: .touchUpInside)
      footer.addArrangedSubview(button)
    }
    if words.pageCount > 1 {
      for step in [-1, 1] {
        let button = UIButton(type: .system)
        button.setImage(UIImage(systemName: step < 0 ? "chevron.left" : "chevron.right"), for: .normal)
        button.accessibilityLabel = step < 0 ? strings.previousPage : strings.nextPage
        button.widthAnchor.constraint(equalToConstant: 34).isActive = true
        button.tag = step
        button.addAction(UIAction { _ in
          words.render(characters: mode.selectedSegmentIndex == 1, step: step)
        }, for: .touchUpInside)
        footer.addArrangedSubview(button)
      }
    }
  }

  func showDevices(item: KeyboardClipItem, session: KeyboardEngineSession, progress: KeyboardSendProgress,
                   send: @escaping (String, @escaping KeyboardSendProgress.Report) -> Void) {
    configureDeviceHeader(item)
    let grid = UIStackView()
    grid.axis = .vertical
    grid.spacing = 6
    let scroll = scrollable(grid, horizontal: false)
    scroll.isHidden = true
    var displayed: [ExtensionDevice]?
    progress.onChange = { [weak self] id, state in
      guard let self, self.superview != nil, let button = self.buttons[id] else { return }
      button.render(target: button.target, state: state)
    }
    updateDevices = { [weak self, weak scroll, weak grid] targets in
      guard let self, self.superview != nil, let grid, let scroll else { return }
      if targets.isEmpty { self.status.text = self.strings.noDevices }
      guard displayed != targets else { return }
      let layoutChanged = displayed?.map(\.id) != targets.map(\.id)
      displayed = targets
      self.status.isHidden = !targets.isEmpty
      scroll.isHidden = targets.isEmpty
      if layoutChanged {
        grid.arrangedSubviews.forEach { $0.removeFromSuperview() }
        self.buttons.removeAll()
        for start in stride(from: 0, to: targets.count, by: 2) {
          let row = UIStackView()
          row.distribution = .fillEqually
          row.spacing = 8
          row.heightAnchor.constraint(equalToConstant: 56).isActive = true
          grid.addArrangedSubview(row)
          for target in targets[start...].prefix(2) {
            let button = KeyboardDeviceButton(target: target, strings: self.strings)
            let id = target.id
            button.addAction(UIAction { _ in
              progress.start(device: id) { report in send(id, report) }
            }, for: .touchUpInside)
            self.buttons[id] = button
            row.addArrangedSubview(button)
          }
          if row.arrangedSubviews.count == 1 { row.addArrangedSubview(UIView()) }
        }
      }
      for target in targets {
        self.buttons[target.id]?.render(target: target, state: progress.states[target.id])
      }
    }
    session.listSendTargets { [weak self] targets in
      guard let self, self.superview != nil, displayed == nil else { return }
      if let targets { self.updateDevices?(targets) } else { self.status.text = self.strings.unavailable }
    }
  }

  private func configureDeviceHeader(_ item: KeyboardClipItem) {
    let title = UILabel()
    title.text = strings.sendTo
    title.font = .systemFont(ofSize: 16, weight: .semibold)
    header.addArrangedSubview(title)
    let summary = UILabel()
    summary.font = .systemFont(ofSize: 13)
    summary.text = item.message
    stack.addArrangedSubview(summary)
    summary.setContentHuggingPriority(.required, for: .vertical)
    status.textAlignment = .center
    status.font = .systemFont(ofSize: 14)
    status.numberOfLines = 2
    status.text = "…"
    stack.addArrangedSubview(status)
  }

  private func scrollable(_ stack: UIStackView, horizontal: Bool) -> UIScrollView {
    let scroll = UIScrollView()
    scroll.showsHorizontalScrollIndicator = false
    stack.translatesAutoresizingMaskIntoConstraints = false
    scroll.addSubview(stack)
    let content = scroll.contentLayoutGuide
    NSLayoutConstraint.activate([
      stack.leadingAnchor.constraint(equalTo: content.leadingAnchor),
      stack.trailingAnchor.constraint(equalTo: content.trailingAnchor),
      stack.topAnchor.constraint(equalTo: content.topAnchor),
      stack.bottomAnchor.constraint(equalTo: content.bottomAnchor),
      horizontal ? stack.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor)
        : stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor)
    ])
    self.stack.addArrangedSubview(scroll)
    return scroll
  }
}
