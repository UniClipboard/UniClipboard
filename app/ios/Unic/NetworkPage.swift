import SwiftUI

struct NetworkPage: View {
  private enum Field: String, Identifiable {
    case rendezvous, relayUrl, relayMaxSize, relayAccessKey
    var id: String { rawValue }
    var title: String { ux("settings.live." + rawValue) }
  }

  @EnvironmentObject private var state: AppState
  @Environment(\.locale) private var locale
  @State private var editing: Field?
  @State private var draft = ""
  @State private var cloud = false
  @State private var signedIn = false
  @State private var usage: Fields?
  @State private var clearing = false
  private var sync: Fields { state.settings["sync"] as? Fields ?? [:] }
  private var relay: Fields { sync["relay"] as? Fields ?? [:] }
  private var url: String { relay["url"] as? String ?? "" }
  private var rendezvous: String { state.settings["rendezvous_url"] as? String ?? "" }
  private var hasKey: Bool { relay["has_access_key"] as? Bool == true }
  private var bindings: [Peer.BindingInfo] {
    state.devices.flatMap { $0.bindings ?? [] }.filter { $0.instanceId == "builtin.tailcat" }
  }
  private var limit: Int {
    guard let bytes = relay["max_bytes"] as? Int, bytes > 0 else { return 25 }
    return min(100, max(1, Int((Double(bytes) / 1_048_576).rounded())))
  }
  private func label(_ key: String, _ values: [String: String] = [:]) -> String { ux("settings.live." + key, values) }

