import SwiftUI

struct KeyboardPage: View {
  @EnvironmentObject private var state: AppState
  @State private var settings: KeyboardBridge.Preferences?
  private struct Edit {
    let key: String
    let path: WritableKeyPath<KeyboardBridge.Preferences, Bool>
    let value: Bool
  }
  @State private var edits: [Edit] = []

  @Environment(\.scenePhase) private var phase
  @State private var added: Bool?
  @State private var observation = KeyboardBridge.Observation.waiting
  @State private var started = Date.now
  @State private var check = 0
  @State private var sample = ""
  @FocusState private var testing: Bool
  private func label(_ key: String) -> String { ux("settingsIos.keyboard." + key) }

  var body: some View {
    Form {
      Section {
        KeyboardSetup(added: added == true) { testing = true }
      } header: {
        let done = added == true ? 1 : 0
        Text(ux("settingsIos.keyboard.setup.title", ["done": String(done)]))
      } footer: { Text(label("setup.fullAccess.readsOnly")) }
      Section {
        TextField(label("howToUse.tryPlaceholder"), text: $sample).focused($testing).privacySensitive()
          .accessibilityIdentifier("keyboard-try-input")
        if !sample.isEmpty { Text(sample).font(.caption).foregroundStyle(.secondary).privacySensitive() }
      } header: {
        Text(label("howToUse.tryLabel"))
      } footer: {
        Text(status).accessibilityIdentifier("keyboard-observation")
      }
      if settings != nil {
        Section {
          toggle("sync.autoCapture", \.autoSyncEnabled).accessibilityIdentifier("keyboard-auto-sync")
          Button(action: openAppSettings) {
            SettingsLabel(title: label("sync.pastePermissionTitle"), icon: "doc.on.clipboard", color: .orange,
                          subtitle: label("sync.pastePermissionSubtitle"))
          }.buttonStyle(.plain).accessibilityIdentifier("keyboard-paste-permission")
        } header: { Text(label("sync.title")) } footer: { Text(label("sync.footer")) }
        Section {
          toggle("feedback.sound", \.soundEnabled).accessibilityIdentifier("keyboard-feedback-sound")
          toggle("feedback.haptic", \.hapticEnabled).accessibilityIdentifier("keyboard-feedback-haptic")
        } header: { Text(label("feedback.title")) } footer: { Text(label("feedback.footer")) }
      }
      Section {
        Button(action: openAppSettings) {
          SettingsLabel(title: label("systemSettings.row"), icon: "gearshape.fill")
        }.buttonStyle(.plain).accessibilityIdentifier("keyboard-system-settings")
      } footer: { Text(label("systemSettings.footer")) }
    }
    .task(id: phase) {
      started = .now
      check = 0
      observation = .waiting
      added = phase == .active ? KeyboardBridge.added : nil
      guard phase == .active else { return }
      do {
        let value = try await state.host.keyboardPreferences()
        guard !Task.isCancelled, edits.isEmpty else { return }
        settings = value
      } catch { if !Task.isCancelled { state.report(error) } }
    }
    .onValueChange(of: testing) { _ in check += 1 }
    .onReceive(NotificationCenter.default.publisher(for: UITextInputMode.currentInputModeDidChangeNotification)) { _ in
      if testing { check += 1 }
    }
    .task(id: phase == .active ? check : nil) { await observeKeyboard() }
  }

  private var status: String {
    guard let added else { return label("status.undetectable") }
    guard added else { return label("status.notAdded") }
    let key: String
    switch observation {
    case .waiting: key = "waiting"
    case .unconfirmed: key = "unconfirmed"
    case .recent: key = "detected"
    }
    return label("setup.switch." + key)
  }

  private func observeKeyboard() async {
    guard phase == .active, check > 0, added == true else { return }
    do {
      // Let the extension finish appearing. Text edits never trigger a read.
      if testing { try await Task.sleep(for: .milliseconds(750)) }
      let result = try await state.host.keyboardObservation(since: started)
      try Task.checkCancellation()
      observation = result
      if case .recent(let until) = result {
        try await Task.sleep(for: .seconds(max(0, until.timeIntervalSinceNow)))
        try Task.checkCancellation()
        observation = .waiting
      }
    } catch {
      if !Task.isCancelled { observation = .unconfirmed }
    }
  }

  private func saveNext() async {
    while let edit = edits.first, var value = settings {
      value[keyPath: edit.path] = edit.value
      do {
#if UNIC_UI_GATE && targetEnvironment(simulator)
        try await PixelScenes.shared.capturePendingAction()
#endif
        try await state.host.saveKeyboardPreferences(value)
        settings = value
      } catch { state.report(error) }
      edits.removeFirst()
    }
  }

