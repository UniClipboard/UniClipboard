import SwiftUI

func guide(_ key: String) -> String { ux("onboarding.guide." + key) }

struct Welcome: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  private enum Page { case intro, pair, capabilities, ready, telemetry }
  @EnvironmentObject private var state: AppState
  @Environment(\.accessibilityReduceMotion) private var reduced
  @Environment(\.colorScheme) private var scheme
  @State private var slide = 0
  @State private var page = Page.intro
  @State private var beforeConsent = Page.intro
  @State private var starting = false
  @State private var pasteRequested = false
  @State private var keyboard: Bool?
  @State private var showKeyboard = false
  @State private var scanner: PairingQRScanner?

  var body: some View {
    VStack(spacing: 0) {
      top
      switch page {
      case .intro: intro
      case .pair: pair
      case .capabilities: capabilities
      case .ready: ready
      case .telemetry: telemetry
      }
    }
    .background((page == .intro ? Color(uiColor: .systemBackground) : Color.page).ignoresSafeArea())
    .animation(reduced ? nil : .easeInOut(duration: 0.2), value: page)
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .background(PixelAnchor(.page, "welcome"))
    .onAppear { if PixelScenes.shared.enabled { page = .capabilities } }
#endif
    .sheet(isPresented: $showKeyboard) {
      NavigationStack { KeyboardPage() }
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "welcome-keyboard"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("welcome-keyboard") { showKeyboard = $0 }
#endif
    .task(id: state.active) {
      if state.active && page != .intro { refreshKeyboard() }
    }
  }

  private var top: some View {
    let steps = page == .pair || page == .capabilities
    return VStack(spacing: 4) {
      HStack(spacing: 6) {
        if page != .intro {
          Button(action: back) {
            Glyph("chevron-left", 20).foregroundStyle(.secondary).frame(width: 34, height: 34).floatingGlass()
              .frame(width: 44, height: 44).contentShape(Rectangle())
          }.buttonStyle(.plain).accessibilityLabel("Back")
        }
        Spacer(minLength: 0)
        if steps && !typeSize.isAccessibilitySize { badge; Spacer(minLength: 0) }
        if (page == .intro && slide < 2) || steps {
          Button {
            if page == .intro { consent() } else { page = page == .pair ? .capabilities : .ready }
          } label: {
            Text(guide("skip")).font(.subheadline.weight(.semibold)).foregroundStyle(.secondary)
              .padding(.horizontal, 6).frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
          }.accessibilityIdentifier(page == .intro ? "setup-start-clean" :
            page == .pair ? "onboarding-pair-skip-top" : "onboarding-caps-skip")
            .disabled(starting)
        }
      }
      if steps && typeSize.isAccessibilitySize { badge }
    }.padding(.horizontal, 16).frame(minHeight: 52)
  }

  private var badge: some View {
    HStack(spacing: 6) {
      Circle().frame(width: 6, height: 6).foregroundStyle(Color.ink)
      Text(ux("onboarding.guide.stepBadge", ["current": page == .pair ? "1" : "2", "total": "2",
        "label": guide(page == .pair ? "pair.stepLabel" : "caps.iosStepLabel")]))
        .font(.caption.weight(.semibold)).monospacedDigit().foregroundStyle(.secondary)
    }.padding(.vertical, 5).padding(.horizontal, 11)
      .background(Color.secondary.opacity(0.105), in: RoundedRectangle(cornerRadius: 16))
  }

  private func back() {
    switch page {
    case .intro: break
    case .pair: page = .intro
    case .capabilities: page = .pair
    case .ready: page = .capabilities
    case .telemetry: page = beforeConsent
    }
  }

  private func consent() {
    beforeConsent = page
    page = .telemetry
  }

  private var intro: some View {
    VStack(spacing: 0) {
      TabView(selection: $slide) {
        ForEach(0..<3, id: \.self) { index in
          GeometryReader { space in
            ScrollView {
              VStack(spacing: 22) {
                if index == 0 { WelcomeArtwork() } else if index == 1 { SyncArtwork() } else { KeyboardArtwork() }
                VStack(spacing: 0) {
                  Text(guide("slides." + ["welcomeTitle", "syncTitle", "iosTitle"][index]))
                    .font(.title.bold()).frame(minHeight: 35).accessibilityAddTraits(.isHeader)
                  if index == 0 {
                    Text(guide("slides.welcomeSlogan")).font(.callout.weight(.semibold))
                      .foregroundStyle(Color.ink).padding(.top, 6)
                    let badges = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 8))
                      : AnyLayout(HStackLayout(spacing: 16))
                    badges {
                      badge("shield-check", "badgeNoAccount")
                      badge("lock", "badgeE2ee")
                    }.fixedSize(horizontal: false, vertical: true).padding(.horizontal, -16).padding(.top, 18)
                  } else {
                    Text(guide(index == 1 ? "slides.syncBody" : "slides.iosBody"))
                      .font(.subheadline).lineSpacing(4).foregroundStyle(.secondary)
                      .padding(.top, 10).fixedSize(horizontal: false, vertical: true)
                  }
                }.multilineTextAlignment(.center).frame(maxWidth: typeSize.isAccessibilitySize ? 560 : 340)
              }.padding(.horizontal, 26).padding(.vertical, 16)
                .frame(maxWidth: .infinity, minHeight: space.size.height)
            }.scrollIndicators(.hidden, axes: .vertical)
          }.tag(index)
        }
      }.tabViewStyle(.page(indexDisplayMode: .never))
      VStack(spacing: 10) {
        HStack(spacing: 7) {
          ForEach(0..<3, id: \.self) { index in
            Capsule().fill(Color.ink.opacity(index == slide ? 1 : 0.24))
              .frame(width: index == slide ? 22 : 7, height: 7)
              .onTapGesture { changeSlide(index) }
          }
        }.padding(.bottom, 6).accessibilityElement(children: .ignore)
          .accessibilityAdjustableAction { direction in
            if direction == .increment && slide < 2 { changeSlide(slide + 1) }
            if direction == .decrement && slide > 0 { changeSlide(slide - 1) }
          }
          .accessibilityLabel(ux("onboarding.intro.progress", ["current": "\(slide+1)", "total": "3"]))
        primary(
          guide(slide == 2 ? "startConfig" : "next"), id: slide == 2 ? "onboarding-start-config" : "onboarding-next"
        ) {
          if slide < 2 { changeSlide(slide + 1); return }
          starting = true
          Task {
            defer { starting = false }
            do { try await state.preparePairing(); page = .pair } catch { state.report(error) }
          }
        }.disabled(starting)
        Button(guide("enterHistoryFirst")) { consent() }.foregroundStyle(.secondary)
          .font(.subheadline.weight(.semibold)).frame(minHeight: 44)
          .opacity(slide == 2 ? 1 : 0).disabled(slide != 2).accessibilityHidden(slide != 2)
          .accessibilityIdentifier("onboarding-skip")
      }.welcomeFooter()
    }
  }

  private func badge(_ icon: String, _ text: String) -> some View {
    HStack(spacing: 5) {
      Glyph(icon, 14).foregroundStyle(.green)
      Text(guide("slides." + text)).foregroundStyle(.secondary).font(.caption.weight(.medium))
    }
  }

  private func changeSlide(_ index: Int) {
    withAnimation(reduced ? nil : .easeInOut(duration: 0.28)) { slide = index }
  }

  private func heading(_ title: String, _ detail: String) -> some View {
    VStack(alignment: .leading, spacing: 5) {
      Text(guide(title)).font(.title2.bold()).frame(minHeight: 32)
      Text(guide(detail)).font(.subheadline).foregroundStyle(.secondary).frame(minHeight: 20)
    }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 20).padding(.top, 6)
  }

  private var pair: some View {
    VStack(spacing: 0) {
      if !typeSize.isAccessibilitySize { heading("pair.title", "pair.subtitle") }
      PairMethods(onScan: {
        guard scanner == nil else { return }
        let reader = PairingQRScanner(cancelLabel: ux("common.action.cancel"), hint: ux("settingsSync.lan.qr.hint"),
          onResult: { if let value = $0 { state.perform { try await state.join(value) } } },
          onError: { _, _ in state.report(NativeFailure.camera) }, onFinish: { scanner = nil })
        scanner = reader
        reader.start()
      }, onFinish: { page = .capabilities }, onboarding: true)
    }
  }

  private func refreshKeyboard() {
    keyboard = KeyboardBridge.added
  }
}

