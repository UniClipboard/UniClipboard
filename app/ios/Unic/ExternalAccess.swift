import SwiftUI

struct ExternalAccess: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.scenePhase) private var phase
  @State private var config: Fields?
  @State private var token = ""
  @State private var saving: String?
  @State private var failed = false
  @State private var port = ""
  @State private var confirmLAN = false
  @State private var rotate = false
  @State private var generation = 0
  @State private var enableLAN = false

  private var listen: String { config?["listen"] as? String ?? "" }
  private var local: Bool { listen.hasPrefix("127.0.0.1:") }
  private var portNumber: String { String(listen.split(separator: ":").last ?? "") }
  private var status: LocalizedStringKey {
    if failed { return "Couldn’t load settings" }
    if config == nil { return "Loading…" }
    if let error = config?["listen_error"] as? String, !error.isEmpty { return "Port unavailable" }
    if config?["listening"] as? Bool == true { return "Listening" }
    return config?["enabled"] as? Bool == true ? "Paused" : "Off"
  }

  var body: some View {
    Form {
      // Mount the native input once. Never present guessed permissions during loading.
      Section {
        Group {
          toggle("External access", "enabled")
          toggle("Allow reading", "allow_read")
          toggle("Allow writing", "allow_write")
        }.opacity(config == nil ? 0 : 1).disabled(config == nil).accessibilityHidden(config == nil)
        Button { refresh() } label: {
          LabeledContent("Refresh") {
            Text(status)
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.status, "external-state"))
#endif
          }
        }.disabled(saving == "status")
          .accessibilityIdentifier("external-status")
      } footer: { Text("Access stops when Unic enters the background.") }
      Group {
        Section("Network") {
          Toggle("Local network", isOn: Binding(get: { !local }, set: { enabled in
            guard saving == nil else { return }
            if enabled { confirmLAN = true } else { update("listen", "127.0.0.1:" + portNumber) }
          })).confirmationDialog("Allow other devices on this network to connect?", isPresented: $confirmLAN) {
            Button("Allow", role: .destructive) { update("listen", "0.0.0.0:" + portNumber) }
          }
          HStack {
            TextField("Port", text: $port).keyboardType(.numberPad)
            Button("Save") { update("listen", (local ? "127.0.0.1:" : "0.0.0.0:") + port) }
              .disabled((UInt16(port) ?? 0) == 0 || port == portNumber)
          }
        }
        Section {
          Button(token.isEmpty ? "Show access token" : "Hide access token") {
            if token.isEmpty { run("show") } else { token = "" }
          }
          if phase == .active && !token.isEmpty { Text(token).textSelection(.enabled).privacySensitive() }
          Button("Replace token", role: .destructive) { rotate = true }
            .confirmationDialog("Invalidate the current token?", isPresented: $rotate) {
              Button("Replace token", role: .destructive) { run("rotate") }
            }
        }
      }.opacity(config == nil ? 0 : 1).disabled(config == nil).accessibilityHidden(config == nil)
    }
    .navigationTitle("External access")
    // Read status only after the app has admitted a foreground Engine.
    // A scene notification alone can precede that admission.
    .task(id: phase == .active && state.active) {
      clear()
      if phase == .active && state.active { refresh() }
    }
    .onDisappear { clear() }
    .alert("Allow other devices on this network to connect?", isPresented: $enableLAN) {
      Button("Cancel", role: .cancel) {}
      Button("Allow", role: .destructive) { update("enabled", true) }
    }
  }

  private func toggle(_ label: LocalizedStringKey, _ key: String) -> some View {
    Toggle(label, isOn: Binding(get: { config?[key] as? Bool == true }, set: { enabled in
      guard saving == nil else { return }
      if key == "enabled" && enabled && !local { enableLAN = true } else { update(key, enabled) }
    })).disabled(saving == key).accessibilityIdentifier("external-" + key)
  }

  private func clear() {
    generation += 1
    token = ""
    config = nil
    saving = nil
  }

  private func refresh() { run("status") }

  private func update(_ key: String, _ value: Any) {
    guard var next = config else { return }
    next[key] = value
    do { run(try request(next), field: key) } catch { failed = true }
  }

  private func run(_ action: String, field: String? = nil) {
    guard saving == nil && state.active else { return }
    token = ""
    saving = field ?? action
    let epoch = generation
    Task {
      defer { if epoch == generation { saving = nil } }
      do {
#if UNIC_UI_GATE && targetEnvironment(simulator)
        try await PixelScenes.shared.capturePendingAction()
#endif
        let response = try await state.host.withEngine { engine in
          try callGoString { engine.externalAccess(action, error: $0) }
        }
        guard epoch == generation, state.active else { return }
        if action == "show" || action == "rotate" { token = response } else {
          let previousPort = portNumber
          config = try object(response)
          if previousPort != portNumber { port = portNumber }
        }
        failed = false
      } catch { if epoch == generation { failed = true } }
    }
  }
}
