import SwiftUI

let privacyURL = URL(string: "https://www.uniclipboard.app/blog/ios-privacy-policy")!

extension AppState {
  static let captureKey = "unic.automatic-capture"
  static let applyKey = "unic.auto-apply-received"

  // The released Expo app stored these short values inline in AsyncStorage 2.
  // Only fill missing preferences. Never modify the previous app's manifest.
  func restorePreferences() async throws {
    let defaults = UserDefaults.standard
    if defaults.object(forKey: Self.captureKey) == nil || defaults.object(forKey: Self.applyKey) == nil {
      let old = try await Task.detached { () -> [String: String] in
        guard let id = Bundle.main.bundleIdentifier else { throw NativeFailure.malformed }
        let base = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                                appropriateFor: nil, create: false)
        let file = base.appendingPathComponent(id).appendingPathComponent("RCTAsyncLocalStorage_V1/manifest.json")
        do {
          guard let fields = try JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? Fields
          else { throw NativeFailure.malformed }
          var values = [String: String]()
          for key in [
            "unic.automatic-capture", "unic.auto-apply-received", "unic.theme-mode", "unic.history-display-settings"
          ] {
            if let value = fields[key] as? String {
              values[key] = value
            } else if fields[key] != nil {
              throw NativeFailure.malformed
            }
          }
          return values
        } catch let error as CocoaError where error.code == .fileReadNoSuchFile { return [:] }
      }.value
      for (key, fallback) in [(Self.captureKey, true), (Self.applyKey, false)]
      where defaults.object(forKey: key) == nil {
        if let value = old[key], value != "true" && value != "false" { throw NativeFailure.malformed }
        defaults.set(old[key].map { $0 == "true" } ?? fallback, forKey: key)
      }
      if let raw = old["unic.history-display-settings"],
         let layout = try? object(raw)["historyLayout"] as? String,
         ["grid", "list", "compact"].contains(layout), defaults.object(forKey: "unic.historyLayout") == nil {
        defaults.set(layout, forKey: "unic.historyLayout")
      }
      if let theme = old["unic.theme-mode"], defaults.object(forKey: "unic.theme-mode") == nil {
        defaults.set(theme, forKey: "unic.theme-mode")
      }
    }
    capture = defaults.bool(forKey: Self.captureKey)
    apply = defaults.bool(forKey: Self.applyKey)
  }

  func editSettings(relayAccessKey: String? = nil, _ edit: @escaping (inout Fields) throws -> Void) {
    perform {
      try await self.host.withEngine { engine in
        let snapshot = try object(callGoString { engine.getState($0) })
        guard let settings = snapshot["settings"] as? Fields, let revision = settings["revision"],
              var values = settings["value"] as? Fields else { throw NativeFailure.malformed }
        try edit(&values)
        var fields: Fields = ["expected_revision": revision, "value": values]
        if let relayAccessKey { fields["relay_access_key"] = relayAccessKey }
        let payload = try request(fields)
        _ = try callGoString { engine.updateSettings(payload, error: $0) }
      }
    }
  }

  func setSync(_ key: String, _ value: Bool) {
    editSettings { values in
      guard var policy = values["sync"] as? Fields else { throw NativeFailure.malformed }
      policy[key] = value
      values["sync"] = policy
    }
  }
}

struct SyncPreferences: View {
  @EnvironmentObject private var state: AppState
  @State private var rename = false
  @State private var name = ""
  var body: some View {
    Form {
      Section {
        Button { name = state.name; rename = true } label: {
          HStack {
            Text(ux("settings.live.deviceName"))
            Spacer()
            Text(state.name).lineLimit(1).foregroundStyle(.secondary)
            Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
          }
        }.buttonStyle(.plain).accessibilityIdentifier("device-name")
        toggle("syncEnabled", "enabled")
        toggle("syncRestore", "on_restore")
        toggle("syncFiles", "files")
        toggle("syncIntroductions", "introductions")
      }
      Section {
        Toggle(ux("settings.live.capture"), isOn: Binding(get: { state.capture }, set: { value in
          state.capture = value
          if !value { state.hint = nil }
          UserDefaults.standard.set(value, forKey: AppState.captureKey)
          state.perform { try await state.host.enableProbe(value) }
        })).accessibilityIdentifier("auto-capture")
      } footer: { Text(ux("settings.live.captureHint")) }
    }
    .alert(ux("settings.live.deviceName"), isPresented: $rename) {
      TextField(ux("settings.live.deviceName"), text: $name)
      Button("Cancel", role: .cancel) {}
      Button("Save") {
        let value = name.trimmingCharacters(in: .whitespacesAndNewlines)
        state.editSettings { $0["device_name"] = value }
      }
    }
  }
  private func toggle(_ title: String, _ key: String) -> some View {
    Toggle(ux("settings.live." + title), isOn: Binding(get: { state.sync[key] == true },
      set: { state.setSync(key, $0) })).disabled(state.sync[key] == nil)
  }
}

