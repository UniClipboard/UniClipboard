import Foundation

struct KeyboardVisibility {
  private var generation: UInt64 = 0
  private(set) var current: UInt64?

  mutating func start() -> UInt64 {
    if let current { return current }
    generation &+= 1
    current = generation
    return generation
  }

  mutating func stop() {
    current = nil
  }

  func accepts(_ candidate: UInt64) -> Bool {
    current == candidate
  }
}

enum KeyboardConnection: Equatable {
  case idle, connecting, offline, paused, noPath, unpaired, degraded, error
  case connected(peerCount: Int)

  static func summary(_ connections: some Sequence<DeviceConnection>) -> Self {
    var online = 0
    var connecting = false
    var unknown = false
    var offline = false
    var paused = false
    var noPath = false
    for status in connections {
      switch status {
      case .online: online += 1
      case .connecting: connecting = true
      case .unknown: unknown = true
      case .offline: offline = true
      case .paused: paused = true
      case .noPath: noPath = true
      }
    }
    if online > 0 { return .connected(peerCount: online) }
    if connecting { return .connecting }
    if unknown { return .idle }
    if offline { return .offline }
    if paused { return .paused }
    return noPath ? .noPath : .unpaired
  }
}

enum DeviceConnection: String {
  case noPath, paused, online, connecting, offline, unknown

  mutating func include(enabled: Bool, connection: String?) {
    guard self != .online else { return }
    guard enabled else {
      if self == .noPath { self = .paused }
      return
    }
    switch connection {
    case "connected": self = .online
    case "connecting": self = .connecting
    case "disconnected":
      if self == .noPath || self == .paused { self = .offline }
    default:
      if self != .connecting { self = .unknown }
    }
  }
}

struct ConnectionPolicy: Equatable {
  let lan, p2p: Bool

  init(sync: [String: Any]) {
    let enabled = sync["enabled"] as? Bool == true
    let policy = sync["transport_policy"] as? [String: Any]
    let custom = policy?["enabled"] as? Bool == true
    lan = enabled && (custom ? policy?["lan_direct"] as? Bool == true
      : (sync["lan_direct"] as? [String: Any])?["enabled"] as? Bool == true)
    p2p = enabled && (!custom || policy?["p2p"] as? Bool == true)
  }

  func allows(_ instance: String) -> Bool {
    instance == "engine:lan" ? lan : p2p
  }
}