extension Welcome {
  private var capabilities: some View {
    VStack(spacing: 0) {
      ScrollView {
        heading("caps.iosTitle", "caps.iosSubtitle")
        VStack(spacing: 0) {
          capability("iosPaste", ("arrow.right.doc.on.clipboard", .blue),
            pasteRequested ? "iosPasteGuide" : "iosPasteEnable", "paste") {
            if pasteRequested { UIApplication.shared.open(URL(string: UIApplication.openSettingsURLString)!) } else {
              let board = UIPasteboard.general
              if board.hasStrings { _ = board.string } else if board.hasImages { _ = board.image }
              pasteRequested = true
            }
          }
          Divider().padding(.leading, 60)
          capability("iosKeyboard", ("keyboard", .purple), "iosKeyboardSetup",
                     "keyboard") { showKeyboard = true }
          Divider().padding(.leading, 60)
          capability("iosShare", ("square.and.arrow.up", .green), "iosShareAvailable", "share", action: nil)
        }.background(Color.card, in: RoundedRectangle(cornerRadius: 22)).padding(.horizontal, 18).padding(.top, 8)
      }
      primary(guide("done"), id: "onboarding-caps-done") { page = .ready }.welcomeFooter()
    }.onAppear { refreshKeyboard() }
  }

  private func capability(
    _ name: String, _ symbol: (icon: String, tint: Color), _ cta: String, _ id: String, action: (() -> Void)?
  ) -> some View {
    let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
      : AnyLayout(HStackLayout(spacing: 12))
    return row {
      TileIcon(icon: symbol.icon, color: symbol.tint, size: 32)
      VStack(alignment: .leading, spacing: 2) {
        Text(guide("caps." + name + "Title")).font(.callout.weight(.semibold))
        Text(guide("caps." + name + "Sub")).foregroundStyle(.secondary).font(.footnote)
      }
      if !typeSize.isAccessibilitySize { Spacer(minLength: 0) }
      Button(guide("caps." + cta)) { action?() }
        .font(.caption.weight(.semibold)).padding(.horizontal, 14).frame(minHeight: 30)
        .foregroundStyle(action == nil ? Color.green : id == "paste" ? Color(uiColor: .systemBackground) : .primary)
        .background(
          action == nil ? Color.green.opacity(0.13) : id == "paste" ? Color.ink : Color.secondary.opacity(0.16),
          in: Capsule()
        )
        .frame(minHeight: 44).disabled(action == nil).accessibilityIdentifier("onboarding-cap-ios-" + id)
    }.padding(.horizontal, 16).padding(.vertical, 6).frame(maxWidth: .infinity, minHeight: 68, alignment: .leading)
  }