struct HistoryPreferences: View {
  @EnvironmentObject private var state: AppState
  private var settings: Fields { state.settings["history"] as? Fields ?? [:] }
  private func change(_ key: String, _ next: Any) {
    state.editSettings { root in
      guard var history = root["history"] as? Fields else { throw NativeFailure.malformed }
      history[key] = next; root["history"] = history
    }
  }
  var body: some View {
    Form {
      Section {
        Toggle(ux("settings.live.cleanup"), isOn: Binding(get: { settings["auto_cleanup"] as? Bool == true },
          set: { change("auto_cleanup", $0) })).accessibilityIdentifier("history-cleanup")
        option("retention_days", "settings.live.retention", [0, 7, 30, 90, 180, 365], "retention-days")
        option(
          "max_items", "settingsStorage.history.maxItemsLabel", [0, 100, 200, 500, 1000, 2000, 5000, 10000],
          "history-max-items")
      }
      Section {
        ForEach(["starred", "pinned"], id: \.self) { tag in
          let excluded = settings["excluded_tags"] as? [String] ?? []
          Toggle(ux("settings.live." + tag), isOn: Binding(get: { excluded.contains(tag) }, set: { value in
            change("excluded_tags", excluded.filter { $0 != tag } + (value ? [tag] : []))
          })).accessibilityIdentifier("exclude-" + tag)
        }
      } header: { Text(ux("settings.live.excludedTags")) } footer: { Text(ux("settings.live.excludedHint")) }
    }
  }
  private func option(_ key: String, _ title: String, _ values: [Int], _ id: String) -> some View {
    let current = settings[key] as? Int ?? 0
    return Picker(ux(title), selection: Binding(get: { current }, set: { change(key, $0) })) {
      ForEach(Set(values + [current]).sorted(), id: \.self) { value in
        Text(value == 0 ? ux("settings.live.unlimited") :
            ux(key == "max_items" ? "settings.live.itemsValue" : "settings.live.daysValue", ["count": "\(value)"])
        ).tag(value)
      }
    }.accessibilityIdentifier(id)
  }
}

