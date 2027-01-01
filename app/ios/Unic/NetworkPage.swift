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
  private var login = CloudLogin()
  private var signedIn: Bool { state.cloudAccount?.authenticated == true }
  private var usage: RelayQuota? { state.relayQuota }
  @State private var loading = false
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
          .disabled(login.busy).accessibilityIdentifier("relay-enabled")
        field(.relayUrl, url, "relay-url", fallback: label("relayDefault"))
        if !url.isEmpty {
          Button(label("relayResetUrl")) { change("url", "") }.accessibilityIdentifier("relay-url-reset")
        }
        let prefix = locale.identifier.hasPrefix("zh") ? "/zh" : ""
        let docs = "https://docs.uniclipboard.app" + prefix + "/core-features/self-hosting-relay"
        Link(destination: URL(string: docs)!) {
          SettingsLabel(title: label("relaySelfHosting"), arrow: "arrow.up.right")
        }.accessibilityIdentifier("relay-self-hosting")
        field(.relayMaxSize, String(limit), "relay-max-bytes")
        if url.isEmpty {
          accountRows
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
    .buttonStyle(.plain)
    .onDisappear { login.cancel() }
    .confirmationDialog(label("relayClearAccessKey"), isPresented: $clearing, titleVisibility: .visible) {
      Button(label("relayClearAccessKey"), role: .destructive) { setKey("") }
    }
    .navigationDestination(isPresented: $cloud) {
      CloudPage()
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "network-cloud"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("network-cloud") { cloud = $0 }
#endif
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("network-edit") { editing = $0 ? .relayMaxSize : nil }
#endif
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
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "network-edit"))
#endif
    })
    .onValueChange(of: state.active) { if !$0 && editing == .relayAccessKey { draft = ""; editing = nil } }
    .task(id: state.active && !cloud && url.isEmpty && signedIn ? state.cloudAccount : nil) {
      loading = false
      guard state.active && !cloud && url.isEmpty && signedIn else { return }
      loading = true
      try? await state.refreshQuota()
      guard !Task.isCancelled else { return }
      loading = false
    }
  }

  @ViewBuilder private var accountRows: some View {
    if signedIn, let account = state.cloudAccount {
      Button { cloud = true } label: {
        SettingsLabel(title: account.identity, value: label("cloudSignedIn"), status: .green, arrow: "chevron.right")
      }.privacySensitive().accessibilityIdentifier("relay-cloud-login")
      Button { cloud = true } label: {
        let value = usage.flatMap { $0.limit > 0 ? $0.bytes($0.used) + " / " + $0.bytes($0.limit) : nil }
        SettingsLabel(title: label("relayQuotaMonthly"), value: value ?? (loading ? label("loading") : "—"),
                      status: quotaColor, arrow: "chevron.right")
      }.accessibilityIdentifier("relay-monthly-usage")
    } else {
      let expired = state.cloudAccount?.reauthRequired == true
      Button { login.start() } label: {
        SettingsLabel(title: label(login.busy ? "cloudSigningIn" : expired ? "cloudReauthAction" : "cloudSignIn"),
                      value: expired ? label("cloudReauthRequired") : hasKey ? label("relayManualFallbackShort") : "",
                      status: expired ? .orange : .secondary, arrow: "chevron.right")
      }.disabled(login.busy).accessibilityIdentifier("relay-cloud-login")
    }
  }

  private var quotaColor: Color {
    guard let usage, usage.exhausted || usage.warning else { return .secondary }
    return usage.color
  }

  private var summary: some View {
    Section {
      SettingsLabel(title: label("runtime"), value: state.runtime.isEmpty ? "—" : label("status." + state.runtime),
                    status: state.runtime == "active" ? .green : .secondary)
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

  private var trimmed: String { draft.trimmingCharacters(in: .whitespacesAndNewlines) }
  private var validLimit: Bool { (1...100).contains(Int(trimmed) ?? 0) && trimmed.allSatisfy(\.isNumber) }
  private func field(_ field: Field, _ value: String, _ id: String, fallback: String = "") -> some View {
    Button { draft = value; editing = field } label: {
      let detail = value.isEmpty ? fallback : value + (field == .relayMaxSize ? " MiB" : "")
      SettingsLabel(title: field.title, value: detail, arrow: "chevron.right").privacySensitive()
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
    } else { login.start(enableRelay: true) }
  }
}
