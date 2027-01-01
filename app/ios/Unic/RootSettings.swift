import SwiftUI
#if UNIC_UI_GATE && targetEnvironment(simulator)
extension Destination: CaseIterable {}
extension Preferences {
  static var gateRoutes: [String] { Destination.allCases.map(\.rawValue) }
}
#endif

private enum Destination: String, Hashable {
  case account, sync, history, clipboard, storage, network, externalAccess, keyboard, share, shortcuts
  case diagnostics, privacy, about, developer

  var title: String {
    switch self {
    case .keyboard, .share, .shortcuts: return ux("settingsIos.extensions." + rawValue)
    default: return ux("settings.category." + rawValue)
    }
  }
}

struct Preferences: View {
  @EnvironmentObject private var state: AppState
  @EnvironmentObject private var shell: AppNavigation
  @AppStorage("unic.theme-mode") private var theme = "auto"
  @AppStorage("unic.language") private var language = ""
  @State private var path = [Destination]()
  private var login = CloudLogin()
  private let teal = Color(red: 0.196, green: 0.678, blue: 0.902)
  private var limit: Int { (state.settings["history"] as? Fields)?["max_items"] as? Int ?? 0 }

  var body: some View {
    NavigationStack(path: $path) {
      ZStack(alignment: .top) {
        ScrollView {
          VStack(alignment: .leading, spacing: 0) {
            group("settings.live.cloudSection", foot: "settings.live.cloudFooter") {
              if let account = state.cloudAccount, account.signedIn || account.reauthRequired == true {
                let expired = account.reauthRequired == true
                let empty = state.officialRelay && state.relayQuota?.exhausted == true
                Button { path.append(.account) } label: {
                  SettingsLabel(title: account.identity, icon: "icloud", color: expired ? .orange : .blue,
                                value: expired ? ux("settings.live.cloudReauthRequired")
                                  : empty ? ux("settings.live.relayQuotaExhaustedShort") : "",
                                status: expired ? .orange : .red, arrow: "chevron.right")
                    .settingsRow().contentShape(Rectangle())
                }.buttonStyle(.plain).privacySensitive().accessibilityIdentifier("cloud-account")
              } else {
                Button { login.start() } label: {
                  SettingsLabel(title: ux(login.busy ? "settings.live.cloudSigningIn" : "settings.live.cloudSignIn"),
                                icon: "icloud", color: .blue, arrow: "chevron.right")
                    .settingsRow().contentShape(Rectangle())
                }.buttonStyle(.plain).disabled(login.busy).accessibilityIdentifier("cloud-sign-in")
              }
            }
            group("settings.hub.clipboardSync.title", foot: "settingsIos.sync.footer") {
              syncToggle("autoApply", "arrow.down.doc", .green, "settings-auto-apply",
                         Binding(get: { state.apply }, set: { enabled in
                state.apply = enabled
                UserDefaults.standard.set(enabled, forKey: AppState.applyKey)
              }))
              divider
              syncToggle("autoPush", "arrow.up.doc", teal, "settings-auto-push",
                         Binding(get: { state.sync["automatic"] == true }, set: { state.setSync("automatic", $0) }))
              divider
              row(.sync, "arrow.triangle.2.circlepath", .blue)
            }
            group("settings.general.sectionTitle") {
              row(
                .history, "clock.arrow.circlepath", .blue,
                detail: limit == 0 ? ux("settings.live.unlimited") : limit.formatted())
              divider
              row(.clipboard, "doc.on.clipboard", .orange)
              divider
              HStack(spacing: 12) {
                TileIcon(icon: "circle.lefthalf.filled", color: .settingsIndigo)
                Text(ux("settings.general.theme"))
                Spacer()
                Picker(ux("settings.general.theme"), selection: $theme) {
                  Text(ux("settings.appearance.mode.system")).tag("auto")
                  Text(ux("settings.appearance.mode.light")).tag("light")
                  Text(ux("settings.appearance.mode.dark")).tag("dark")
                }.labelsHidden().tint(.secondary).accessibilityIdentifier("appearance")
              }.settingsRow()
              divider
              HStack(spacing: 12) {
                TileIcon(icon: "globe", color: teal)
                Text(ux("common.language.title"))
                Spacer()
                Picker(ux("common.language.title"), selection: $language) {
                  Text(ux("common.language.system")).tag("")
                  Text("简体中文").tag("zh-Hans")
                  Text("English").tag("en")
                  Text("Русский").tag("ru")
                  Text("Português (Brasil)").tag("pt-BR")
                  Text("Deutsch").tag("de")
                }.labelsHidden().tint(.secondary).accessibilityIdentifier("language")
              }.settingsRow()
              divider
              row(.storage, "externaldrive", .settingsViolet)
              divider
              row(.network, "network", teal)
            }
            group("settings.category.extensions", foot: "settingsIos.extensions.footer") {
              row(.externalAccess, "network", .settingsIndigo)
              divider
              row(.keyboard, "keyboard", .settingsIndigo)
              divider
              row(.share, "square.and.arrow.up", .green)
              divider
              row(.shortcuts, "bolt.fill", .settingsViolet)
            }
            group("settings.category.support") {
              let prefix =
                (language.isEmpty ? Bundle.main.preferredLocalizations.first ?? "" : language).hasPrefix("zh")
                ? "/zh" : ""
              Link(destination: URL(string: "https://docs.uniclipboard.app" + prefix + "/getting-started/install")!) {
                HStack(spacing: 12) {
                  TileIcon(icon: "laptopcomputer", color: teal)
                  Text(ux("settings.category.useOnDesktop"))
                  Spacer()
                  Image(systemName: "arrow.up.right").font(.system(size: 13, weight: .semibold)).foregroundStyle(
                    .secondary)
                }.settingsRow()
              }.foregroundStyle(.primary).accessibilityIdentifier("use-on-desktop")
              divider
              row(.diagnostics, "waveform.path.ecg", .red)
            }
            group("settings.category.other") {
              row(.privacy, "hand.raised.fill", .blue)
              divider
              row(
                .about, "info.circle", .gray,
                detail: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "")
              divider
              row(.developer, "wrench.and.screwdriver", .gray)
            }
          }.padding(.horizontal, shell.tabletTabs ? 92 : 16).padding(.top, 4).padding(.bottom, 105)
        }.trackDock(shell)
          .safeAreaInset(edge: .top, spacing: 0) { RootTitle(tab: .settings) { EmptyView() } }
      }
      .background(Color.page.ignoresSafeArea())
      .toolbar(.hidden, for: .navigationBar)
      .navigationDestination(for: Destination.self) { target in
        page(target).navigationTitle(target.title).navigationBarTitleDisplayMode(.inline)
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.page, "settings-" + target.rawValue))
#endif
      }
      .onDisappear { login.cancel() }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .onReceive(PixelScenes.shared.open) { key in path = Destination(rawValue: key).map { [$0] } ?? [] }
#endif
    }.onValueChange(of: path) { next in
      shell.immersive = !next.isEmpty
      shell.minimized = false
    }
  }

  private var divider: some View { Divider().padding(.leading, 56) }

  private func group<Content: View>(_ header: String, foot: String? = nil, @ViewBuilder content: () -> Content)
    -> some View {
    VStack(alignment: .leading, spacing: 0) {
      Text(ux(header)).font(.subheadline.weight(.semibold)).foregroundStyle(.secondary)
        .accessibilityAddTraits(.isHeader)
        .padding(.horizontal, 16).frame(minHeight: 40)
      VStack(spacing: 0, content: content)
        .background(Color.card, in: RoundedRectangle(cornerRadius: 26))
      if let foot {
        Text(ux(foot)).font(.footnote).foregroundStyle(.secondary)
          .lineSpacing(0.5).fixedSize(horizontal: false, vertical: true)
          .padding(.horizontal, 16).padding(.top, 8).padding(.bottom, 6)
      }
    }
  }

  private func row(_ destination: Destination, _ icon: String, _ color: Color, detail: String = "") -> some View {
    Button { path.append(destination) } label: {
      HStack(spacing: 12) {
        TileIcon(icon: icon, color: color)
        Text(destination.title)
        Spacer(minLength: 0)
        if !detail.isEmpty { Text(detail).foregroundStyle(.secondary).lineLimit(1) }
        Image(systemName: "chevron.right").font(.system(size: 13, weight: .semibold)).foregroundStyle(.tertiary)
      }.settingsRow().contentShape(Rectangle())
    }.buttonStyle(.plain).accessibilityIdentifier(destination.rawValue)
  }

  private func syncToggle(_ key: String, _ icon: String, _ color: Color, _ id: String, _ enabled: Binding<Bool>)
    -> some View {
    HStack(spacing: 12) {
      TileIcon(icon: icon, color: color)
      Toggle(isOn: enabled) {
        VStack(alignment: .leading, spacing: 2) {
          Text(ux("settings.hub.clipboardSync." + key + ".title"))
          Text(ux("settings.hub.clipboardSync." + key + ".descP2p")).font(.footnote)
            .foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
      }.accessibilityIdentifier(id)
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .background(PixelAnchor(.toggle, id, value: enabled.wrappedValue))
#endif
    }.padding(.vertical, 15).settingsRow()
  }

  @ViewBuilder private func page(_ item: Destination) -> some View {
    switch item {
    case .account: CloudPage()
    case .sync: SyncPreferences()
    case .clipboard: ClipboardAccess()
    case .history: HistoryPreferences()
    case .externalAccess: ExternalAccess()
    case .keyboard, .share, .shortcuts, .diagnostics, .privacy, .developer, .about:
      supportingPage(item)
    case .storage: StoragePage()
    case .network: NetworkPage()
    }
  }

  @ViewBuilder private func supportingPage(_ item: Destination) -> some View {
    switch item {
    case .keyboard: KeyboardPage()
    case .shortcuts: ShortcutsPage()
    case .share: ShareGuide()
    case .diagnostics: DiagnosticPreferences()
    case .privacy:
      Form {
        Section {
          Toggle(isOn: Binding(get: { state.telemetry }, set: { value in
            state.perform { try await state.host.setTelemetry(value) }
          })) {
            VStack(alignment: .leading, spacing: 2) {
              Text(ux("settings.analytics.consentTitle"))
              Text(ux("settings.analytics.consentDescription")).font(.footnote).foregroundStyle(.secondary)
            }
          }.accessibilityIdentifier("privacy-telemetry")
        } footer: { Text(ux("settings.analytics.footer")) }
      }
    case .about: AboutPage()
    case .developer:
      Form {
        TransportPolicySection()
        SmoothnessSection()
        LabeledContent("iOS", value: UIDevice.current.systemVersion)
        LabeledContent(
          ux("settings.about.version"),
          value: Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "")
        NavigationLink(ux("settings.category.diagnostics"), value: Destination.diagnostics)
      }
    default: EmptyView()
    }
  }
}