struct ClipboardAccess: View {
  @EnvironmentObject private var state: AppState
  @State private var requested = false
  @State private var guide = false
  @State private var step = 0
  private func label(_ key: String) -> String { ux("settingsPermissions.clipboardAccess." + key) }
  private func systemSettings() {
    if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
  }
  var body: some View {
    Form {
      Section {
        VStack(alignment: .leading, spacing: 16) {
          HStack(spacing: 12) {
            TileIcon(icon: "doc.on.clipboard", color: .blue)
            Text(label("hero.title")).font(.system(size: 20, weight: .bold))
          }
          Text(label("hero.description")).font(.system(size: 15)).foregroundStyle(.secondary)
          VStack(spacing: 6) {
            Text(label("prompt.title")).font(.system(size: 15, weight: .semibold))
            Text(label("prompt.message")).font(.system(size: 13))
            HStack {
              Text(label("prompt.allow")).foregroundStyle(.blue).frame(maxWidth: .infinity, minHeight: 40)
                .background(.blue.opacity(0.1), in: Capsule())
              Text(label("prompt.deny")).foregroundStyle(.secondary).frame(maxWidth: .infinity, minHeight: 40)
                .background(.quaternary, in: Capsule())
            }.font(.system(size: 14, weight: .medium)).padding(.top, 6)
          }.padding(12).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
            .shadow(color: .black.opacity(0.12), radius: 12, y: 6).padding(18)
            .background(Color.page, in: RoundedRectangle(cornerRadius: 18)).accessibilityHidden(true)
          Button {
            let board = UIPasteboard.general
            if board.hasStrings { _ = board.string } else if board.hasImages { _ = board.image }
            requested = true
            state.scheduleRefresh()
          } label: {
            Label(label(requested ? "hero.triggerAgain" : "hero.trigger"), systemImage: "hand.tap")
              .font(.system(size: 17, weight: .semibold)).foregroundStyle(Color(uiColor: .systemBackground))
              .frame(maxWidth: .infinity, minHeight: 50).background(Color.ink, in: Capsule())
          }.buttonStyle(.plain).accessibilityIdentifier("clipboard-access-trigger")
          Text(label(requested ? "hero.triggered" : "hero.emptyClipboardHint"))
            .font(.system(size: 13)).multilineTextAlignment(.center).foregroundStyle(.secondary).frame(
              maxWidth: .infinity)
        }.padding(.vertical, 8)
      }
      Section {
        ForEach(["observe", "apply"], id: \.self) { key in
          let status = state.capabilities[key] ?? "unavailable"
          LabeledContent(ux("settings.live." + key)) {
            Text(ux("settings.live.status." + status)).foregroundStyle(
              status == "available" ? Color.green : Color.orange)
          }.accessibilityIdentifier("clipboard-" + key)
        }
      }
      Section {
        Button { step = 0; guide = true } label: {
          HStack {
            TileIcon(icon: "list.number", color: .gray)
            VStack(alignment: .leading) {
              Text(label("fallbackSection.guideRow"))
              Text(label("fallbackSection.guideRowSubtitle")).font(.footnote).foregroundStyle(.secondary)
            }
            Spacer()
            Image(systemName: "chevron.right").foregroundStyle(.tertiary)
          }
        }.foregroundStyle(.primary).accessibilityIdentifier("clipboard-access-settings-guide")
        Button(action: systemSettings) {
          HStack { TileIcon(icon: "gearshape.fill", color: .gray); Text(label("fallbackSection.openSettings")) }
        }.foregroundStyle(.primary).accessibilityIdentifier("clipboard-system-settings")
      } header: { Text(label("fallbackSection.header")) } footer: { Text(label("fallbackSection.footer")) }
    }
    .sheet(isPresented: $guide) {
      NavigationStack {
        let key = "guide.steps." + ["findApp", "openPaste", "chooseAllow"][step] + "."
        VStack(spacing: 18) {
          Text(label(key + "title")).font(.title2.bold())
          Text(label(key + "description"))
          Text(label(key + "tip")).font(.footnote).foregroundStyle(.secondary)
          HStack {
            if step > 0 { Button(label("guide.back")) { step -= 1 } }
            Spacer()
            Button(label("guide.openSettings"), action: systemSettings)
            Spacer()
            Button(label(step == 2 ? "guide.done" : "guide.next")) {
              if step == 2 { guide = false } else { step += 1 }
            }
          }
        }.padding().navigationTitle(label("guide.title")).navigationBarTitleDisplayMode(.inline)
          .toolbar { Button("Close") { guide = false } }
      }.presentationDetents([.medium, .large])
    }
  }
}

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

struct StoragePage: View {
  @EnvironmentObject private var state: AppState
  @State private var usage: Fields?
  @State private var refresh = 0
  @State private var confirm = false

  @State private var clearing = false
  private func label(_ key: String) -> String { ux("settingsStorage." + key) }
  var body: some View {
    Form {
      Section {
        if let usage {
          bytes("totalLabel", "total_bytes", usage)
          bytes("app", "app_bytes", usage)
          bytes("data", "stored_bytes", usage)
          bytes("received", "received_bytes", usage)
          bytes("database", "database_bytes", usage)
          bytes("cache", "cache_bytes", usage)
        } else { ProgressView() }
      } header: { Text(label("overview.usageTitle")) } footer: { Text(label("overview.hint")) }
      Section {
        limit("storage", "max_bytes", "appStorageLimit", [1024, 2048, 4096, 8192])
          .accessibilityIdentifier("app-storage-limit")
        limit("sync", "cross_network_file_max_bytes", "crossNetworkFileLimit", [0, 10, 25, 50, 100])
          .accessibilityIdentifier("cross-network-file-limit")
      }
      Section {
        Button(label("cache.clean"), role: .destructive) { confirm = true }
          .disabled(clearing).accessibilityIdentifier("clear-previews")
          .confirmationDialog(label("cache.clearDialogTitle"), isPresented: $confirm, titleVisibility: .visible) {
            Button(label("cleanUp"), role: .destructive) {
              clearing = true
              state.perform {
                defer { clearing = false }
                try await state.host.withEngine { try $0.clearHistoryPreviews() }
                refresh += 1
              }
            }
          } message: { Text(label("cache.clearDialogMessage")) }
      }
      Section {
        Button(label("migration.title")) { Task { await state.importBackup() } }
          .accessibilityIdentifier("storage-migrate-v1")
      } footer: { Text(label("migration.description")) }
    }
    .task(id: refresh) {
      do {
        let value = try object(await state.host.storageUsage())
        if !Task.isCancelled { usage = value }
      } catch { state.report(error) }
    }
  }

