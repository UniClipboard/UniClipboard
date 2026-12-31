import UIKit

extension KeyboardViewController {
  // MARK: - Item Activation, Undo, Pin & Preview

  func activateItem(_ item: KeyboardClipItem) {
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

  var undoCursor: KeyboardUndo.Cursor {
    let proxy = textDocumentProxy
    return KeyboardUndo.Cursor(document: proxy.documentIdentifier,
                               before: proxy.documentContextBeforeInput,
                               after: proxy.documentContextAfterInput,
                               selected: proxy.selectedText)
  }

  func insertUndoableText(_ text: String) {
    undoStack.record(text, at: undoCursor)
    isEditingDocument = true
    textDocumentProxy.insertText(text)
    isEditingDocument = false
    renderEditBar()
  }

  func performUndo() {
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

  func togglePin(itemID: String) {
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

  @objc func handleCardLongPress(_ gesture: UILongPressGestureRecognizer) {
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
  func closeRow() -> Bool {
    let wasOpen = expandedRow?.expanded == true
    expandedRow?.setExpanded(false)
    expandedRow = nil
    return wasOpen
  }

  func closePanel() {
    panelProgress?.detach()
    panelProgress = nil
    actionPanel?.removeFromSuperview()
    actionPanel = nil
  }

  func perform(_ action: KeyboardListRowCell.Action, item: KeyboardClipItem) {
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

  func showToast(_ text: String) {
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

  func triggerFeedback() {
    if preferences.soundEnabled {
      UIDevice.current.playInputClick()
    }
    if preferences.hapticEnabled {
      lightImpact.impactOccurred()
    }
  }
}
