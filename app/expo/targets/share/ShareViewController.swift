import SwiftUI
import UIKit

final class ShareViewController: UIViewController {
  private let model = ShareModel()

  override func viewDidLoad() {
    super.viewDidLoad()
    view.backgroundColor = .systemGroupedBackground
    let host = UIHostingController(rootView: SharePresentation(model: model))
    addChild(host)
    host.view.translatesAutoresizingMaskIntoConstraints = false
    view.addSubview(host.view)
    NSLayoutConstraint.activate([
      host.view.topAnchor.constraint(equalTo: view.topAnchor),
      host.view.bottomAnchor.constraint(equalTo: view.bottomAnchor),
      host.view.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      host.view.trailingAnchor.constraint(equalTo: view.trailingAnchor),
    ])
    host.didMove(toParent: self)
    model.openHost = { [weak self] in
      // Expo registers a separate scheme for each build. Never pass a draft or a share route.
      guard let scene = self?.viewIfLoaded?.window?.windowScene,
            let id = Bundle.main.bundleIdentifier, id.hasSuffix(".Share"),
            let url = URL(string: "\(id.dropLast(".Share".count))://open") else { return false }
      return await scene.open(url, options: nil)
    }
    model.setLocked = { [weak self] locked in self?.isModalInPresentation = locked }
  }

  override func viewIsAppearing(_ animated: Bool) {
    super.viewIsAppearing(animated)
    guard let context = extensionContext, model.finish == nil, model.phase != .closing else { return }
    model.finish = { completed in
      // This metadata access neither requests paste permission nor reads
      // content. Preserve the host's manual-only rule across process launch.
      try? recordMobileShareVersion(UIPasteboard.general.changeCount)
      if completed { context.completeRequest(returningItems: nil) }
      else { context.cancelRequest(withError: CocoaError(.userCancelled)) }
    }
    let inputs = context.inputItems as? [NSExtensionItem] ?? []
    model.prepare(inputs.flatMap { $0.attachments ?? [] })
  }

  override func viewDidDisappear(_ animated: Bool) {
    super.viewDidDisappear(animated)
    if isBeingDismissed || presentedViewController == nil { model.close() }
  }
}

private struct SharePresentation: View {
  let model: ShareModel
  @State private var presented = true

  var body: some View {
    Color.clear
      .sheet(isPresented: $presented, onDismiss: model.close) {
        ShareSheet(model: model)
          .presentationDetents([.medium, .large])
          .presentationDragIndicator(.visible)
      }
  }
}
