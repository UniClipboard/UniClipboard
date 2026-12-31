import SwiftUI

struct KeyboardPage: View {
  @EnvironmentObject private var state: AppState
  @State private var settings: KeyboardBridge.Preferences?
  @State private var saving = false

  @State private var added = false
  @State private var fullAccess = false
  @State private var sample = ""
  private func label(_ key: String) -> String { ux("settingsIos.keyboard." + key) }

  var body: some View {
    Form {
      Section {
        let hero = added ? (fullAccess ? "ready" : "almostThere") : "hero"
        let ready = added && fullAccess
        VStack(alignment: .leading, spacing: 14) {
          SettingsIntro(title: label(hero + ".title"), detail: label(hero + ".description"),
                        icon: ready ? "checkmark.circle.fill" : "keyboard", color: ready ? .green : .settingsIndigo)
          if !ready {
            Button(action: openAppSettings) {
              SettingsAction(title: label("openSettings"), icon: "gearshape.fill")
            }.buttonStyle(.plain).accessibilityIdentifier("keyboard-open-settings")
          }
        }.padding(.vertical, 8)
      }
      Section {
        step("add", 1, done: added, note: "subtitle", status: added ? "done" : "notAdded")
          .accessibilityIdentifier("keyboard-step-add")
        step("fullAccess", 2, done: fullAccess, note: "path", status: fullAccess ? "on" : "notChecked")
          .accessibilityIdentifier("keyboard-step-full-access")
        step("switch", 3, done: fullAccess, note: "instructions", status: fullAccess ? "detected" : "notChecked")
          .accessibilityIdentifier("keyboard-step-switch")
      } header: {
        let done = (added ? 1 : 0) + (fullAccess ? 2 : 0)
        Text(ux("settingsIos.keyboard.setup.title", ["done": String(done)]))
      } footer: { Text(label("openSettingsHint")) }
      Section {
        TextField(label("howToUse.tryPlaceholder"), text: $sample)
          .accessibilityIdentifier("keyboard-try-input")
        if !sample.isEmpty { Text(sample).font(.caption).foregroundStyle(.secondary).privacySensitive() }
      } header: {
        Text(label("howToUse.tryLabel"))
      } footer: {
        Text(label(fullAccess ? "setup.switch.detected" : "setup.switch.stillOffHint"))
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
    .task(id: state.active ? sample : nil) {
      guard state.active else { return }
      do {
        let (value, status) = try await state.host.keyboardPreferences()
        guard !Task.isCancelled else { return }
        settings = value
        added = status["added"] as? Bool == true
        fullAccess = status["has_full_access_seen"] as? Bool == true
      } catch { state.report(error) }
    }
  }

  private func step(_ key: String, _ number: Int, done: Bool, note: String, status: String) -> some View {
    SettingsLabel(title: label("setup." + key + ".title"),
                  icon: done ? "checkmark.circle.fill" : "\(number).circle.fill",
                  color: done ? .green : .settingsIndigo, subtitle: label("setup." + key + "." + note),
                  value: label("status." + status), status: done ? .green : key == "add" ? .orange : .secondary)
  }

  private func toggle(_ key: String, _ path: WritableKeyPath<KeyboardBridge.Preferences, Bool>) -> some View {
    Toggle(isOn: Binding(get: { settings?[keyPath: path] ?? false }, set: { next in
      guard var value = settings else { return }
      value[keyPath: path] = next
      saving = true
      Task {
        defer { saving = false }
        do {
          try await state.host.saveKeyboardPreferences(value)
          settings = value
        } catch { state.report(error) }
      }
    })) {
      let icon = key == "sync.autoCapture" ? "arrow.triangle.2.circlepath"
        : key == "feedback.sound" ? "speaker.wave.2.fill" : "iphone.radiowaves.left.and.right"
      SettingsLabel(title: label(key), icon: icon,
                    color: key == "sync.autoCapture" ? .green : key == "feedback.sound" ? .blue : .settingsViolet)
    }.disabled(saving)
  }
}

struct ShortcutsPage: View {
  @EnvironmentObject private var state: AppState
  @State private var target = UnicShortcutSyncCoordinator.shared.defaultTargetDeviceID() ?? ""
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
        Picker(selection: $target) {
          Text(label("target.allDevices")).tag("")
          ForEach(state.devices.filter { $0.trust == "trusted" }) { peer in Text(peer.title).tag(peer.id) }
        } label: {
          SettingsLabel(title: label("target.label"), icon: "laptopcomputer", color: .blue)
        }.onChange(of: target) { id in
          UnicShortcutSyncCoordinator.shared.setDefaultTargetDeviceID(id.isEmpty ? nil : id)
        }.accessibilityIdentifier("shortcuts-default-target")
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
            Text(label(key + ".title")).font(.system(size: 15, weight: .semibold))
            Text(label(key + ".detail")).font(.system(size: 13)).foregroundStyle(.secondary)
              .fixedSize(horizontal: false, vertical: true)
          }
        }.padding(.vertical, 4)
      }
    } header: { Text(label(group + ".sectionTitle")) } footer: {
      if group == "steps" { Text(label("steps.relayNote")) }
    }
  }
}