  var body: some View {
    Form {
      summary
      Section {
        field(.rendezvous, rendezvous, "rendezvous-url", fallback: label("default"))
        Button(label("resetRendezvous")) { state.editSettings { $0["rendezvous_url"] = "" } }
          .accessibilityIdentifier("rendezvous-reset")
      }
      Section {
        Toggle(label("relayEnabled"), isOn: Binding(get: { relay["enabled"] as? Bool == true }, set: toggleRelay))
          .accessibilityIdentifier("relay-enabled")
        field(.relayUrl, url, "relay-url", fallback: label("relayDefault"))
        if !url.isEmpty {
          Button(label("relayResetUrl")) { change("url", "") }.accessibilityIdentifier("relay-url-reset")
        }
        let prefix = locale.identifier.hasPrefix("zh") ? "/zh" : ""
        Link(
          label("relaySelfHosting"),
          destination: URL(string: "https://docs.uniclipboard.app" + prefix + "/core-features/self-hosting-relay")!
        )
          .accessibilityIdentifier("relay-self-hosting")
        field(.relayMaxSize, String(limit), "relay-max-bytes")
        if url.isEmpty {
          Button { cloud = true } label: {
            LabeledContent("Unic Cloud", value: label(signedIn ? "cloudSignedIn" : "cloudSignIn"))
          }.accessibilityIdentifier("relay-cloud-login")
          if let usage, let used = usage["used_bytes"] as? Int64, let quota = usage["quota_bytes"] as? Int64 {
            LabeledContent(label("relayQuotaMonthly"), value: bytes(used) + " / " + bytes(quota))
              .accessibilityIdentifier("relay-monthly-usage")
          }
        } else {
          field(
            .relayAccessKey, "", "relay-access-key",
            fallback: label(hasKey ? "relayKeyConfigured" : "relayKeyNotSet"))
          if hasKey {
            Button(label("relayClearAccessKey"), role: .destructive) { clearing = true }
              .accessibilityIdentifier("relay-access-key-clear")
          }
        }
      } header: { Text(label("relaySection")) } footer: { Text(label("relayFooter")) }
      if let lan = sync["lan_direct"] as? Fields {
        Toggle(pair("lanPathName"), isOn: Binding(get: { lan["enabled"] as? Bool == true }, set: { value in
          state.editSettings { root in
                guard var sync = root["sync"] as? Fields, var local = sync["lan_direct"] as? Fields else {
                  throw NativeFailure.malformed
                }
            local["enabled"] = value
            sync["lan_direct"] = local
            root["sync"] = sync
          }
        }))
      }
    }
    .confirmationDialog(label("relayClearAccessKey"), isPresented: $clearing, titleVisibility: .visible) {
      Button(label("relayClearAccessKey"), role: .destructive) { setKey("") }
    }
    .navigationDestination(isPresented: $cloud) { CloudPage() }
    .sheet(item: $editing, onDismiss: { draft = "" }, content: { entry in
      NavigationStack {
        Form {
          if entry == .relayAccessKey {
            SecureField(label("relayAccessKeyPlaceholder"), text: $draft).privacySensitive()
          } else {
            TextField(entry.title, text: $draft).keyboardType(entry == .relayMaxSize ? .numberPad : .URL)
          }
          if entry == .relayMaxSize && !validLimit { Text(label("relayMaxSizeInvalid")).foregroundStyle(.red) }
        }.autocorrectionDisabled().textInputAutocapitalization(.never)
          .navigationTitle(entry.title).navigationBarTitleDisplayMode(.inline)
          .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { editing = nil } }
            ToolbarItem(placement: .confirmationAction) {
              Button("Save") { save(entry) }
                .disabled((entry == .relayMaxSize && !validLimit) || (entry == .relayAccessKey && trimmed.isEmpty))
            }
          }
      }.presentationDetents([.large])
    })
    .onChange(of: state.active) { if !$0 && editing == .relayAccessKey { draft = ""; editing = nil } }
    .task(id: state.active && !cloud && url.isEmpty) {
      guard state.active && !cloud && url.isEmpty else { usage = nil; return }
      let status = try? await state.host.withEngine { engine in try object(callGoString { engine.getCloudStatus($0) }) }
      guard !Task.isCancelled else { return }
      signedIn = status?["signed_in"] as? Bool == true
      guard signedIn else { usage = nil; return }
      let data = try? await state.host.withEngine { engine in
        try object(callGoString { engine.getCloudRelayUsage($0) })
      }
      if !Task.isCancelled { usage = data }
    }
  }

  private var summary: some View {
    Section {
      LabeledContent(label("runtime"), value: state.runtime.isEmpty ? "—" : label("status." + state.runtime))
        .accessibilityIdentifier("network-runtime")
      LabeledContent(
        label("tailcat"),
        value: label(
          "connected",
          [
            "connected": String(bindings.filter { $0.connection == "connected" }.count),
            "total": String(bindings.count)
          ])
      )
        .accessibilityIdentifier("network-tailcat")
      LabeledContent(
        label("relayReadyTitle"),
        value: label(
          "relayReadyCount",
          ["ready": String(bindings.filter { $0.relayRouteReady == true }.count), "total": String(bindings.count)])
      )
        .accessibilityIdentifier("network-relay-ready")
    }
  }

  private func bytes(_ size: Int64) -> String { ByteCountFormatter.string(fromByteCount: size, countStyle: .file) }
  private var trimmed: String { draft.trimmingCharacters(in: .whitespacesAndNewlines) }
  private var validLimit: Bool { (1...100).contains(Int(trimmed) ?? 0) && trimmed.allSatisfy(\.isNumber) }
  private func field(_ field: Field, _ value: String, _ id: String, fallback: String = "") -> some View {
    Button { draft = value; editing = field } label: {
      LabeledContent(field.title, value: value.isEmpty ? fallback : value + (field == .relayMaxSize ? " MiB" : ""))
        .lineLimit(1).foregroundStyle(.primary).privacySensitive()
    }.accessibilityIdentifier(id)
  }
  private func save(_ field: Field) {
    let value = trimmed
    switch field {
    case .rendezvous: state.editSettings { $0["rendezvous_url"] = value }
    case .relayUrl: change("url", value)
    case .relayMaxSize:
      guard validLimit, let amount = Int(value) else { return }
      change("max_bytes", amount * 1_048_576)
    case .relayAccessKey: setKey(value)
    }
    draft = ""
    editing = nil
  }
  private func setKey(_ value: String) {
    let endpoint = url
    state.editSettings(relayAccessKey: value) { root in
      let current = (root["sync"] as? Fields)?["relay"] as? Fields
      guard !endpoint.isEmpty, current?["url"] as? String == endpoint else { throw NativeFailure.malformed }
    }
  }
  private func change(_ key: String, _ value: Any) {
    state.editSettings { root in
      guard var sync = root["sync"] as? Fields else { throw NativeFailure.malformed }
      var relay = sync["relay"] as? Fields ?? ["enabled": false]
      relay[key] = value
      sync["relay"] = relay
      root["sync"] = sync
    }
  }
  private func toggleRelay(_ enabled: Bool) {
    if !enabled || !url.isEmpty || hasKey { change("enabled", enabled) } else if signedIn {
      state.perform {
        try await state.host.withEngine { engine in _ = try callGoString { engine.ensureCloudRelay($0) } }
      }
    } else { cloud = true }
  }
}
