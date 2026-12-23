import SwiftUI
import UIKit

final class ShareViewController: UIViewController {
  private let model = ShareModel()

  override func viewDidLoad() {
    super.viewDidLoad()
    view.backgroundColor = .systemGroupedBackground
    preferredContentSize = CGSize(width: 540, height: 610)
    let host = UIHostingController(rootView: ShareSheet(model: model))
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
    model.setLocked = { [weak self] locked in self?.isModalInPresentation = locked }
  }

  override func viewDidAppear(_ animated: Bool) {
    super.viewDidAppear(animated)
    guard let context = extensionContext else { return }
    model.finish = { completed in
      // This metadata access neither requests paste permission nor reads
      // content. Preserve the host's manual-only rule across process launch.
      if let url = mobileShareExitVersionURL() {
        try? Data(String(UIPasteboard.general.changeCount).utf8).write(to: url, options: .atomic)
      }
      if completed { context.completeRequest(returningItems: nil) }
      else { context.cancelRequest(withError: CocoaError(.userCancelled)) }
    }
    let inputs = context.inputItems as? [NSExtensionItem] ?? []
    model.prepare(inputs.flatMap { $0.attachments ?? [] })
  }

  override func viewDidDisappear(_ animated: Bool) {
    super.viewDidDisappear(animated)
    if presentedViewController == nil { model.close() }
  }
}
