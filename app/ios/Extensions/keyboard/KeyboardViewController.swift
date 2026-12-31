import UIKit

@MainActor
final class KeyboardViewController: UIInputViewController {
  private enum Section: Hashable { case main }

  private let store = KeyboardSnapshotStore()
  private lazy var engineSession = KeyboardEngineSession(store: store)
  private var strings = KeyboardStrings()
  private var preferences = KeyboardPreferences.defaults
  private var pasteboardObserver: NSObjectProtocol?
  private var pasteboardPollTimer: Timer?

  private var allItems: [KeyboardClipItem] = []
  private var displayedItems: [KeyboardClipItem] = []
  private var itemsByID: [String: KeyboardClipItem] = [:]
  private var selectedFilter: KeyboardCategoryFilter = .all
  private var loadState: LoadState = .empty
  private var syncIndicator: KeyboardRailView.SyncIndicatorState = .idle
  private var actedItemID: String?
  private var undoStack = KeyboardUndo()
  private var isEditingDocument = false

  private enum LoadState {
    case loaded
    case empty
    case unavailable
  }

  private let rootStack = UIStackView()
  private let bodyStack = UIStackView()
  private let railView = KeyboardRailView()
  private let canvasContainer = UIView()
  private let stateView = KeyboardStateView()
  private let editBarView = KeyboardEditBarView()
  private weak var expandedRow: KeyboardListRowCell?
  private var sendsByHistory: [String: KeyboardSendProgress] = [:]
  private weak var panelProgress: KeyboardSendProgress?
  private weak var actionPanel: KeyboardActionPanel?
  private var suggestions: [String: (revision: String, values: [KeyboardSuggestion])] = [:]
  private let previewOverlay = KeyboardPreviewOverlayView()
  private let sendStatusPill = KeyboardSendStatusPillView()
  private let toastContainer = UIView()
  private let toastLabel = UILabel()

  private var heightConstraint: NSLayoutConstraint?
  private var toastTask: Task<Void, Never>?
  private var actedClearTask: Task<Void, Never>?
  private let lightImpact = UIImpactFeedbackGenerator(style: .light)
  private let mediumImpact = UIImpactFeedbackGenerator(style: .medium)

  private lazy var collectionView: UICollectionView = {
    let view = UICollectionView(frame: .zero, collectionViewLayout: makeLayout(for: .all))
    view.translatesAutoresizingMaskIntoConstraints = false
    view.backgroundColor = .clear
    view.showsVerticalScrollIndicator = false
    view.alwaysBounceVertical = true
    view.contentInsetAdjustmentBehavior = .never
    #if compiler(>=6.2)
    if #available(iOS 26.0, *) {
      view.topEdgeEffect.isHidden = true
      view.bottomEdgeEffect.isHidden = true
      view.leftEdgeEffect.isHidden = true
      view.rightEdgeEffect.isHidden = true
    }
    #endif
    view.delegate = self
    view.register(KeyboardListRowCell.self, forCellWithReuseIdentifier: KeyboardListRowCell.reuseIdentifier)
    view.register(KeyboardImageTileCell.self, forCellWithReuseIdentifier: KeyboardImageTileCell.reuseIdentifier)

    let longPress = UILongPressGestureRecognizer(target: self, action: #selector(handleCardLongPress(_:)))
    longPress.minimumPressDuration = 0.35
    view.addGestureRecognizer(longPress)
    return view
  }()

