import SwiftUI
import UIKit

final class ShareViewController: UIViewController {
  private var model: ShareModel?
  private var started = false

  override func viewIsAppearing(_ animated: Bool) {
    super.viewIsAppearing(animated)
    guard !started, let context = extensionContext else { return }
    started = true
    let inputs = context.inputItems as? [NSExtensionItem] ?? []
    let providers = inputs.flatMap { $0.attachments ?? [] }
    if let id = Bundle.main.bundleIdentifier,
       providers.contains(where: { $0.registeredTypeIdentifiers.contains(ShareDraft.hostMarker(for: id)) }) {
      // The presenting app owns the Engine and the original items.
      context.completeRequest(returningItems: nil)
      return
    }

    let model = ShareModel()
    self.model = model
    view.backgroundColor = .systemGroupedBackground
    let host = UIHostingController(rootView: ShareSheet(model: model))
    addChild(host)
    host.view.translatesAutoresizingMaskIntoConstraints = false
    view.addSubview(host.view)
    NSLayoutConstraint.activate([
      host.view.topAnchor.constraint(equalTo: view.topAnchor),
      host.view.bottomAnchor.constraint(equalTo: view.bottomAnchor),
      host.view.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      host.view.trailingAnchor.constraint(equalTo: view.trailingAnchor)
    ])
    host.didMove(toParent: self)
    model.openHost = { [weak self] in
      // Each build registers its own scheme. Never pass a draft or a share route.
      guard let scene = self?.viewIfLoaded?.window?.windowScene,
            let id = Bundle.main.bundleIdentifier, id.hasSuffix(".Share"),
            let url = URL(string: "\(id.dropLast(".Share".count))://open") else { return false }
      return await scene.open(url, options: nil)
    }
    model.setLocked = { [weak self] locked in self?.isModalInPresentation = locked }
    model.finish = { completed in
      // This metadata access neither requests paste permission nor reads
      // content. Preserve the host's manual-only rule across process launch.
      try? recordMobileShareVersion(UIPasteboard.general.changeCount)
      if completed {
        context.completeRequest(returningItems: nil)
      } else {
        context.cancelRequest(withError: CocoaError(.userCancelled))
      }
    }
    model.prepare(providers)
  }

  override func viewDidDisappear(_ animated: Bool) {
    super.viewDidDisappear(animated)
    if isBeingDismissed || presentedViewController == nil { model?.close() }
  }
}
