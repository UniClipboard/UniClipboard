import UIKit

extension KeyboardViewController {
  // MARK: - Item Activation, Undo, Pin & Preview

  func activateItem(_ item: KeyboardClipItem) {
    guard hasFullAccess || item.kind != .image else { return }
    closePanel()
    triggerFeedback()

    if item.kind == .image {
      guard let image = store.copyableImage(for: item) else {
        showToast(strings.toastImageUnavailable)
        return
      }
      switch IOSClipboard.write(.image(image), to: UIPasteboard.general) {
      case .applied(let snapshot):
        store.recordPasteboardState(snapshot.version, handling: .applied)
        flashActed(itemID: item.id)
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

    resolveText(item, split: false)
  }

  private func resolveText(_ item: KeyboardClipItem, split: Bool) {
    guard item.truncated else {
      useText(item.message, item: item, split: split)
      return
    }
    guard let file = item.textFile, let directory = store.imagesDir else {
      openPanel().showTextNotice(proceed: nil)
      return
    }
    let cursor = undoCursor
    textLoad = Task { [weak self] in
      let text = await Task.detached(priority: .userInitiated) {
        KeyboardTextPolicy.load(file, in: directory)
      }.value
      guard let self, !Task.isCancelled, self.viewIfLoaded?.window != nil,
            self.undoCursor == cursor, self.itemsByID[item.id]?.textFile == file else { return }
      self.textLoad = nil
      guard let text else {
        self.openPanel().showTextNotice(proceed: nil)
        return
      }
      self.useText(text, item: item, split: split)
    }
  }

  private func useText(_ text: String, item: KeyboardClipItem, split: Bool) {
    guard !text.isEmpty else { return }
    if split {
      openPanel().showWords(item: item, text: text, allowPin: hasFullAccess) { [weak self] in
        self?.closePanel()
        self?.togglePin(itemID: item.id)
      } insert: { [weak self] selection in
        self?.closePanel()
        self?.perform(.insert(selection), item: item)
      }
      return
    }
    switch KeyboardTextPolicy.action(bytes: text.utf8.count) {
    case .insert:
      commitText(text, item: item)
    case .confirm:
      let cursor = undoCursor
      let panel = openPanel()
      panel.showTextNotice { [weak self, weak panel] in
        guard let self, let panel, self.actionPanel === panel else { return }
        self.closePanel()
        // Sync and pin updates can change the revision without changing the body.
        guard self.undoCursor == cursor, let file = item.textFile,
              self.itemsByID[item.id]?.textFile == file else { return }
        self.commitText(text, item: item)
      }
    case .copyInApp:
      openPanel().showTextNotice(proceed: nil)
    }
  }

  private func commitText(_ text: String, item: KeyboardClipItem) {
    insertUndoableText(text)
    flashActed(itemID: item.id)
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
    textLoad?.cancel()
    textLoad = nil
    panelProgress?.detach()
    panelProgress = nil
    actionPanel?.removeFromSuperview()
    actionPanel = nil
  }

  func perform(_ action: KeyboardListRowCell.Action, item: KeyboardClipItem) {
    closeRow()
    sendStatusPill.collapse()
    triggerFeedback()
    closePanel()
    switch action {
    case .insert(let text):
      useText(text, item: item, split: false)
    case .split:
      resolveText(item, split: true)
    case .send:
      guard hasFullAccess else { return }
      let panel = openPanel()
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
    }
  }

  private func openPanel() -> KeyboardActionPanel {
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
    return panel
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
