import Foundation
import UnicCore

/// A display and readiness snapshot. Engine still owns route selection and authorization.
struct ExtensionDevice: Identifiable, Equatable {
  enum Route { case connected, relay, unknown }

  struct Grant: Equatable {
    let id: String
    let revision: Int64
  }

  let id: String
  let name: String
  let kind: String
  let fingerprint: String?
  let connection: DeviceConnection
  let route: Route
  let lanGrant: Grant?
  let canConnect: Bool

  private typealias Object = [String: Any]

  static func list(_ engine: MobileEngine) throws -> [ExtensionDevice] {
    var error: NSError?
    let raw = engine.getState(&error)
    if let error { throw error }
    guard let state = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as? Object,
          let settings = state["settings"] as? Object,
          let value = settings["value"] as? Object,
          let sync = value["sync"] as? Object else { throw ExtensionEngine.Failure.unavailable }
    let local = (state["self"] as? Object)?["id"] as? String
    var seen = Set<String>()
    let transport = ConnectionPolicy(sync: sync)
    return (state["devices"] as? [Object] ?? []).compactMap { row in
      guard let device = ExtensionDevice(row, sync: sync, transport: transport),
            device.id != local, seen.insert(device.id).inserted else { return nil }
      return device
    }
  }

  private init?(_ row: Object, sync: Object, transport: ConnectionPolicy) {
    guard row["trust"] as? String == "trusted", let id = row["id"] as? String, !id.isEmpty else { return nil }
    self.id = id
    name = [row["name"], row["reported_name"]].compactMap { ($0 as? String)?
      .trimmingCharacters(in: .whitespacesAndNewlines) }.first { !$0.isEmpty } ?? String(id.prefix(8))
    kind = (row["device_info"] as? Object)?["kind"] as? String ?? "unknown"
    fingerprint = row["fingerprint"] as? String

    let policy = sync["transport_policy"] as? Object
    let custom = policy?["enabled"] as? Bool == true
    let enabled = sync["enabled"] as? Bool == true
    let allowRelay = enabled && (sync["relay"] as? Object)?["enabled"] as? Bool == true
      && (!custom || policy?["cloud"] as? Bool == true)
    var lan: Grant?
    var status = DeviceConnection.noPath
    var relay = false
    var canDial = false
    for binding in row["bindings"] as? [Object] ?? [] {
      guard binding["state"] as? String == "authorized" else { continue }
      let instance = binding["instance_id"] as? String ?? ""
      guard binding["sync_enabled"] as? Bool == true else {
        status.include(enabled: false, connection: nil)
        continue
      }
      if instance != "engine:lan", allowRelay, binding["relay_route_ready"] as? Bool == true { relay = true }
      guard transport.allows(instance) else {
        status.include(enabled: false, connection: nil)
        continue
      }
      if instance == "engine:lan" {
        guard let key = binding["id"] as? String, !key.isEmpty,
              let revision = binding["revision"] as? NSNumber else {
          status.include(enabled: true, connection: nil)
          continue
        }
        lan = Grant(id: key, revision: revision.int64Value)
      } else {
        canDial = true
      }
      status.include(enabled: true, connection: binding["connection"] as? String)
    }
    lanGrant = lan
    canConnect = canDial || lan != nil
    connection = status
    route = status == .online ? .connected : relay ? .relay : .unknown
  }
}
