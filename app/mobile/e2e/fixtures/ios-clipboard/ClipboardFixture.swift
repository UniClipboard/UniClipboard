import UIKit
import CryptoKit
import UniformTypeIdentifiers

@main
final class ClipboardFixtureDelegate: UIResponder, UIApplicationDelegate {}

@objc(ClipboardFixtureSceneDelegate)
final class ClipboardFixtureSceneDelegate: UIResponder, UIWindowSceneDelegate {
  var window: UIWindow?
  private let status = UILabel()
  private let share = UIButton(type: .system)
  private let input = UITextField()
  private var didPublishClipboardImage = false
  private var didSeedClipboard = false
  private var didFocusInput = false

  func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
    guard let windowScene = scene as? UIWindowScene else { return }
    let viewController = UIViewController()
    viewController.view.backgroundColor = .systemBackground
    share.setTitle("Share fixture text", for: .normal)
    share.addTarget(self, action: #selector(shareText), for: .touchUpInside)
    share.isHidden = UserDefaults.standard.string(forKey: "shareText") == nil
    input.placeholder = "Tap to show keyboard"
    input.borderStyle = .roundedRect
    input.autocorrectionType = .no
    input.isHidden = !UserDefaults.standard.bool(forKey: "keyboardInput")
    input.widthAnchor.constraint(equalToConstant: 280).isActive = true
    let clipboardControls = UserDefaults.standard.bool(forKey: "clipboardControls")
    let clipboardButtons = clipboardControls ? makeClipboardButtons() : []
    let content = UIStackView(arrangedSubviews: [status, input, share] + clipboardButtons)
    content.axis = .vertical
    content.alignment = .center
    content.spacing = 16
    content.translatesAutoresizingMaskIntoConstraints = false
    viewController.view.addSubview(content)
    NSLayoutConstraint.activate([
      content.centerXAnchor.constraint(equalTo: viewController.view.centerXAnchor),
      content.centerYAnchor.constraint(equalTo: viewController.view.centerYAnchor)
    ])
    let window = UIWindow(windowScene: windowScene)
    window.rootViewController = viewController
    self.window = window
    window.makeKeyAndVisible()
  }

  func sceneDidBecomeActive(_ scene: UIScene) {
    if UserDefaults.standard.bool(forKey: "clipboardControls") ||
       UserDefaults.standard.string(forKey: "shareText") != nil {
      status.text = "Clipboard fixture ready"
      return
    }
    let imageData = UserDefaults.standard.string(forKey: "clipboardImageFile").flatMap {
      try? Data(contentsOf: URL(fileURLWithPath: $0), options: .mappedIfSafe)
    } ?? UserDefaults.standard.string(forKey: "clipboardImageBase64").flatMap { Data(base64Encoded: $0) }
    if let type = UserDefaults.standard.string(forKey: "clipboardImageType"),
       let data = imageData, !data.isEmpty {
      if !didPublishClipboardImage {
        didPublishClipboardImage = true
        UIPasteboard.general.setItems([[type: data]], options: [.localOnly: true])
        recordImageReceipt(type: type, source: data)
      }
    } else if !didSeedClipboard {
      didSeedClipboard = true
      if let text = UserDefaults.standard.string(forKey: "clipboardText"), !text.isEmpty {
        UIPasteboard.general.string = text
      } else {
        UIPasteboard.general.items = []
      }
      if let nonce = UserDefaults.standard.string(forKey: "seedReceipt"),
         let directory = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first {
        try? Data(nonce.utf8).write(to: directory.appendingPathComponent("seed.ready"), options: .atomic)
      }
    }
    status.text = "Clipboard fixture ready"
    if !didFocusInput && !input.isHidden {
      didFocusInput = true
      input.becomeFirstResponder()
    }
  }

  private func makeClipboardButtons() -> [UIButton] {
    struct Action {
      let id: String
      let title: String
      let text: String?
    }
    let actions = [
      Action(id: "clipboard-fixture-clear", title: "Clear clipboard", text: nil),
      Action(id: "clipboard-fixture-permission", title: "Copy permission sample", text: "Unic Mobile Permission E2E"),
      Action(id: "clipboard-fixture-confirmed", title: "Copy manual read sample", text: "Unic Mobile Confirmed E2E"),
      Action(id: "clipboard-fixture-automatic", title: "Copy automatic read sample", text: "Unic Mobile E2E")
    ]
    return actions.map { action in
      let button = UIButton(type: .system, primaryAction: UIAction(title: action.title) { [weak self] _ in
        if let text = action.text {
          UIPasteboard.general.string = text
        } else {
          UIPasteboard.general.items = []
        }
        self?.status.text = "Clipboard fixture updated"
      })
      button.accessibilityIdentifier = action.id
      return button
    }
  }

  private func recordImageReceipt(type: String, source: Data) {
    let board = UIPasteboard.general
    let readback = board.data(forPasteboardType: type)
    let fields: [String: Any] = [
      "requested_type": type,
      "advertised_types": board.types,
      "has_images": board.hasImages,
      "change_count": board.changeCount,
      "source_sha256": SHA256.hash(data: source).map { String(format: "%02x", $0) }.joined(),
      "readback_sha256": readback.map { SHA256.hash(data: $0).map { String(format: "%02x", $0) }.joined() } ?? ""
    ]
    guard let directory = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first,
          let json = try? JSONSerialization.data(withJSONObject: fields, options: [.sortedKeys]) else { return }
    try? json.write(to: directory.appendingPathComponent("clipboard-image-receipt.json"), options: .atomic)
  }

  @objc private func shareText() {
    guard let text = UserDefaults.standard.string(forKey: "shareText") else { return }
    let controller: UIActivityViewController
    if UserDefaults.standard.bool(forKey: "shareFiles") {
      guard let root = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first,
            let files = try? FileManager.default.contentsOfDirectory(
              at: root.appendingPathComponent("ShareSamples"), includingPropertiesForKeys: nil
            ), !files.isEmpty, let link = URL(string: text) else { return }
      var providers = [NSItemProvider]()
      for url in files.sorted(by: { $0.lastPathComponent < $1.lastPathComponent }) {
        guard let type = UTType(filenameExtension: url.pathExtension) else { return }
        if type.conforms(to: .image) || type == .html {
          // Offer the original encoding without passing through UIImage or a file URL.
          let provider = NSItemProvider()
          provider.suggestedName = url.lastPathComponent
          provider.registerFileRepresentation(for: type, visibility: .all, openInPlace: false) { completion in
            completion(url, false, nil)
            return nil
          }
          providers.append(provider)
        } else {
          guard let provider = NSItemProvider(contentsOf: url) else { return }
          providers.append(provider)
        }
      }
      providers.append(NSItemProvider(object: link as NSURL))
      controller = UIActivityViewController(
        activityItemsConfiguration: UIActivityItemsConfiguration(itemProviders: providers))
    } else {
      controller = UIActivityViewController(activityItems: [text], applicationActivities: nil)
    }
    controller.popoverPresentationController?.sourceView = share
    window?.rootViewController?.present(controller, animated: true)
  }
}