  private lazy var dataSource = UICollectionViewDiffableDataSource<Section, String>(
    collectionView: collectionView
  ) { [weak self] collectionView, indexPath, id in
    guard let self, let item = self.itemsByID[id] else {
      let reuseID = (self?.selectedFilter == .image)
        ? KeyboardImageTileCell.reuseIdentifier
        : KeyboardListRowCell.reuseIdentifier
      return collectionView.dequeueReusableCell(withReuseIdentifier: reuseID, for: indexPath)
    }
    let thumb = item.thumbnailFile.flatMap { self.store.thumbnailImage(named: $0) }
    let isActed = self.actedItemID == id

    if self.selectedFilter == .image {
      let cell = collectionView.dequeueReusableCell(
        withReuseIdentifier: KeyboardImageTileCell.reuseIdentifier,
        for: indexPath
      )
      if let tileCell = cell as? KeyboardImageTileCell {
        tileCell.configure(item: item, isActed: isActed, strings: self.strings, thumbnail: thumb)
      }
      return cell
    } else {
      let cell = collectionView.dequeueReusableCell(
        withReuseIdentifier: KeyboardListRowCell.reuseIdentifier,
        for: indexPath
      )
      if let rowCell = cell as? KeyboardListRowCell {
        let isLatest = (indexPath.item == 0 && self.selectedFilter == .all)
        if self.suggestions[id]?.revision != item.revision {
          self.suggestions[id] = (item.revision, KeyboardSuggestions.extract(item, expanded: false))
        }
        rowCell.onReveal = { [weak self, weak rowCell] in
          guard let self, let rowCell else { return }
          if self.expandedRow !== rowCell { self.expandedRow?.setExpanded(false) }
          self.expandedRow = rowCell
          self.sendStatusPill.collapse()
        }
        rowCell.onAction = { [weak self] action in
          guard let self, let current = self.itemsByID[id] else { return }
          // Inserting a suggestion depends on the exact rendered text.
          if case .insert = action, current.message != item.message { return }
          if case .insert = action, self.closeRow() { return }
          self.perform(action, item: current)
        }
        rowCell.configure(item: item, isLatest: isLatest, isActed: isActed, strings: self.strings,
                          canSend: self.hasFullAccess, recommendations: self.suggestions[id]?.values ?? [],
                          thumbnail: thumb)
      }
      return cell
    }
  }

  // MARK: - Lifecycle

  override func viewDidLoad() {
    super.viewDidLoad()
    buildHierarchy()
    wireActions()
    wireEngineSession()
    updateKeyboardLayout()
  }

  override func viewWillAppear(_ animated: Bool) {
    super.viewWillAppear(animated)
    strings = KeyboardStrings()
    preferences = store.loadPreferences()
    lightImpact.prepare()
    if !hasFullAccess && selectedFilter == .image {
      selectedFilter = .all
      collectionView.setCollectionViewLayout(makeLayout(for: .all), animated: false)
    }
    reloadFromStore(showToastOnRefresh: false)
    updateKeyboardLayout()
    renderChrome()
  }

  override func viewWillLayoutSubviews() {
    super.viewWillLayoutSubviews()
    updateKeyboardLayout()
  }

  override func viewDidAppear(_ animated: Bool) {
    super.viewDidAppear(animated)
    store.recordHeartbeat(hasFullAccess: hasFullAccess)
    if hasFullAccess {
      engineSession.start(autoSyncEnabled: preferences.autoSyncEnabled, strings: strings)
      if preferences.autoSyncEnabled {
        startPasteboardWatch()
      }
    }
  }

  override func viewWillDisappear(_ animated: Bool) {
    super.viewWillDisappear(animated)
    undoStack.removeAll()
    closePanel()
    closeRow()
    suggestions.removeAll()
    sendsByHistory.removeAll()
    engineSession.stop()
    stopPasteboardWatch()
    previewOverlay.dismiss()
    sendStatusPill.dismiss(animated: false)
  }

  override func didReceiveMemoryWarning() {
    super.didReceiveMemoryWarning()
    store.clearImageMemoryCache()
    engineSession.handleMemoryWarning()
  }

  override func textDidChange(_ textInput: (any UITextInput)?) {
    super.textDidChange(textInput)
    validateUndo()
  }

  override func selectionDidChange(_ textInput: (any UITextInput)?) {
    super.selectionDidChange(textInput)
    validateUndo()
  }

  private func validateUndo() {
    // Ignore intermediate positions during our own multi-character delete.
    // Late notifications must still match the newly exposed stack entry.
    guard !isEditingDocument else { return }
    if !undoStack.isEmpty { undoStack.validate(at: undoCursor) }
    renderEditBar()
  }

