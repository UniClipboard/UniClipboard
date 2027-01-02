import SwiftUI

struct DeviceReview: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let peer: Peer
  @State private var remove = false
  @State private var verified = false
  @State private var localOnly = false
  @State private var busy = false

  @State private var name = ""

  private func update(_ binding: Peer.BindingInfo? = nil, enabled: Bool = false) {
    guard !busy, state.active, peer.trust == "trusted",
          let live = state.devices.first(where: { $0.id == peer.id }), live.revision == peer.revision else { return }
    let next = name.trimmingCharacters(in: .whitespacesAndNewlines)
    if let binding {
      guard
        live.bindings?.contains(where: {
          $0.id == binding.id && $0.revision == binding.revision && $0.state == "authorized"
        }) == true
      else { return }
    } else if next.isEmpty || next == peer.title { return }
    busy = true
    Task {
      defer { busy = false; state.scheduleRefresh() }
      do {
        try await state.host.withEngine { engine in
          if let binding {
            let req = try request(["id": binding.id, "expected_revision": binding.revision, "enabled": enabled])
            _ = try callGoString { engine.setBindingSync(req, error: $0) }
          } else {
            let req = try request(["id": peer.id, "expected_revision": peer.revision, "name": next])
            _ = try callGoString { engine.renameDevice(req, error: $0) }
          }
        }
        dismiss()
      } catch { dismiss(); state.report(error) }
    }
  }

  private func decide(_ action: String) {
    let pending = (peer.bindings ?? []).filter { $0.state == "pending" }
    let lan = peer.lanRequestId
    let both = !localOnly && pending.contains { $0.instanceId == "builtin.tailcat" }
    let selected = lan == nil ? pending : (peer.bindings ?? []).filter {
      $0.instanceId == "engine:lan" || (both && $0.instanceId == "builtin.tailcat" && $0.state == "pending")
    }
    let approving = action == "allow"
    guard !busy, state.active,
      state.devices.contains(where: { $0.id == peer.id && $0.revision == peer.revision &&
        $0.lanRequestId == peer.lanRequestId && $0.fingerprint == peer.fingerprint }),
      !approving || (verified && !peer.fingerprint.isEmpty && !selected.isEmpty)
    else { return }
    if approving && lan != nil && selected.count != (both ? 2 : 1) { return }
    busy = true
    let paths: [Fields] = approving ? selected.map { ["id": $0.id, "expected_revision": $0.revision] } : []
    var fields: Fields = ["id": peer.id, "expected_revision": peer.revision, "bindings": paths,
      "expected_fingerprint": peer.trust == "trusted" || !approving ? "" : peer.fingerprint]
    if let lan {
      fields["lan_request_id"] = lan
      fields["lan_action"] = action
    } else if pending.count == 1 && pending.first?.instanceId == "builtin.tailcat" {
      fields["pairing_scope"] = both ? "both" : "lan"
    }
    Task {
      defer { busy = false; state.scheduleRefresh() }
      do {
        let payload = try request(fields)
        try await state.host.withEngine { engine in
          _ = try callGoString { engine.approveDevice(payload, error: $0) }
        }
        dismiss()
      } catch { dismiss(); state.report(error) }
    }
  }

  var body: some View {
    NavigationStack {
      Form {
        Section {
          DeviceCat(features: .init(fingerprint: peer.fingerprint, id: peer.id))
            .frame(width: 76, height: 76).frame(maxWidth: .infinity)
            .accessibilityIdentifier("device-detail-avatar")
          Text(peer.title).font(.headline).frame(maxWidth: .infinity)
        }.listRowSeparator(.hidden)
        if peer.trust == "trusted" && peer.lanRequestId == nil {
          Section(pair("rename")) {
            TextField(pair("rename"), text: $name).accessibilityIdentifier("devices-rename-input")
            Button("Save") { update() }.disabled(
              name == peer.title || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
          }
          Section {
            ForEach((peer.bindings ?? []).filter { $0.state == "authorized" }, id: \.id) { binding in
              Toggle(isOn: Binding(get: { binding.syncEnabled }, set: { update(binding, enabled: $0) })) {
                VStack(alignment: .leading, spacing: 4) {
                  Text(
                    (binding.instanceId == "engine:lan" ? pair("lanPathName") : ux("settings.live.tailcat")) + " · "
                      + pair("autoSyncToggle"))
                  Text(pair(binding.syncEnabled ? "autoSyncOnHint" : "autoSyncOffHint")).font(.footnote)
                    .foregroundStyle(.secondary)
                  Text(pathStatus(binding.id).title).font(.footnote).foregroundStyle(.secondary)
                }
              }
            }
          }
        }
        Section("Fingerprint") {
          Text(peer.fingerprint).font(.footnote.monospaced()).textSelection(.enabled)
        }
        let pending = (peer.bindings ?? []).filter { $0.state == "pending" }
        if peer.lanRequestSent == true {
          Button("Cancel request") { decide("cancel") }
        } else if (!pending.isEmpty || peer.lanRequestId != nil) &&
            !(peer.lanRequestRestore == true && peer.lanRequestExpiresMs == nil) {
          Section("Requested connections") {
            if pending.contains(where: { $0.instanceId == "builtin.tailcat" }) {
              Picker("Access", selection: $localOnly) {
                Text("Local and cross-network").tag(false)
                Text("Local network").tag(true)
              }.onValueChange(of: localOnly) { _ in verified = false }
            } else { Text("Local network") }
            Toggle("I verified the fingerprint", isOn: $verified)
            Button(pair("approve")) { decide("allow") }
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.action, "approve"))
#endif
              .disabled(!verified || peer.fingerprint.isEmpty).accessibilityIdentifier("devices-approve-confirm")
            if peer.lanRequestId != nil {
              Button("Decline", role: .destructive) { decide("reject") }
            }
          }
        }
        Button("Remove device", role: .destructive) { remove = true }
          .confirmationDialog("Remove device?", isPresented: $remove) {
            Button("Remove device", role: .destructive) {
              state.perform {
                try await state.host.withEngine { try $0.unpairDevice(peer.id, expectedRevision: peer.revision) }
                dismiss()
              }
            }
          }
      }
      .onAppear { name = peer.title }
      .onValueChange(of: state.active) { if !$0 { verified = false } }
      .onValueChange(of: state.devices.first(where: { $0.id == peer.id })?.revision) { _ in
        if !busy { dismiss() }
      }
      .disabled(busy).interactiveDismissDisabled(busy).navigationTitle(peer.title).navigationBarTitleDisplayMode(
        .inline
      )
        .toolbar { Button("Close") { dismiss() } }
    }
  }
  private func pathStatus(_ id: String) -> DeviceConnection {
    guard let policy = state.connectionPolicy,
          let current = state.devices.first(where: { $0.id == peer.id }),
          let path = current.bindings?.first(where: { $0.id == id && $0.state == "authorized" })
    else { return .unknown }
    var status = DeviceConnection.noPath
    status.include(enabled: path.syncEnabled && policy.allows(path.instanceId), connection: path.connection)
    return status
  }
}
