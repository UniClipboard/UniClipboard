import Foundation
import UnicCore

/// A display and readiness snapshot. Engine still owns route selection and authorization.
struct ExtensionDevice: Identifiable, Equatable {
  enum Connection { case online, connecting, offline }
  enum Route { case connected, relay, unknown }

  struct Grant: Equatable {
    let id: String
    let revision: Int64
  }

  let id: String
  let name: String
  let kind: String
  let fingerprint: String?
  let connection: Connection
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
    return (state["devices"] as? [Object] ?? []).compactMap { ExtensionDevice($0, sync: sync) }
  }

  private init?(_ row: Object, sync: Object) {
    guard row["trust"] as? String == "trusted", let id = row["id"] as? String, !id.isEmpty else { return nil }
    self.id = id
    name = [row["name"], row["reported_name"]].compactMap { ($0 as? String)?
      .trimmingCharacters(in: .whitespacesAndNewlines) }.first { !$0.isEmpty } ?? String(id.prefix(8))
    kind = (row["device_info"] as? Object)?["kind"] as? String ?? "unknown"
    fingerprint = row["fingerprint"] as? String

    let policy = sync["transport_policy"] as? Object
    let custom = policy?["enabled"] as? Bool == true
    let enabled = sync["enabled"] as? Bool == true
    let allowLAN = enabled && (custom ? policy?["lan_direct"] as? Bool == true
      : (sync["lan_direct"] as? Object)?["enabled"] as? Bool == true)
    let allowP2P = enabled && (!custom || policy?["p2p"] as? Bool == true)
    let allowRelay = enabled && (sync["relay"] as? Object)?["enabled"] as? Bool == true
      && (!custom || policy?["cloud"] as? Bool == true)
    var lan: Grant?
    var connected = false
    var connecting = false
    var relay = false
    var canDial = false
    for binding in row["bindings"] as? [Object] ?? [] {
      guard binding["state"] as? String == "authorized", binding["sync_enabled"] as? Bool == true else { continue }
      if binding["instance_id"] as? String == "engine:lan" {
        guard allowLAN, let key = binding["id"] as? String, !key.isEmpty,
              let revision = binding["revision"] as? NSNumber else { continue }
        lan = Grant(id: key, revision: revision.int64Value)
      } else {
        if allowRelay && binding["relay_route_ready"] as? Bool == true { relay = true }
        guard allowP2P else { continue }
        canDial = true
      }
      switch binding["connection"] as? String {
      case "connected": connected = true
      case "connecting": connecting = true
      default: break
      }
    }
    lanGrant = lan
    canConnect = canDial || lan != nil
    connection = connected ? .online : connecting ? .connecting : .offline
    route = connected ? .connected : relay ? .relay : .unknown
  }
}
