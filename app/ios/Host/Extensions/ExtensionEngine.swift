import UIKit
import UnicCore

// Both extensions lease the containing app's initialized profile. The caller
// owns lifecycle, the event subscription and cancellation after acquisition.
enum ExtensionEngine {
  enum Failure: Error { case notInitialized, busy, unavailable }
  enum Host { case keyboard, share }

  private static let configureMemoryOnce: Void = { MobileConfigureRuntimeMemory(25, 18) }()

  static func open(for host: Host, whileVisible: () -> Bool) throws -> MobileEngine {
    guard let group = mobileSharedAppGroupContainerURL() else { throw Failure.unavailable }
    let data = mobileAppGroupDataDirectory(group)
    guard FileManager.default.fileExists(atPath: data.appendingPathComponent("unic.db").path) else {
      throw Failure.notInitialized
    }
    _ = configureMemoryOnce
    let cache = mobileAppGroupCacheDirectory(group)
    try FileManager.default.createDirectory(at: cache, withIntermediateDirectories: true,
      attributes: [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
    let (name, kind) = deviceIdentity()
    let keyboard = host == .keyboard
    var config: [String: Any] = [
      "data_dir": data.resolvingSymlinksInPath().path,
      "cache_dir": cache.resolvingSymlinksInPath().path,
      "device_name": name,
      "device_info": ["kind": kind, "os": "ios"],
      "extension_mode": true,
      "host_capabilities": [
        "read_formats": IOSClipboardFormats.read,
        "write_formats": keyboard ? IOSClipboardFormats.write : [],
        "read_files": !keyboard,
        "write_files": false,
        "observe": keyboard ? "available" : "unavailable",
        "apply": keyboard ? "available" : "unavailable"
      ] as [String: Any]
    ]
    #if targetEnvironment(simulator)
    // The isolated simulator's parent launch environment supplies its private DERP.
    if Bundle.main.bundleIdentifier == "app.uniclipboard.UniClipboard.dev.Share",
       let raw = ProcessInfo.processInfo.environment["UNIC_TAILCAT_DERP_MAP_URL"],
       let url = URL(string: raw), url.host == "127.0.0.1", url.scheme == "http" {
      config["derp_map_url"] = raw
    }
    #endif
    let json = String(bytes: try JSONSerialization.data(withJSONObject: config), encoding: .utf8) ?? ""
    MobileRegisterLANBrowser(LANBrowserHost())
    for attempt in 0..<4 {
      guard whileVisible() else { throw CancellationError() }
      var error: NSError?
      if let engine = MobileNewEngine(json, &error) { return engine }
      guard error?.localizedDescription.contains("\"in_use\"") == true else { throw Failure.unavailable }
      if attempt < 3 { Thread.sleep(forTimeInterval: 0.05) }
    }
    throw Failure.busy
  }

  private static func deviceIdentity() -> (String, String) {
    DispatchQueue.main.sync {
      let device = UIDevice.current
      let kind: String = switch device.userInterfaceIdiom {
      case .pad: "tablet"
      case .phone: "phone"
      default: "unknown"
      }
      return (device.name, kind)
    }
  }
}