  private var ready: some View {
    VStack(spacing: 0) {
      ScrollView {
        Glyph("check", 34).foregroundStyle(.green).frame(width: 68, height: 68)
          .background(Color.green.opacity(0.09), in: Circle()).padding(.top, 28)
        Text(guide("ready.title")).font(.title2.bold()).padding(.top, 7)
        Text(guide("ready.subtitle")).foregroundStyle(.secondary).font(.subheadline).padding(.top, 3)
        VStack(spacing: 0) {
          readyRow(
            "deviceSync", "iphone", .secondary,
            guide(state.devices.contains { $0.trust == "trusted" } ? "ready.connected" : "ready.pairLater"))
          Divider().padding(.leading, 58)
          readyRow("clipboardAccess", "doc.on.clipboard", .blue,
                   guide(pasteRequested ? "ready.ready" : "ready.notEnabled"))
          Divider().padding(.leading, 58)
          let status = keyboard.map { $0 ? "almostThere.title" : "status.notAdded" } ?? "status.undetectable"
          readyRow("unicKeyboard", "keyboard", .purple, ux("settingsIos.keyboard." + status))
        }.background(Color.card, in: RoundedRectangle(cornerRadius: 22)).padding(.horizontal, 18).padding(.top, 10)
      }
      primary(guide("startUsing"), id: "onboarding-finish") { consent() }.welcomeFooter()
    }
  }

  private func readyRow(_ key: String, _ icon: String, _ color: Color, _ value: String) -> some View {
    let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
      : AnyLayout(HStackLayout(spacing: 12))
    return row {
      TileIcon(icon: icon, color: color, size: 32)
      Text(guide("ready." + key)).font(.subheadline.weight(.semibold))
      if !typeSize.isAccessibilitySize { Spacer() }
      Text(value).font(.caption.weight(.medium)).foregroundStyle(.secondary)
        .padding(.horizontal, 10).frame(minHeight: 24).background(Color.secondary.opacity(0.105), in: Capsule())
    }.padding(.horizontal, 16).padding(.vertical, 6).frame(maxWidth: .infinity, minHeight: 66, alignment: .leading)
      .accessibilityElement(children: .combine)
  }