  // MARK: - Layout & Hierarchy

  private func buildHierarchy() {
    view.backgroundColor = .clear

    rootStack.axis = .vertical
    rootStack.spacing = KeyboardLayoutMetrics.sectionGap
    rootStack.translatesAutoresizingMaskIntoConstraints = false
    view.addSubview(rootStack)

    bodyStack.axis = .horizontal
    bodyStack.spacing = KeyboardLayoutMetrics.sectionGap
    bodyStack.alignment = .fill
    bodyStack.translatesAutoresizingMaskIntoConstraints = false

    canvasContainer.translatesAutoresizingMaskIntoConstraints = false
    canvasContainer.addSubview(collectionView)
    canvasContainer.addSubview(stateView)

    bodyStack.addArrangedSubview(railView)
    bodyStack.addArrangedSubview(canvasContainer)

    rootStack.addArrangedSubview(bodyStack)
    rootStack.addArrangedSubview(editBarView)

    // Non-blocking bottom toast anchored above edit bar (never covers #1 latest item).
    toastContainer.translatesAutoresizingMaskIntoConstraints = false
    toastContainer.backgroundColor = KeyboardTheme.accent
    toastContainer.layer.cornerRadius = 14
    toastContainer.layer.cornerCurve = .continuous
    toastContainer.isUserInteractionEnabled = false
    toastContainer.isHidden = true
    toastLabel.translatesAutoresizingMaskIntoConstraints = false
    toastLabel.font = .systemFont(ofSize: 11.5, weight: .semibold)
    toastLabel.textColor = KeyboardTheme.onAccent
    toastContainer.addSubview(toastLabel)
    view.addSubview(sendStatusPill)
    view.addSubview(toastContainer)

    view.addSubview(previewOverlay)

    NSLayoutConstraint.activate([
      rootStack.leadingAnchor.constraint(
        equalTo: view.leadingAnchor, constant: KeyboardLayoutMetrics.outerPaddingHorizontal),
      rootStack.trailingAnchor.constraint(
        equalTo: view.trailingAnchor, constant: -KeyboardLayoutMetrics.outerPaddingHorizontal),
      rootStack.topAnchor.constraint(equalTo: view.topAnchor, constant: KeyboardLayoutMetrics.outerPaddingTop),
      rootStack.bottomAnchor.constraint(
        equalTo: view.bottomAnchor, constant: -KeyboardLayoutMetrics.outerPaddingBottom),

      collectionView.leadingAnchor.constraint(equalTo: canvasContainer.leadingAnchor),
      collectionView.trailingAnchor.constraint(equalTo: canvasContainer.trailingAnchor),
      collectionView.topAnchor.constraint(equalTo: canvasContainer.topAnchor),
      collectionView.bottomAnchor.constraint(equalTo: canvasContainer.bottomAnchor),

      stateView.leadingAnchor.constraint(equalTo: canvasContainer.leadingAnchor),
      stateView.trailingAnchor.constraint(equalTo: canvasContainer.trailingAnchor),
      stateView.topAnchor.constraint(equalTo: canvasContainer.topAnchor),
      stateView.bottomAnchor.constraint(equalTo: canvasContainer.bottomAnchor),

      sendStatusPill.leadingAnchor.constraint(equalTo: canvasContainer.leadingAnchor, constant: 2),
      sendStatusPill.trailingAnchor.constraint(equalTo: canvasContainer.trailingAnchor, constant: -2),
      sendStatusPill.topAnchor.constraint(greaterThanOrEqualTo: rootStack.topAnchor),
      sendStatusPill.bottomAnchor.constraint(equalTo: editBarView.topAnchor, constant: -6),

      toastLabel.leadingAnchor.constraint(equalTo: toastContainer.leadingAnchor, constant: 12),
      toastLabel.trailingAnchor.constraint(equalTo: toastContainer.trailingAnchor, constant: -12),
      toastLabel.topAnchor.constraint(equalTo: toastContainer.topAnchor, constant: 5),
      toastLabel.bottomAnchor.constraint(equalTo: toastContainer.bottomAnchor, constant: -5),
      toastContainer.centerXAnchor.constraint(equalTo: view.centerXAnchor),
      toastContainer.bottomAnchor.constraint(equalTo: editBarView.topAnchor, constant: -8),

      previewOverlay.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      previewOverlay.trailingAnchor.constraint(equalTo: view.trailingAnchor),
      previewOverlay.topAnchor.constraint(equalTo: view.topAnchor),
      previewOverlay.bottomAnchor.constraint(equalTo: view.bottomAnchor)
    ])
  }

