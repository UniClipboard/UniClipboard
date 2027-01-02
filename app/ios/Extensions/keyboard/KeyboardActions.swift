import UIKit

extension KeyboardViewController {
  // MARK: - Action Wiring

  func wireActions() {
    wireRail()

    wireEditingKeys()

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

  private func wireRail() {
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
      if self.engineSession.isLive {
        guard !self.refreshingDevices else { return }
        self.refreshingDevices = true
        self.renderRail()
        self.engineSession.manualRefresh { [weak self] in
          self?.refreshingDevices = false
          self?.renderRail()
        }
      } else {
        self.reloadFromStore()
        if self.syncIndicator == .error {
          self.syncIndicator = .connecting
          self.renderRail()
          self.engineSession.start(autoSyncEnabled: self.preferences.autoSyncEnabled, strings: self.strings)
        }
      }
    }
  }

  private func wireEditingKeys() {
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
  }

  func wireEngineSession() {
    engineSession.onStateChanged = { [weak self] state, targets in
      guard let self else { return }
      if let targets { self.actionPanel?.updateDevices?(targets) }
      if state == .error || state == .degraded { self.actionPanel?.devicesUnavailable() }
      self.syncIndicator = state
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

  func startPasteboardWatch() {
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

  func stopPasteboardWatch() {
    if let obs = pasteboardObserver {
      NotificationCenter.default.removeObserver(obs)
      pasteboardObserver = nil
    }
    pasteboardPollTimer?.invalidate()
    pasteboardPollTimer = nil
  }
}
