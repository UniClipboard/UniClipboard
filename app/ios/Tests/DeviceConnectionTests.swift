import Foundation

@main
enum DeviceConnectionTests {
  struct Sample: Decodable {
    struct Path: Decodable {
      let state: String
      let enabled: Bool
      let lan: Bool?
      let connection: String?
    }
    let disabled, lanOnly: Bool?
    let paths: [Path]
    let want: String
  }

  static func main() throws {
    let data = try Data(contentsOf: URL(fileURLWithPath: "app/ios/Tests/device-status.json"))
    let samples = try JSONDecoder().decode([Sample].self, from: data)
    precondition(!samples.isEmpty)
    for sample in samples {
      let policy = ConnectionPolicy(sync: [
        "enabled": sample.disabled != true, "lan_direct": ["enabled": true],
        "transport_policy": ["enabled": sample.lanOnly == true, "lan_direct": true, "p2p": false],
      ])
      for paths in [sample.paths, Array(sample.paths.reversed())] {
        var status = DeviceConnection.noPath
        for path in paths where path.state == "authorized" {
          let instance = path.lan == true ? "engine:lan" : "builtin.tailcat"
          status.include(enabled: path.enabled && policy.allows(instance), connection: path.connection)
        }
        precondition(status.rawValue == sample.want)
      }
    }
    precondition(KeyboardConnection.summary([.online, .paused, .connecting]) == .connected(peerCount: 1))
    precondition(KeyboardConnection.summary([.unknown, .offline]) == .idle)
    precondition(KeyboardConnection.summary([.paused, .offline]) == .offline)
    precondition(KeyboardConnection.summary([.connecting, .offline]) == .connecting)
    precondition(KeyboardConnection.summary([.paused]) == .paused)
    precondition(KeyboardConnection.summary([.noPath]) == .noPath)
    precondition(KeyboardConnection.summary([]) == .unpaired)
    var visibility = KeyboardVisibility()
    let old = visibility.start()
    precondition(visibility.accepts(old))
    visibility.stop()
    precondition(!visibility.accepts(old))
    let current = visibility.start()
    for reversed in [true, false] {
      var indicator = KeyboardConnection.idle
      let callbacks: [(UInt64, KeyboardConnection)] = [(old, .connected(peerCount: 1)), (current, .error)]
      for (generation, state) in reversed ? Array(callbacks.reversed()) : callbacks {
        if visibility.accepts(generation) { indicator = state }
      }
      precondition(indicator == .error)
    }
    print("\(samples.count) device samples passed in both orders")
  }
}