private extension View {
  func settingsRow() -> some View {
    padding(.horizontal, 16).frame(maxWidth: .infinity, minHeight: 58, alignment: .leading)
  }
}

private struct DiagnosticPreferences: View {
  @EnvironmentObject private var state: AppState
  private enum Capture {
    case loading, ready(until: Date?), failed
  }
  @State private var capture = Capture.loading
  @State private var busy = false
  @State private var exporting = false
  @State private var sharingReport = false
  @State private var retry = 0

  var body: some View {
    Form {
      Section {
        Toggle(ux("settings.mobileDiagnostics.telemetry"), isOn: Binding(get: { state.telemetry }, set: { value in
          state.perform { try await state.host.setTelemetry(value) }
        })).accessibilityIdentifier("diagnostics-telemetry")
      } footer: { Text(ux("settings.analytics.footer")) }
      Section {
        TimelineView(.periodic(from: .now, by: 30)) { time in
          switch capture {
          case .loading:
            ProgressView()
              .accessibilityLabel(ux("settingsIos.diagnostics.capture.title"))
              .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.status, "capture-loading"))
#endif
          case .failed:
            Button("Try again") { capture = .loading; retry += 1 }
          case .ready(let until):
            captureButton(seconds: (until ?? .distantPast).timeIntervalSince(time.date))
          }
        }
      } header: { Text(ux("settingsIos.diagnostics.capture.title")) }
        footer: { Text(ux("settingsIos.diagnostics.capture.description")) }
      Section {
        Button { sharingReport = true } label: {
          Label(ux("settingsIos.supportReports.entry"), systemImage: "doc.text")
        }
        .foregroundStyle(.primary)
        .disabled(exporting)
        .accessibilityIdentifier("diagnostics-report")
      } footer: { Text(ux("settingsIos.supportReports.entryDescription")) }
      Section {
        Button {
          guard !exporting else { return }
          exporting = true
          Task {
            defer { exporting = false }
            do { try await state.host.exportDiagnostics() } catch { state.report(error) }
          }
        } label: {
          HStack(spacing: 12) {
            Image(systemName: "square.and.arrow.up").font(.title2)
            VStack(alignment: .leading, spacing: 2) {
              Text(ux(exporting ? "settings.mobileDiagnostics.preparing" : "settings.mobileDiagnostics.export"))
              Text(ux("settings.live.sessionLogsSummary")).font(.footnote).foregroundStyle(.secondary)
            }
          }.padding(.vertical, 4)
        }.disabled(exporting).foregroundStyle(.primary).accessibilityIdentifier("diagnostics-export")
      } header: { Text(ux("settingsAbout.log.title")) } footer: { Text(ux("settings.live.sessionLogsFooter")) }
    }
    .sheet(isPresented: $sharingReport) {
      SupportReportSheet(host: state.host)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "support"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .background { if case .ready = capture { PixelAnchor(.status, "capture-ready") } }
    .pixelCommand("support") { sharingReport = $0 }
#endif
    .task(id: state.active ? retry : -1) { if state.active { await load() } }
  }

  private func captureButton(seconds: TimeInterval) -> some View {
    Button { Task { await load(enable: seconds <= 0) } } label: {
      HStack(spacing: 12) {
        Image(systemName: "waveform.path.ecg").font(.title2)
        VStack(alignment: .leading) {
          Text(ux("settingsIos.diagnostics.capture." + (seconds > 0 ? "stop" : "start")))
          if seconds > 0 {
            Text(ux("settingsIos.diagnostics.capture.remaining", ["count": "\(Int(ceil(seconds/60)))"]))
              .font(.footnote).foregroundStyle(.secondary)
          }
        }
      }.frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .background(PixelAnchor(.action, seconds > 0 ? "capture-stop" : "capture-start"))
#endif
    .foregroundStyle(.primary).disabled(busy).accessibilityIdentifier("diagnostics-capture")
  }

  private func load(enable: Bool? = nil) async {
    guard state.active, enable == nil || !busy else { return }
    let generation = state.generation
    if enable != nil { busy = true }
    defer { if enable != nil { busy = false } }
    do {
      let data = try await state.host.withEngine { engine in
        try object(callGoString { err in
            if let enable {
              return engine.setLocalLogLevelOverride(
                enable ? "debug" : "", durationSeconds: enable ? 600 : 0, reset: !enable, error: err)
            }
          return engine.getDiagnosticLogLevelState(err)
        })
      }
      guard !Task.isCancelled else { return }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      if enable == nil {
        let local = data["local"] as? Fields
        let expiry = local?["expires_at_ms"] as? Double ?? 0
        try await PixelScenes.shared.delayDiagnostics(active: local?["source"] as? String == "override"
          && local?["effective_level"] as? String == "debug" && expiry > Date.now.timeIntervalSince1970 * 1000)
      }
#endif
      guard state.active, generation == state.generation, !Task.isCancelled else { return }
      guard let local = data["local"] as? Fields,
            let source = local["source"] as? String, ["config", "override"].contains(source),
            let level = local["effective_level"] as? String else { throw NativeFailure.malformed }
      if source == "override", level == "debug" {
        guard let expiry = local["expires_at_ms"] as? Double else { throw NativeFailure.malformed }
        capture = .ready(until: Date(timeIntervalSince1970: expiry / 1000))
      } else {
        capture = .ready(until: nil)
      }
    } catch {
      guard state.active, generation == state.generation, !Task.isCancelled else { return }
      if case .loading = capture { capture = .failed }
      state.report(error)
    }
  }
}
