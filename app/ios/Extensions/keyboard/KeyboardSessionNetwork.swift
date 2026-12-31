import Network
import UIKit
import UnicCore

extension KeyboardEngineSession {
  // MARK: - Network Monitor

  private static func networkPathSignature(_ path: NWPath) -> String {
    let status: String
    switch path.status {
    case .satisfied: status = "satisfied"
    case .unsatisfied: status = "unsatisfied"
    case .requiresConnection: status = "requires_connection"
    @unknown default: status = "unknown"
    }
    let ifaces = path.availableInterfaces
      .map { "\($0.name):\($0.type)" }
      .sorted()
      .joined(separator: ",")
    return "\(status)|\(ifaces)|v4:\(path.supportsIPv4)|v6:\(path.supportsIPv6)"
  }

  func startNetworkMonitor(generation: UInt64) {
    guard pathMonitor == nil else { return }
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      guard let self else { return }
      let sig = Self.networkPathSignature(path)
      self.queue.async {
        guard self.isVisible(generation), let engine = self.engine else { return }
        let prev = self.lastNetworkPathSignature
        self.lastNetworkPathSignature = sig
        guard prev != nil, prev != sig else { return }
        try? engine.notifyNetworkChanged()
      }
    }
    monitor.start(queue: DispatchQueue(label: "app.uniclipboard.keyboard.netmon"))
    pathMonitor = monitor
  }

  func stopNetworkMonitor() {
    pathMonitor?.cancel()
    pathMonitor = nil
    lastNetworkPathSignature = nil
  }
}
