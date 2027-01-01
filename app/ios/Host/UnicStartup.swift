import Foundation
import UIKit
import UnicCore

enum UnicStartup {
  private static let queue = DispatchQueue(label: "app.uniclipboard.startup", qos: .utility)
  private static var nativeEntry: DispatchTime?
  private static var foregroundLaunch = false
  private static var attempt: MobileStartup?
  private static var currentKind = "normal"
  private static var dataDirectory: String?
  private static var homeReached = false
  private static var backgrounded = false
  private static var foregroundEntry: DispatchTime?

  static func markNativeEntry() {
    let now = DispatchTime.now()
    queue.async {
      if nativeEntry == nil {
        nativeEntry = now
      }
    }
  }

  static func prepareExistingProfile() {
    queue.async {
      foregroundLaunch = true
      beginForExistingProfile()
    }
  }

  static func willEnterForeground() {
    let now = DispatchTime.now()
    queue.async {
      foregroundEntry = now
      if !foregroundLaunch {
        foregroundLaunch = true
        nativeEntry = now
        currentKind = "restore"
        beginForExistingProfile()
      }
    }
  }

  private static func beginForExistingProfile() {
    guard let directory = mobileDataDirectoryCandidate() else { return }
    let fileManager = FileManager.default
    // A pre-App Group profile may still move into this directory during setup.
    if fileManager.fileExists(atPath: directory.appendingPathComponent("unic.db").path) ||
      fileManager.fileExists(atPath: directory.appendingPathComponent("mobile-setup.json").path) {
      begin(directory.resolvingSymlinksInPath().path)
    }
  }

  static func profileResolved(_ path: String) {
    queue.async { begin(path) }
  }

  private static func begin(_ path: String) {
    guard foregroundLaunch, attempt == nil, let nativeEntry else { return }
    dataDirectory = path
    startAttempt(path, since: nativeEntry)
  }

  private static func startAttempt(_ path: String, since start: DispatchTime) {
    let elapsedMS = (DispatchTime.now().uptimeNanoseconds - start.uptimeNanoseconds) / 1_000_000
    attempt = MobileBeginStartup(path, Int64(elapsedMS))
    attempt?.setKind(currentKind)
  }

  static func resumeFocusedHome() {
    queue.async {
      guard homeReached, backgrounded, let foregroundEntry, let dataDirectory else { return }
      backgrounded = false
      currentKind = "resume"
      startAttempt(dataDirectory, since: foregroundEntry)
      attempt?.setPhase("engine")
    }
  }

  static func kind(_ kind: String) {
    queue.async {
      currentKind = kind
      attempt?.setKind(kind)
    }
  }

  static func phase(_ phase: String) {
    queue.async { attempt?.setPhase(phase) }
  }

  static func finish(_ code: String) {
    queue.async {
      if code.isEmpty { homeReached = true }
      attempt?.finish(code)
    }
  }

  static func cancelOnBackground() {
    queue.async {
      backgrounded = true
      foregroundEntry = nil
      if currentKind != "setup" && currentKind != "migration" {
        attempt?.finish("cancelled")
      }
    }
  }
}

func mobileSharedDataDirectory() -> URL? {
  if let raw = mobileLaunchOverride("UNIC_MOBILE_DATA_DIR") {
    return URL(fileURLWithPath: raw, isDirectory: true)
  }
  return mobileSharedAppGroupContainerURL().map(mobileAppGroupDataDirectory)
}

func mobileDataDirectoryCandidate() -> URL? {
  mobileSharedDataDirectory() ??
    FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?
      .appendingPathComponent("unic-v2", isDirectory: true)
}

func mobileLaunchOverride(_ key: String) -> String? {
  let args = ProcessInfo.processInfo.arguments
  for index in 0..<args.count {
    let arg = args[index]
    if arg == "-\(key)" || arg == "--\(key)", index + 1 < args.count {
      let val = args[index + 1].trimmingCharacters(in: .whitespacesAndNewlines)
      if !val.isEmpty {
        return val
      }
    }
    for prefix in ["--\(key)=", "-\(key)="] where arg.hasPrefix(prefix) {
      let val = String(arg.dropFirst(prefix.count)).trimmingCharacters(in: .whitespacesAndNewlines)
      if !val.isEmpty {
        return val
      }
    }
  }
  if let env = ProcessInfo.processInfo.environment[key]?.trimmingCharacters(in: .whitespacesAndNewlines),
     !env.isEmpty {
    return env
  }
  return nil
}
