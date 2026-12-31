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
        Label(label(hero + ".title"), systemImage: "keyboard").font(.headline)
        Text(label(hero + ".description")).font(.subheadline).foregroundStyle(.secondary)
        Button(label("openSettings")) {
          if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
        }.accessibilityIdentifier("keyboard-open-settings")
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
      } header: {
        Text(label("howToUse.tryLabel"))
      } footer: {
        Text(label(fullAccess ? "setup.switch.detected" : "setup.switch.stillOffHint"))
      }
      if settings != nil {
        Section {
          toggle("sync.autoCapture", \.autoSyncEnabled).accessibilityIdentifier("keyboard-auto-sync")
          NavigationLink { ClipboardAccess() } label: {
            VStack(alignment: .leading, spacing: 3) {
              Text(label("sync.pastePermissionTitle"))
              Text(label("sync.pastePermissionSubtitle")).font(.footnote).foregroundStyle(.secondary)
            }
          }.accessibilityIdentifier("keyboard-paste-permission")
        } header: { Text(label("sync.title")) } footer: { Text(label("sync.footer")) }
        Section {
          toggle("feedback.sound", \.soundEnabled).accessibilityIdentifier("keyboard-feedback-sound")
          toggle("feedback.haptic", \.hapticEnabled).accessibilityIdentifier("keyboard-feedback-haptic")
        } header: { Text(label("feedback.title")) } footer: { Text(label("feedback.footer")) }
      }
    }
    .task(id: state.active) {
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
    HStack(alignment: .top, spacing: 12) {
      Image(systemName: done ? "checkmark.circle.fill" : "\(number).circle.fill")
        .font(.title2).foregroundStyle(done ? Color.green : .indigo)
      VStack(alignment: .leading, spacing: 4) {
        HStack {
          Text(label("setup." + key + ".title"))
          Spacer(minLength: 4)
          Text(label("status." + status)).font(.footnote)
            .foregroundStyle(done ? Color.green : key == "add" ? .orange : .secondary)
        }
        Text(label("setup." + key + "." + note)).font(.footnote).foregroundStyle(.secondary)
        if key == "fullAccess" {
          DisclosureGroup(label("setup.fullAccess.subtitle")) {
            ForEach(["readsOnly", "sendsOnly", "systemWarning"], id: \.self) { item in
              Text(label("setup.fullAccess." + item)).font(.footnote)
            }
          }.font(.footnote)
        }
      }
    }.accessibilityElement(children: .contain)
  }

  private func toggle(_ key: String, _ path: WritableKeyPath<KeyboardBridge.Preferences, Bool>) -> some View {
    Toggle(label(key), isOn: Binding(get: { settings?[keyPath: path] ?? false }, set: { next in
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
    })).disabled(saving)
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
        Label(label("hero.title"), systemImage: "bolt.fill").font(.headline)
        Text(label("hero.description")).foregroundStyle(.secondary)
        Link(
          label(link == nil ? "openShortcutsButton" : "importButton"),
          destination: link ?? URL(string: "shortcuts://")!
        )
          .accessibilityIdentifier("shortcuts-primary-action")
      }
      Section {
        Picker(label("target.label"), selection: $target) {
          Text(label("target.allDevices")).tag("")
          ForEach(state.devices.filter { $0.trust == "trusted" }) { peer in Text(peer.title).tag(peer.id) }
        }.onChange(of: target) { id in
          UnicShortcutSyncCoordinator.shared.setDefaultTargetDeviceID(id.isEmpty ? nil : id)
        }.accessibilityIdentifier("shortcuts-default-target")
      } header: { Text(label("target.sectionTitle")) } footer: { Text(label("target.footer")) }
      instructions("steps", ["step1", "step2", "step3"])
      instructions("triggers", ["actionButton", "backTap", "controlCenter"])
    }
  }

  private func instructions(_ group: String, _ items: [String]) -> some View {
    Section(label(group + ".sectionTitle")) {
      ForEach(items, id: \.self) { key in
        VStack(alignment: .leading, spacing: 5) {
          Text(label(group + "." + key + ".title"))
          Text(label(group + "." + key + ".detail")).font(.footnote).foregroundStyle(.secondary)
        }
      }
    }
  }
}
