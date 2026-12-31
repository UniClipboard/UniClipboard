import UIKit

extension KeyboardViewController {
  // MARK: - Store Loading & Rendering

  func reloadFromStore(showToastOnRefresh: Bool) {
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

  func renderChrome() {
    renderRail()
    renderEditBar()
  }

  func renderRail() {
    let pinnedCount = KeyboardCategoryFilter.pinned.filter(allItems).count
    railView.configure(
      selectedFilter: selectedFilter,
      pinnedCount: pinnedCount,
      syncState: syncIndicator,
      hasFullAccess: hasFullAccess,
      strings: strings
    )
  }

  func renderEditBar() {
    let returnType = textDocumentProxy.returnKeyType ?? .default
    editBarView.configure(
      canUndo: !undoStack.isEmpty,
      returnTitle: strings.returnTitle(for: returnType),
      strings: strings
    )
  }

  func applyFilteredItems(scrollToTop: Bool) {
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
      showEmptyState()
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

  private func showEmptyState() {
    dataSource.applySnapshotUsingReloadData(NSDiffableDataSourceSnapshot<Section, String>())
    collectionView.isHidden = true
    stateView.isHidden = false
    func show(_ symbol: String, _ title: String, _ message: String) {
      stateView.configure(symbol: symbol, title: title, message: message)
    }
    let emptyMessage = hasFullAccess ? strings.emptyAllMessage : strings.emptyLocalMessage
    switch selectedFilter {
    case .all: show("tray", strings.emptyAllTitle, emptyMessage)
    case .pinned:
      let message = hasFullAccess ? strings.emptyPinnedMessage : strings.emptyLocalPinnedMessage
      show("pin", strings.emptyPinnedTitle, message)
    case .url: show("link", strings.emptyLinksTitle, emptyMessage)
    case .image: show("photo", strings.emptyImagesTitle, strings.emptyAllMessage)
    }
  }
}