  private func toggle(_ key: String, _ path: WritableKeyPath<KeyboardBridge.Preferences, Bool>) -> some View {
    Toggle(isOn: Binding(get: { settings?[keyPath: path] ?? false }, set: { next in
      guard settings != nil, !edits.contains(where: { $0.key == key }) else { return }
      edits.append(Edit(key: key, path: path, value: next))
      if edits.count == 1 { Task { await saveNext() } }
    })) {
      let icon = key == "sync.autoCapture" ? "arrow.triangle.2.circlepath"
        : key == "feedback.sound" ? "speaker.wave.2.fill" : "iphone.radiowaves.left.and.right"
      SettingsLabel(title: label(key), icon: icon,
                    color: key == "sync.autoCapture" ? .green : key == "feedback.sound" ? .blue : .settingsViolet)
    }.disabled(edits.contains { $0.key == key })
  }
}

struct ShortcutsPage: View {
  @EnvironmentObject private var state: AppState
  @State private var target: String?

  private var targetSelection: Binding<String?> {
    Binding(get: { target }, set: { next in
      guard let next, next != target else { return }
      do {
        try UnicShortcutSyncCoordinator.shared.setDefaultTargetDeviceID(next.isEmpty ? nil : next)
        target = next
      } catch {
        state.issue = label("target.saveFailed")
      }
    })
  }

  private func label(_ key: String) -> String { ux("settingsIos.shortcuts." + key) }
  private var link: URL? {
    guard let raw = Bundle.main.object(forInfoDictionaryKey: "UnicShortcutImportURL") as? String,
          let url = URL(string: raw), url.scheme?.lowercased() == "https",
          ["www.icloud.com", "icloud.com"].contains(url.host?.lowercased() ?? ""),
          url.user == nil, url.password == nil, url.port == nil,
          url.path.range(of: "^/shortcuts/[A-Za-z0-9_-]+/?$", options: .regularExpression) != nil else { return nil }
    return url
  }

  var body: some View {
    Form {
      Section {
        VStack(spacing: 16) {
          SettingsIntro(title: label("hero.title"), detail: label("hero.description"),
                        icon: "bolt.fill", color: .settingsViolet, spacing: 16)
          SettingsFlow(steps: [
            ("doc.on.clipboard", label("flow.getClipboard")),
            ("arrow.triangle.2.circlepath", label("flow.syncToUnic")),
            ("checkmark.circle", label("flow.instantDone"))
          ], color: .settingsViolet)
          Link(destination: link ?? URL(string: "shortcuts://")!) {
            SettingsAction(title: label(link == nil ? "openShortcutsButton" : "importButton"),
                           icon: "arrow.up.right.square.fill")
          }.buttonStyle(.plain).accessibilityIdentifier("shortcuts-primary-action")
        }.padding(.vertical, 8)
      }
      Section {
        let peers = state.devices.filter { $0.trust == "trusted" }
        Picker(selection: targetSelection) {
          if target == nil {
            Text(ux("home.outbound.unknown")).tag(nil as String?).disabled(true)
          } else if let target, !target.isEmpty, !peers.contains(where: { $0.id == target }) {
            Text(ux("home.outbound.unknownDevice")).tag(Optional(target)).disabled(true)
          }
          Text(label("target.allDevices")).tag(Optional(""))
          ForEach(peers) { peer in Text(peer.title).tag(Optional(peer.id)) }
        } label: {
          SettingsLabel(title: label("target.label"), icon: "laptopcomputer", color: .blue)
        }
        .accessibilityIdentifier("shortcuts-default-target")
        .task {
          do {
            target = try UnicShortcutSyncCoordinator.shared.defaultTargetDeviceID() ?? ""
          } catch {
            target = nil
            state.report(error)
          }
        }
      } header: { Text(label("target.sectionTitle")) } footer: { Text(label("target.footer")) }
      instructions("steps", ["step1", "step2", "step3"])
      instructions("triggers", ["actionButton", "backTap", "controlCenter"])
    }
  }

  private func instructions(_ group: String, _ items: [String]) -> some View {
    Section {
      ForEach(items.indices, id: \.self) { index in
        let key = group + "." + items[index]
        HStack(alignment: .top, spacing: 12) {
          if group == "steps" {
            Image(systemName: "\(index + 1).circle.fill").font(.system(size: 22)).foregroundStyle(Color.settingsViolet)
          } else {
            TileIcon(icon: ["button.programmable", "hand.tap", "switch.2"][index],
                     color: [Color.orange, .blue, .settingsIndigo][index])
          }
          VStack(alignment: .leading, spacing: 3) {
            Text(label(key + ".title")).font(.subheadline.weight(.semibold))
            Text(label(key + ".detail")).font(.footnote).foregroundStyle(.secondary)
              .fixedSize(horizontal: false, vertical: true)
          }
        }.padding(.vertical, 4)
      }
    } header: { Text(label(group + ".sectionTitle")) } footer: {
      if group == "steps" { Text(label("steps.relayNote")) }
    }
  }
}