  private var telemetry: some View {
    VStack(spacing: 0) {
      ScrollView {
        VStack(spacing: 0) {
          Glyph("shield-check", 31).foregroundStyle(.blue).frame(width: 68, height: 68)
            .background(scheme == .dark ? Color(red: 0.059, green: 0.165, blue: 0.231) : .blue.opacity(0.10),
                        in: RoundedRectangle(cornerRadius: 20))
            .overlay(RoundedRectangle(cornerRadius: 20).stroke(Color.blue.opacity(0.2), lineWidth: 0.5)).padding(
              .top, 26)
          Text(guide("telemetry.title")).font(.title.bold()).tracking(-0.4)
            .frame(minHeight: 34).padding(.top, 18)
          Text(guide("telemetry.body")).font(.subheadline).foregroundStyle(.secondary)
            .multilineTextAlignment(.center).lineSpacing(4)
            .frame(maxWidth: typeSize.isAccessibilitySize ? 460 : 304, minHeight: 44).padding(.top, 8)
          VStack(spacing: 0) {
            privacyRow("shared", "chart-column", .blue)
            Divider().padding(.leading, 66)
            privacyRow("clipboard", "lock", .green)
          }.background(Color(uiColor: .systemBackground), in: RoundedRectangle(cornerRadius: 18))
            .overlay(RoundedRectangle(cornerRadius: 18).stroke(Color.secondary.opacity(0.24), lineWidth: 0.5))
            .padding(.top, 28)
          Link("Privacy policy", destination: privacyURL).font(.subheadline.weight(.medium))
            .padding(.top, 18).accessibilityIdentifier("onboarding-privacy-policy")
          if typeSize.isAccessibilitySize { consentNote.padding(.top, 12) }
        }.padding(.horizontal, 20).frame(maxWidth: 460)
      }.scrollIndicators(.hidden, axes: .vertical)
      VStack(spacing: 10) {
        if !typeSize.isAccessibilitySize { consentNote }
        primary(guide("telemetry.accept"), id: "onboarding-telemetry-accept") { finish(true) }
        primary(guide("telemetry.decline"), id: "onboarding-telemetry-decline", secondary: true) { finish(false) }
      }.welcomeFooter()
    }
  }

  private var consentNote: some View {
    Text(guide("telemetry.settingsNote")).foregroundStyle(.secondary).font(.caption)
      .padding(.horizontal, 12).frame(minHeight: 18).multilineTextAlignment(.center)
  }

  private func privacyRow(_ key: String, _ icon: String, _ tint: Color) -> some View {
    HStack(spacing: 14) {
      Glyph(icon, 18).foregroundStyle(tint).frame(width: 36, height: 36)
        .background(tint.opacity(0.11), in: RoundedRectangle(cornerRadius: 10))
      VStack(alignment: .leading, spacing: 2) {
        Text(guide("telemetry." + key + "Title")).font(.callout.weight(.semibold)).frame(minHeight: 21)
        Text(guide("telemetry." + key + "Body")).font(.footnote).foregroundStyle(.secondary).frame(
          minHeight: 19)
      }
      Spacer(minLength: 0)
    }.padding(16)
  }

  private func finish(_ enabled: Bool) {
    Task { await state.boot(consent: enabled) }
  }
}

func primary(_ title: String, id: String, secondary: Bool = false, action: @escaping () -> Void) -> some View {
  Button(action: action) {
    Text(title).font(.body.weight(.medium)).multilineTextAlignment(.center)
      .fixedSize(horizontal: false, vertical: true).padding(.horizontal, 14).padding(.vertical, 8)
      .frame(maxWidth: .infinity, minHeight: 50)
      .foregroundStyle(secondary ? Color.primary : Color(uiColor: .systemBackground))
      .background(secondary ? Color(uiColor: .systemGray3) : Color.ink, in: RoundedRectangle(cornerRadius: 25))
  }.buttonStyle(.plain).accessibilityIdentifier(id)
}

extension View {
  func welcomeFooter() -> some View {
    padding(.horizontal, 20).padding(.top, 10).padding(.bottom, 12).frame(maxWidth: 480)
  }
}

struct Brand: View {
  let size: CGFloat
  var body: some View {
    Glyph("brand", size).clipShape(RoundedRectangle(cornerRadius: size * 0.28))
  }
}
