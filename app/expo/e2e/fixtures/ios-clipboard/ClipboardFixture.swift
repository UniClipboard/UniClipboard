import UIKit

@main
final class ClipboardFixtureDelegate: UIResponder, UIApplicationDelegate {}

@objc(ClipboardFixtureSceneDelegate)
final class ClipboardFixtureSceneDelegate: UIResponder, UIWindowSceneDelegate {
  var window: UIWindow?
  private let status = UILabel()
  private let share = UIButton(type: .system)

  func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
    guard let windowScene = scene as? UIWindowScene else { return }
    let viewController = UIViewController()
    viewController.view.backgroundColor = .systemBackground
    share.setTitle("Share fixture text", for: .normal)
    share.addTarget(self, action: #selector(shareText), for: .touchUpInside)
    share.isHidden = UserDefaults.standard.string(forKey: "shareText") == nil
    let content = UIStackView(arrangedSubviews: [status, share])
    content.axis = .vertical
    content.alignment = .center
    content.spacing = 16
    content.translatesAutoresizingMaskIntoConstraints = false
    viewController.view.addSubview(content)
    NSLayoutConstraint.activate([
      content.centerXAnchor.constraint(equalTo: viewController.view.centerXAnchor),
      content.centerYAnchor.constraint(equalTo: viewController.view.centerYAnchor),
    ])
    let window = UIWindow(windowScene: windowScene)
    window.rootViewController = viewController
    self.window = window
    window.makeKeyAndVisible()
  }

  func sceneDidBecomeActive(_ scene: UIScene) {
    if UserDefaults.standard.string(forKey: "shareText") != nil {
      status.text = "Clipboard fixture ready"
      return
    }
    if let encoded = UserDefaults.standard.string(forKey: "clipboardImageBase64"),
       let type = UserDefaults.standard.string(forKey: "clipboardImageType"),
       let data = Data(base64Encoded: encoded), !data.isEmpty {
      UIPasteboard.general.setItems([[type: data]], options: [.localOnly: true])
    } else if let text = UserDefaults.standard.string(forKey: "clipboardText"), !text.isEmpty {
      UIPasteboard.general.string = text
    } else {
      UIPasteboard.general.items = []
    }
    status.text = "Clipboard fixture ready"
  }

  @objc private func shareText() {
    guard let text = UserDefaults.standard.string(forKey: "shareText") else { return }
    let controller = UIActivityViewController(activityItems: [text], applicationActivities: nil)
    controller.popoverPresentationController?.sourceView = share
    window?.rootViewController?.present(controller, animated: true)
  }
}
