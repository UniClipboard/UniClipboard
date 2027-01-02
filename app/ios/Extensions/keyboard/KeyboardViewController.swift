import UIKit

@MainActor
final class KeyboardViewController: UIInputViewController {
  enum Section: Hashable { case main }

  let store = KeyboardSnapshotStore()
  lazy var engineSession = KeyboardEngineSession(store: store)
  var strings = KeyboardStrings()
  var preferences = KeyboardPreferences.defaults
  var pasteboardObserver: NSObjectProtocol?
  var pasteboardPollTimer: Timer?

  var allItems: [KeyboardClipItem] = []
  var displayedItems: [KeyboardClipItem] = []
  var itemsByID: [String: KeyboardClipItem] = [:]
  var selectedFilter: KeyboardCategoryFilter = .all
  var loadState: LoadState = .empty
  var syncIndicator: KeyboardEngineSession.ConnectionState = .idle
  var refreshingDevices = false
  var actedItemID: String?
  var undoStack = KeyboardUndo()
  var isEditingDocument = false

  enum LoadState {
    case loaded
    case empty
    case unavailable
  }

  let rootStack = UIStackView()
  let bodyStack = UIStackView()
  let railView = KeyboardRailView()
  let canvasContainer = UIView()
  let stateView = KeyboardStateView()
  let editBarView = KeyboardEditBarView()
  weak var expandedRow: KeyboardListRowCell?
  var sendsByHistory: [String: KeyboardSendProgress] = [:]
  weak var panelProgress: KeyboardSendProgress?
  weak var actionPanel: KeyboardActionPanel?
  var suggestions: [String: (revision: String, values: [KeyboardSuggestion])] = [:]
  let previewOverlay = KeyboardPreviewOverlayView()
  let sendStatusPill = KeyboardSendStatusPillView()
  let toastContainer = UIView()
  let toastLabel = UILabel()

  var heightConstraint: NSLayoutConstraint?
  var textLoad: Task<Void, Never>?
  var toastTask: Task<Void, Never>?
  var actedClearTask: Task<Void, Never>?
  let lightImpact = UIImpactFeedbackGenerator(style: .light)
  let mediumImpact = UIImpactFeedbackGenerator(style: .medium)

  lazy var collectionView: UICollectionView = {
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

  lazy var dataSource = UICollectionViewDiffableDataSource<Section, String>(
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
        let flags = KeyboardListRowCell.Flags(isLatest: isLatest, isActed: isActed, canSend: self.hasFullAccess)
        rowCell.configure(item: item, flags: flags, strings: self.strings,
                          recommendations: self.suggestions[id]?.values ?? [], thumbnail: thumb)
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
    syncIndicator = .idle
    refreshingDevices = false
    reloadFromStore()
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
    textLoad?.cancel()
    validateUndo()
  }

  override func selectionDidChange(_ textInput: (any UITextInput)?) {
    super.selectionDidChange(textInput)
    textLoad?.cancel()
    validateUndo()
  }

  private func validateUndo() {
    // Ignore intermediate positions during our own multi-character delete.
    // Late notifications must still match the newly exposed stack entry.
    guard !isEditingDocument else { return }
    if !undoStack.isEmpty { undoStack.validate(at: undoCursor) }
    renderEditBar()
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
