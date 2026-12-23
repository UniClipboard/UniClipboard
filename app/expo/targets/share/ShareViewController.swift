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

// The extension sits in an opaque system container. Reuse the staged thumbnail
// behind the picker without requesting another representation from the source.
private struct SharePresentation: View {
  @ObservedObject var model: ShareModel
  @State private var presented = true

  var body: some View {
    GeometryReader { bounds in
      if let first = model.items.first {
        Group {
          if let thumbnail = first.thumbnail {
            Image(uiImage: thumbnail).resizable().scaledToFit()
              .clipShape(RoundedRectangle(cornerRadius: 16))
              .frame(maxWidth: 160, maxHeight: 160)
          } else {
            Image(systemName: first.symbol).font(.system(size: 52, weight: .medium))
              .foregroundStyle(.orange).frame(width: 108, height: 108)
              .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 24))
          }
        }
        .shadow(color: .black.opacity(0.08), radius: 12, y: 5)
        .frame(width: bounds.size.width, height: bounds.size.height * 0.44)
        .accessibilityHidden(true)
      }
    }
    .sheet(isPresented: $presented, onDismiss: model.close) {
      ShareSheet(model: model)
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }
  }
}