  private func updateKeyboardLayout() {
    var phoneScreenSize: CGSize?
    if traitCollection.userInterfaceIdiom == .phone, let window = view.window {
      // An extension window can be attached without a window scene.
      let screen = window.windowScene?.screen ?? window.screen
      let size = screen.bounds.size
      if size.width > 0 && size.height > 0 {
        phoneScreenSize = size
      }
    }

    let showsGlobeButton = needsInputModeSwitchKey
    editBarView.setShowsGlobeButton(showsGlobeButton)
    let target = KeyboardLayoutMetrics.targetHeight(
      phoneScreenSize: phoneScreenSize,
      hasFullAccess: hasFullAccess,
      needsInputModeSwitchKey: showsGlobeButton
    )
    if let existing = heightConstraint {
      if existing.constant != target {
        existing.constant = target
      }
    } else {
      let constraint = view.heightAnchor.constraint(equalToConstant: target)
      constraint.priority = .required - 1
      constraint.isActive = true
      heightConstraint = constraint
    }
  }

  private func makeLayout(for filter: KeyboardCategoryFilter) -> UICollectionViewLayout {
    if filter == .image {
      let itemSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(0.5), heightDimension: .absolute(106))
      let item = NSCollectionLayoutItem(layoutSize: itemSize)
      let groupSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(1.0), heightDimension: .absolute(106))
      let group = NSCollectionLayoutGroup.horizontal(layoutSize: groupSize, repeatingSubitem: item, count: 2)
      group.interItemSpacing = .fixed(7)
      let section = NSCollectionLayoutSection(group: group)
      section.interGroupSpacing = 7
      section.contentInsets = NSDirectionalEdgeInsets(top: 1, leading: 1, bottom: 4, trailing: 1)
      return UICollectionViewCompositionalLayout(section: section)
    } else {
      let itemSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(1.0), heightDimension: .estimated(62))
      let item = NSCollectionLayoutItem(layoutSize: itemSize)
      let groupSize = NSCollectionLayoutSize(widthDimension: .fractionalWidth(1.0), heightDimension: .estimated(62))
      let group = NSCollectionLayoutGroup.vertical(layoutSize: groupSize, subitems: [item])
      let section = NSCollectionLayoutSection(group: group)
      section.interGroupSpacing = 6
      section.contentInsets = NSDirectionalEdgeInsets(top: 1, leading: 1, bottom: 4, trailing: 1)
      return UICollectionViewCompositionalLayout(section: section)
    }
  }

  // MARK: - Action Wiring

  private func wireActions() {
    railView.onSelectFilter = { [weak self] filter in
      guard let self else { return }
      self.triggerFeedback()
      guard filter != self.selectedFilter else { return }
      let layoutChanged = (self.selectedFilter == .image) != (filter == .image)
      self.selectedFilter = filter
      self.previewOverlay.dismiss()
      self.sendStatusPill.collapse()
      if layoutChanged {
        self.collectionView.setCollectionViewLayout(self.makeLayout(for: filter), animated: false)
      }
      self.applyFilteredItems(scrollToTop: true)
      self.renderRail()
    }

    railView.onTapRefresh = { [weak self] in
      guard let self, self.hasFullAccess else { return }
      self.triggerFeedback()
      self.syncIndicator = .syncing
      self.renderRail()
      if self.engineSession.isLive {
        self.engineSession.manualRefresh()
      } else {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in
          self?.reloadFromStore(showToastOnRefresh: true)
        }
      }
    }

    editBarView.onUndo = { [weak self] in
      guard let self else { return }
      self.triggerFeedback()
      self.performUndo()
    }

    editBarView.onSpace = { [weak self] in
      guard let self else { return }
      self.triggerFeedback()
      self.insertUndoableText(" ")
    }

    editBarView.onScrubCursor = { [weak self] offset in
      guard let self, offset != 0 else { return }
      self.undoStack.removeAll()
      self.textDocumentProxy.adjustTextPosition(byCharacterOffset: offset)
      self.renderEditBar()
    }

    editBarView.onReturn = { [weak self] in
      guard let self else { return }
      self.triggerFeedback()
      self.textDocumentProxy.insertText("\n")
      self.undoStack.removeAll()
      self.renderEditBar()
    }

    editBarView.onDeleteBackward = { [weak self] isRepeating in
      guard let self else { return }
      if !isRepeating { self.triggerFeedback() }
      self.textDocumentProxy.deleteBackward()
      self.undoStack.removeAll()
      self.renderEditBar()
    }

    editBarView.onAdvanceInputMode = { [weak self] in
      self?.advanceToNextInputMode()
    }

    editBarView.onDismissKeyboard = { [weak self] in
      self?.dismissKeyboard()
    }

    previewOverlay.onClose = { [weak self] in
      self?.previewOverlay.dismiss()
    }

    previewOverlay.onTogglePin = { [weak self] item in
      guard let self else { return }
      self.triggerFeedback()
      self.togglePin(itemID: item.id)
    }

    previewOverlay.onPrimaryAction = { [weak self] item in
      guard let self else { return }
      self.previewOverlay.dismiss()
      self.activateItem(item)
    }

    sendStatusPill.onRetryDevice = { [weak self] historyID, deviceID in
      guard let self, self.hasFullAccess else { return }
      self.triggerFeedback()
      self.engineSession.retrySend(historyID: historyID, deviceID: deviceID)
    }
  }

  private func wireEngineSession() {
    engineSession.onStateChanged = { [weak self] state, targets in
      guard let self else { return }
      if let targets { self.actionPanel?.updateDevices?(targets) }
      switch state {
      case .connecting:
        self.syncIndicator = .syncing
      case .connected, .degraded, .idle:
        self.syncIndicator = .idle
      case .error:
        self.syncIndicator = .error
      }
      self.renderRail()
    }
    engineSession.onItemsUpdated = { [weak self] items in
      guard let self, self.hasFullAccess else { return }
      self.allItems = items
      self.loadState = items.isEmpty ? .empty : .loaded
      self.renderChrome()
      self.applyFilteredItems(scrollToTop: false)
    }
    engineSession.onToast = { [weak self] text in
      self?.showToast(text)
    }
    engineSession.onSendBatchUpdated = { [weak self] batch in
      guard let self else { return }
      if let batch {
        self.sendStatusPill.update(batch: batch, strings: self.strings)
      } else {
        self.sendStatusPill.dismiss(animated: false)
      }
    }
  }

  private func startPasteboardWatch() {
    stopPasteboardWatch()
    pasteboardObserver = NotificationCenter.default.addObserver(
      forName: UIPasteboard.changedNotification,
      object: nil,
      queue: .main
    ) { [weak self] _ in
      Task { @MainActor [weak self] in
        self?.engineSession.checkClipboardChange()
      }
    }
    pasteboardPollTimer = Timer.scheduledTimer(withTimeInterval: 0.6, repeats: true) { [weak self] _ in
      Task { @MainActor [weak self] in
        self?.engineSession.checkClipboardChange()
      }
    }
  }

  private func stopPasteboardWatch() {
    if let obs = pasteboardObserver {
      NotificationCenter.default.removeObserver(obs)
      pasteboardObserver = nil
    }
    pasteboardPollTimer?.invalidate()
    pasteboardPollTimer = nil
  }

  // MARK: - Store Loading & Rendering

  private func reloadFromStore(showToastOnRefresh: Bool) {
    store.recordHeartbeat(hasFullAccess: hasFullAccess)
    let result = store.loadSnapshot(hasFullAccess: hasFullAccess)
    switch result {
    case .loaded(let items, _, _):
      allItems = items
      loadState = .loaded
      syncIndicator = .idle
      if showToastOnRefresh && hasFullAccess {
        showToast(strings.toastSynced)
      }
    case .empty:
      allItems = []
      loadState = .empty
      syncIndicator = .idle
      if showToastOnRefresh && hasFullAccess {
        showToast(strings.toastSynced)
      }
    case .unavailable:
      allItems = []
      loadState = .unavailable
      syncIndicator = .error
    }

    renderChrome()
    applyFilteredItems(scrollToTop: false)
  }

  private func renderChrome() {
    renderRail()
    renderEditBar()
  }

  private func renderRail() {
    let pinnedCount = KeyboardCategoryFilter.pinned.filter(allItems).count
    railView.configure(
      selectedFilter: selectedFilter,
      pinnedCount: pinnedCount,
      syncState: syncIndicator,
      hasFullAccess: hasFullAccess,
      strings: strings
    )
  }

  private func renderEditBar() {
    let returnType = textDocumentProxy.returnKeyType ?? .default
    editBarView.configure(
      canUndo: !undoStack.isEmpty,
      returnTitle: strings.returnTitle(for: returnType),
      strings: strings
    )
  }

  private func applyFilteredItems(scrollToTop: Bool) {
    closeRow()
    let valid = Set(allItems.map(\.id))
    suggestions = suggestions.filter { valid.contains($0.key) }
    sendsByHistory = sendsByHistory.filter { $0.value === panelProgress || $0.value.hasActiveSend }
    if loadState == .unavailable {
      displayedItems = []
      itemsByID = [:]
      dataSource.applySnapshotUsingReloadData(NSDiffableDataSourceSnapshot<Section, String>())
      collectionView.isHidden = true
      stateView.isHidden = false
      stateView.configure(
        symbol: "exclamationmark.triangle",
        symbolColor: KeyboardTheme.tintAmber,
        title: strings.errorTitle,
        message: strings.errorMessage,
        actionTitle: strings.retryButton,
        action: { [weak self] in self?.reloadFromStore(showToastOnRefresh: true) }
      )
      return
    }

    let filtered = selectedFilter.filter(allItems)
    displayedItems = filtered
    itemsByID = Dictionary(uniqueKeysWithValues: filtered.map { ($0.id, $0) })

    if filtered.isEmpty {
      dataSource.applySnapshotUsingReloadData(NSDiffableDataSourceSnapshot<Section, String>())
      collectionView.isHidden = true
      stateView.isHidden = false
      let emptyInfo: (symbol: String, title: String, message: String)
      let emptyMessage = hasFullAccess ? strings.emptyAllMessage : strings.emptyLocalMessage
      switch selectedFilter {
      case .all: emptyInfo = ("tray", strings.emptyAllTitle, emptyMessage)
      case .pinned:
        let message = hasFullAccess ? strings.emptyPinnedMessage : strings.emptyLocalPinnedMessage
        emptyInfo = ("pin", strings.emptyPinnedTitle, message)
      case .url: emptyInfo = ("link", strings.emptyLinksTitle, emptyMessage)
      case .image: emptyInfo = ("photo", strings.emptyImagesTitle, strings.emptyAllMessage)
      }
      stateView.configure(
        symbol: emptyInfo.symbol,
        title: emptyInfo.title,
        message: emptyInfo.message
      )
      return
    }

    stateView.isHidden = true
    collectionView.isHidden = false
    var snapshot = NSDiffableDataSourceSnapshot<Section, String>()
    snapshot.appendSections([.main])
    snapshot.appendItems(filtered.map(\.id), toSection: .main)
    dataSource.applySnapshotUsingReloadData(snapshot)
    if scrollToTop {
      collectionView.setContentOffset(.zero, animated: false)
    }
  }

  // MARK: - Item Activation, Undo, Pin & Preview

  private func activateItem(_ item: KeyboardClipItem) {
    guard hasFullAccess || item.kind != .image else { return }
    triggerFeedback()
    flashActed(itemID: item.id)

    if item.kind == .image {
      guard let image = store.copyableImage(for: item) else {
        showToast(strings.toastImageUnavailable)
        return
      }
      switch IOSClipboard.write(.image(image), to: UIPasteboard.general) {
      case .applied(let snapshot):
        store.recordPasteboardState(snapshot.version, handling: .applied)
        showToast(strings.toastImageCopied)
      case .unconfirmed(let snapshot):
        if let snapshot { store.recordPasteboardState(snapshot.version, handling: .unconfirmed) }
        engineSession.retainUnconfirmedClipboardWrite(snapshot)
        showToast(strings.toastImageUnavailable)
      case .unavailable:
        showToast(strings.toastImageUnavailable)
      }
      return
    }

    let text = item.message
    guard !text.isEmpty else { return }
    insertUndoableText(text)
    showToast(strings.toastInserted)
  }

  private var undoCursor: KeyboardUndo.Cursor {
    let proxy = textDocumentProxy
    return KeyboardUndo.Cursor(document: proxy.documentIdentifier,
                               before: proxy.documentContextBeforeInput,
                               after: proxy.documentContextAfterInput,
                               selected: proxy.selectedText)
  }

  private func insertUndoableText(_ text: String) {
    undoStack.record(text, at: undoCursor)
    isEditingDocument = true
    textDocumentProxy.insertText(text)
    isEditingDocument = false
    renderEditBar()
  }

  private func performUndo() {
    guard !isEditingDocument, let count = undoStack.pop(at: undoCursor) else {
      renderEditBar()
      showToast(strings.toastNothingToUndo)
      return
    }
    isEditingDocument = true
    for _ in 0..<count {
      textDocumentProxy.deleteBackward()
    }
    isEditingDocument = false
    renderEditBar()
    showToast(strings.toastUndone)
  }

  private func togglePin(itemID: String) {
    guard hasFullAccess, let idx = allItems.firstIndex(where: { $0.id == itemID }) else { return }
    allItems[idx].pinned.toggle()
    let updated = allItems[idx]
    previewOverlay.dismiss()
    renderRail()
    applyFilteredItems(scrollToTop: false)
    showToast(updated.pinned ? strings.toastPinned : strings.toastUnpinned)
    engineSession.togglePin(historyID: updated.id, pinned: updated.pinned) { [weak self] handled in
      if !handled, let self, self.hasFullAccess {
        self.store.enqueuePinChange(historyID: updated.id, pinned: updated.pinned)
      }
    }
  }

  @objc private func handleCardLongPress(_ gesture: UILongPressGestureRecognizer) {
    guard gesture.state == .began else { return }
    sendStatusPill.collapse()
    let point = gesture.location(in: collectionView)
    guard let indexPath = collectionView.indexPathForItem(at: point),
          indexPath.item < displayedItems.count else { return }
    let item = displayedItems[indexPath.item]
    guard hasFullAccess || item.kind != .image else { return }
    if preferences.hapticEnabled {
      mediumImpact.impactOccurred()
    }
    if item.kind != .image {
      perform(.split, item: item)
      return
    }
    closeRow()
    let image = store.copyableImage(for: item)
    previewOverlay.present(item: item, image: image, allowsPinning: hasFullAccess, strings: strings)
  }

  @discardableResult
  private func closeRow() -> Bool {
    let wasOpen = expandedRow?.expanded == true
    expandedRow?.setExpanded(false)
    expandedRow = nil
    return wasOpen
  }

  private func closePanel() {
    panelProgress?.detach()
    panelProgress = nil
    actionPanel?.removeFromSuperview()
    actionPanel = nil
  }

  private func perform(_ action: KeyboardListRowCell.Action, item: KeyboardClipItem) {
    closeRow()
    sendStatusPill.collapse()
    triggerFeedback()
    if case .insert(let text) = action {
      insertUndoableText(text)
      flashActed(itemID: item.id)
      return
    }
    closePanel()
    let panel = KeyboardActionPanel(strings: strings) { [weak self] in self?.closePanel() }
    actionPanel = panel
    view.addSubview(panel)
    NSLayoutConstraint.activate([
      panel.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      panel.trailingAnchor.constraint(equalTo: view.trailingAnchor),
      panel.topAnchor.constraint(equalTo: view.topAnchor),
      panel.bottomAnchor.constraint(equalTo: view.bottomAnchor)
    ])
    switch action {
    case .split:
      panel.showWords(item: item, allowPin: hasFullAccess) { [weak self] in
        self?.closePanel()
        self?.togglePin(itemID: item.id)
      } insert: { [weak self] text in
        self?.closePanel()
        self?.perform(.insert(text), item: item)
      }
    case .send:
      guard hasFullAccess else { closePanel(); return }
      let progress = sendsByHistory[item.id] ?? KeyboardSendProgress()
      sendsByHistory[item.id] = progress
      panelProgress = progress
      panel.showDevices(
        item: item, session: engineSession, progress: progress
      ) { [weak self, weak panel] deviceID, report in
        guard let self, let panel, self.actionPanel === panel, self.hasFullAccess,
              self.itemsByID[item.id] != nil else {
          report(.blocked)
          return
        }
        self.engineSession.send(historyID: item.id, deviceID: deviceID, report: report)
      }
    case .insert: break
    }
  }

  private func flashActed(itemID: String) {
    actedItemID = itemID
    reconfigureItem(itemID)
    actedClearTask?.cancel()
    actedClearTask = Task { @MainActor [weak self] in
      try? await Task.sleep(for: .milliseconds(650))
      guard let self, !Task.isCancelled else { return }
      let prev = self.actedItemID
      self.actedItemID = nil
      if let prev { self.reconfigureItem(prev) }
    }
  }

  private func reconfigureItem(_ id: String) {
    var snap = dataSource.snapshot()
    guard snap.itemIdentifiers.contains(id) else { return }
    snap.reconfigureItems([id])
    dataSource.apply(snap, animatingDifferences: false)
  }

  private func showToast(_ text: String) {
    sendStatusPill.setTemporarilySuppressed(true)
    toastLabel.text = text
    toastContainer.isHidden = false
    toastContainer.alpha = 0
    toastContainer.transform = CGAffineTransform(translationX: 0, y: 6)
    UIView.animate(withDuration: 0.16) {
      self.toastContainer.alpha = 1
      self.toastContainer.transform = .identity
    }
    toastTask?.cancel()
    toastTask = Task { @MainActor [weak self] in
      try? await Task.sleep(for: .milliseconds(1450))
      guard let self, !Task.isCancelled else { return }
      UIView.animate(withDuration: 0.2, animations: {
        self.toastContainer.alpha = 0
      }, completion: { _ in
        if self.toastContainer.alpha == 0 {
          self.toastContainer.isHidden = true
          self.sendStatusPill.setTemporarilySuppressed(false)
        }
      })
    }
  }

  private func triggerFeedback() {
    if preferences.soundEnabled {
      UIDevice.current.playInputClick()
    }
    if preferences.hapticEnabled {
      lightImpact.impactOccurred()
    }
  }
}

extension KeyboardViewController: UICollectionViewDelegate {
  func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
    sendStatusPill.collapse()
    guard !closeRow(), indexPath.item < displayedItems.count else { return }
    activateItem(displayedItems[indexPath.item])
  }

  func scrollViewWillBeginDragging(_ scrollView: UIScrollView) {
    closeRow()
    sendStatusPill.collapse()
  }
}