  private func limit(_ section: String, _ field: String, _ title: String, _ options: [Int]) -> some View {
    let current = (state.settings[section] as? Fields)?[field] as? Int ?? 0
    let presets = options.map { $0 * 1_048_576 }
    return Picker(ux("settings.live." + title), selection: Binding(get: { current }, set: { next in
      state.editSettings { root in
        guard var group = root[section] as? Fields else { throw NativeFailure.malformed }
        group[field] = next
        root[section] = group
      }
    })) {
      ForEach(Set(presets + [current]).sorted(), id: \.self) { value in
        Text(
          value == 0
            ? ux(section == "sync" ? "settings.live.crossNetworkFilesDisabled" : "settings.live.unlimited")
            :
          ByteCountFormatter.string(fromByteCount: Int64(value), countStyle: .binary)).tag(value)
      }
    }
  }

  @ViewBuilder private func bytes(_ name: String, _ key: String, _ value: Fields) -> some View {
    if let size = value[key] as? NSNumber {
      LabeledContent(
        label("overview." + name),
        value: ByteCountFormatter.string(fromByteCount: size.int64Value, countStyle: .file))
    }
  }
}

struct ShareGuide: View {
  @State private var showing = false
  @State private var index = 0
  private let pages = ["openSheet", "findMore", "addFavorite", "moveToTop"]
  private let icons = ["square.and.arrow.up", "ellipsis.circle", "plus.circle.fill", "line.3.horizontal"]
  private func label(_ key: String) -> String { ux("settingsIos.share." + key) }
  var body: some View {
    Form {
      Section {
        Label(label("hero.title"), systemImage: "square.and.arrow.up").font(.headline)
        Text(label("hero.description")).foregroundStyle(.secondary)
        ForEach(["tapShare", "pickApp", "chooseDevices"], id: \.self) { Text(label("flow." + $0)) }
        ShareLink(item: label("testMessage")) { Text(label("tryButton")) }
      }
      Section(label("worksWith.title")) {
        ForEach(["text", "links", "images", "files"], id: \.self) { Text(label("worksWith." + $0)) }
      }
      Section {
        Button { index = 0; showing = true } label: {
          VStack(alignment: .leading, spacing: 4) {
            Text(label("quickAccess.favoritesRow"))
            Text(label("quickAccess.favoritesRowSubtitle")).font(.footnote).foregroundStyle(.secondary)
          }
        }.accessibilityIdentifier("share-favorites-guide")
      } header: { Text(label("quickAccess.title")) } footer: { Text(label("quickAccess.footer")) }
    }
    .sheet(isPresented: $showing) {
      NavigationStack {
        VStack {
          TabView(selection: $index) {
            ForEach(pages.indices, id: \.self) { index in
              ScrollView {
                VStack(spacing: 20) {
                  Image(systemName: icons[index]).font(.system(size: 52)).foregroundStyle(.blue)
                    .frame(width: 96, height: 96).background(
                      .secondary.opacity(0.1), in: RoundedRectangle(cornerRadius: 24))
                  Text(label("guide.steps." + pages[index] + ".title")).font(.title2.bold())
                  Text(label("guide.steps." + pages[index] + ".description"))
                  ShareLink(item: label("testMessage")) { Text(label("guide.openShareSheet")) }
                }.multilineTextAlignment(.center).padding(24).frame(maxWidth: .infinity)
              }.tag(index)
            }
          }.tabViewStyle(.page)
          HStack {
            Button(label("guide.back")) { index -= 1 }.disabled(index == 0)
            Spacer()
            Text(ux("settingsIos.share.guide.progress", ["current": String(index + 1), "total": String(pages.count)]))
              .font(.footnote).foregroundStyle(.secondary)
            Spacer()
            Button(label(index == pages.count - 1 ? "guide.done" : "guide.next")) {
              if index == pages.count - 1 { showing = false } else { index += 1 }
            }
          }.padding()
        }.navigationTitle(label("guide.title")).navigationBarTitleDisplayMode(.inline)
          .toolbar { Button(label("guide.close")) { showing = false } }
      }.presentationDetents([.medium, .large])
    }
  }
}
