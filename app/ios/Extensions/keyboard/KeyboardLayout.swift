import UIKit

extension KeyboardViewController {
  // MARK: - Layout & Hierarchy

  func buildHierarchy() {
    view.backgroundColor = .clear

    buildStacks()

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

  private func buildStacks() {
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
  }

  func updateKeyboardLayout() {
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

  func makeLayout(for filter: KeyboardCategoryFilter) -> UICollectionViewLayout {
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
}
