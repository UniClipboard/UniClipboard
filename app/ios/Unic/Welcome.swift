import SwiftUI

private func guide(_ key: String) -> String { ux("onboarding.guide." + key) }

struct Welcome: View {
  private enum Page { case intro, pair, capabilities, ready, telemetry }
  @EnvironmentObject private var state: AppState
  @Environment(\.accessibilityReduceMotion) private var reduced
  @Environment(\.colorScheme) private var scheme
  @State private var slide = 0
  @State private var page = Page.intro
  @State private var beforeConsent = Page.intro
  @State private var starting = false
  @State private var pasteRequested = false
  @State private var keyboard = false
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
    .sheet(isPresented: $showKeyboard) { NavigationStack { KeyboardPage() } }
    .task(id: state.active) {
      if state.active && page != .intro { refreshKeyboard() }
    }
  }

  private var top: some View {
    ZStack {
      if page == .pair || page == .capabilities {
        HStack(spacing: 6) {
          Circle().frame(width: 6, height: 6).foregroundStyle(Color.ink)
          Text(ux("onboarding.guide.stepBadge", ["current": page == .pair ? "1" : "2", "total": "2",
            "label": guide(page == .pair ? "pair.stepLabel" : "caps.iosStepLabel")]))
            .font(.system(size: 12, weight: .semibold)).monospacedDigit().foregroundStyle(.secondary)
        }.padding(.vertical, 5).padding(.horizontal, 11).background(Color.secondary.opacity(0.105), in: Capsule())
      }
      HStack {
        if page != .intro {
          Button(action: back) {
            Glyph("chevron-left", 20).foregroundStyle(.secondary).frame(width: 34, height: 34).floatingGlass()
          }.buttonStyle(.plain).accessibilityLabel("Back").frame(width: 40, height: 44)
        }
        Spacer()
        if (page == .intro && slide < 2) || page == .pair || page == .capabilities {
          Button(guide("skip")) {
            if page == .intro { consent() } else { page = page == .pair ? .capabilities : .ready }
          }.font(.system(size: 15, weight: .semibold)).foregroundStyle(.secondary)
            .multilineTextAlignment(.leading).padding(.horizontal, 6).frame(
              maxWidth: 72, minHeight: 44, alignment: .trailing
            )
            .accessibilityIdentifier(page == .intro ? "setup-start-clean" :
              page == .pair ? "onboarding-pair-skip-top" : "onboarding-caps-skip")
            .disabled(starting)
        }
      }.padding(.horizontal, 16)
    }.frame(height: 52)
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
            ScrollView(showsIndicators: false) {
              VStack(spacing: 22) {
                if index == 0 { WelcomeArtwork() } else if index == 1 { SyncArtwork() } else { KeyboardArtwork() }
                VStack(spacing: 0) {
                  Text(guide("slides." + ["welcomeTitle", "syncTitle", "iosTitle"][index]))
                    .font(.system(size: 27, weight: .bold)).frame(minHeight: 35).accessibilityAddTraits(.isHeader)
                  if index == 0 {
                    Text(guide("slides.welcomeSlogan")).font(.system(size: 16, weight: .semibold))
                      .foregroundStyle(Color.ink).padding(.top, 6)
                    HStack(spacing: 16) {
                      badge("shield-check", "badgeNoAccount")
                      badge("lock", "badgeE2ee")
                    }.lineLimit(1).minimumScaleFactor(0.84).padding(.horizontal, -16).padding(.top, 18)
                  } else {
                    Text(guide(index == 1 ? "slides.syncBody" : "slides.iosBody"))
                      .font(.system(size: 15)).lineSpacing(4).foregroundStyle(.secondary)
                      .padding(.top, 10).fixedSize(horizontal: false, vertical: true)
                  }
                }.multilineTextAlignment(.center).frame(maxWidth: 340)
              }.padding(.horizontal, 26).padding(.vertical, 16)
                .frame(maxWidth: .infinity, minHeight: space.size.height)
            }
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
          .font(.system(size: 14, weight: .semibold)).frame(height: 44)
          .opacity(slide == 2 ? 1 : 0).disabled(slide != 2).accessibilityHidden(slide != 2)
          .accessibilityIdentifier("onboarding-skip")
      }.welcomeFooter()
    }
  }

  private func badge(_ icon: String, _ text: String) -> some View {
    HStack(spacing: 5) {
      Glyph(icon, 14).foregroundStyle(.green)
      Text(guide("slides." + text)).foregroundStyle(.secondary).font(.system(size: 12, weight: .medium))
    }
  }

  private func changeSlide(_ index: Int) {
    withAnimation(reduced ? nil : .easeInOut(duration: 0.28)) { slide = index }
  }

  private func heading(_ title: String, _ detail: String) -> some View {
    VStack(alignment: .leading, spacing: 5) {
      Text(guide(title)).font(.system(size: 24, weight: .bold)).frame(minHeight: 32)
      Text(guide(detail)).font(.system(size: 14)).foregroundStyle(.secondary).frame(minHeight: 20)
    }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 20).padding(.top, 6)
  }

  private var pair: some View {
    VStack(spacing: 0) {
      heading("pair.title", "pair.subtitle")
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
    keyboard = (UserDefaults.standard.stringArray(forKey: "AppleKeyboards") ?? [])
      .contains((Bundle.main.bundleIdentifier ?? "") + ".Keyboard")
  }

  private var capabilities: some View {
    VStack(spacing: 0) {
      ScrollView {
        heading("caps.iosTitle", "caps.iosSubtitle")
        VStack(spacing: 0) {
          capability("iosPaste", "arrow.right.doc.on.clipboard", .blue,
            pasteRequested ? "iosPasteGuide" : "iosPasteEnable", "paste") {
            if pasteRequested { UIApplication.shared.open(URL(string: UIApplication.openSettingsURLString)!) } else {
              let board = UIPasteboard.general
              if board.hasStrings { _ = board.string } else if board.hasImages { _ = board.image }
              pasteRequested = true
            }
          }
          Divider().padding(.leading, 60)
          capability("iosKeyboard", "keyboard", .purple, keyboard ? "iosKeyboardReady" : "iosKeyboardSetup",
                     "keyboard") { showKeyboard = true }
          Divider().padding(.leading, 60)
          capability("iosShare", "square.and.arrow.up", .green, "iosShareAvailable", "share", action: nil)
        }.background(Color.card, in: RoundedRectangle(cornerRadius: 22)).padding(.horizontal, 18).padding(.top, 8)
      }
      primary(guide("done"), id: "onboarding-caps-done") { page = .ready }.welcomeFooter()
    }.onAppear { refreshKeyboard() }
  }

  private func capability(_ name: String, _ icon: String, _ tint: Color, _ cta: String, _ id: String,
                          action: (() -> Void)?) -> some View {
    HStack(spacing: 12) {
      TileIcon(icon: icon, color: tint, size: 32)
      VStack(alignment: .leading, spacing: 2) {
        Text(guide("caps." + name + "Title")).font(.system(size: 16, weight: .semibold))
        Text(guide("caps." + name + "Sub")).foregroundStyle(.secondary).font(.system(size: 13))
      }
      Spacer(minLength: 0)
      Button(guide("caps." + cta)) { action?() }
        .font(.system(size: 12, weight: .semibold)).padding(.horizontal, 14).frame(minHeight: 30)
        .foregroundStyle(action == nil ? Color.green : id == "paste" ? Color(uiColor: .systemBackground) : .primary)
        .background(
          action == nil ? Color.green.opacity(0.13) : id == "paste" ? Color.ink : Color.secondary.opacity(0.16),
          in: Capsule()
        )
        .disabled(action == nil).accessibilityIdentifier("onboarding-cap-ios-" + id)
    }.padding(.horizontal, 16).frame(minHeight: 68)
  }

  private var ready: some View {
    VStack(spacing: 0) {
      ScrollView {
        Glyph("check", 34).foregroundStyle(.green).frame(width: 68, height: 68)
          .background(Color.green.opacity(0.09), in: Circle()).padding(.top, 28)
        Text(guide("ready.title")).font(.system(size: 23, weight: .bold)).padding(.top, 7)
        Text(guide("ready.subtitle")).foregroundStyle(.secondary).font(.system(size: 15)).padding(.top, 3)
        VStack(spacing: 0) {
          readyRow(
            "deviceSync", "iphone", .secondary,
            state.devices.contains { $0.trust == "trusted" } ? "connected" : "pairLater")
          Divider().padding(.leading, 58)
          readyRow("clipboardAccess", "doc.on.clipboard", .blue, pasteRequested ? "ready" : "notEnabled")
          Divider().padding(.leading, 58)
          readyRow("unicKeyboard", "keyboard", .purple, keyboard ? "enabled" : "notEnabled")
        }.background(Color.card, in: RoundedRectangle(cornerRadius: 22)).padding(.horizontal, 18).padding(.top, 10)
      }
      primary(guide("startUsing"), id: "onboarding-finish") { consent() }.welcomeFooter()
    }
  }

  private func readyRow(_ key: String, _ icon: String, _ color: Color, _ value: String) -> some View {
    HStack(spacing: 12) {
      TileIcon(icon: icon, color: color, size: 32)
      Text(guide("ready." + key)).font(.system(size: 15, weight: .semibold))
      Spacer()
      Text(guide("ready." + value)).font(.system(size: 12, weight: .medium)).foregroundStyle(.secondary)
        .padding(.horizontal, 10).frame(height: 24).background(Color.secondary.opacity(0.105), in: Capsule())
    }.padding(.horizontal, 16).frame(minHeight: 66)
  }

  private var telemetry: some View {
    VStack(spacing: 0) {
      ScrollView(showsIndicators: false) {
        VStack(spacing: 0) {
          Glyph("shield-check", 31).foregroundStyle(.blue).frame(width: 68, height: 68)
            .background(scheme == .dark ? Color(red: 0.059, green: 0.165, blue: 0.231) : .blue.opacity(0.10),
                        in: RoundedRectangle(cornerRadius: 20))
            .overlay(RoundedRectangle(cornerRadius: 20).stroke(Color.blue.opacity(0.2), lineWidth: 0.5)).padding(
              .top, 26)
          Text(guide("telemetry.title")).font(.system(size: 28, weight: .bold)).tracking(-0.4)
            .frame(minHeight: 34).padding(.top, 18)
          Text(guide("telemetry.body")).font(.system(size: 15)).foregroundStyle(.secondary)
            .multilineTextAlignment(.center).lineSpacing(4).frame(maxWidth: 304, minHeight: 44).padding(.top, 8)
          VStack(spacing: 0) {
            privacyRow("shared", "chart-column", .blue)
            Divider().padding(.leading, 66)
            privacyRow("clipboard", "lock", .green)
          }.background(Color(uiColor: .systemBackground), in: RoundedRectangle(cornerRadius: 18))
            .overlay(RoundedRectangle(cornerRadius: 18).stroke(Color.secondary.opacity(0.24), lineWidth: 0.5))
            .padding(.top, 28)
          Link("Privacy policy", destination: privacyURL).font(.system(size: 15, weight: .medium))
            .padding(.top, 18).accessibilityIdentifier("onboarding-privacy-policy")
        }.padding(.horizontal, 20).frame(maxWidth: 460)
      }
      VStack(spacing: 10) {
        Text(guide("telemetry.settingsNote")).foregroundStyle(.secondary).font(.system(size: 12.5))
          .padding(.horizontal, 12).frame(minHeight: 18).multilineTextAlignment(.center)
        primary(guide("telemetry.accept"), id: "onboarding-telemetry-accept") { finish(true) }
        primary(guide("telemetry.decline"), id: "onboarding-telemetry-decline", secondary: true) { finish(false) }
      }.welcomeFooter()
    }
  }

  private func privacyRow(_ key: String, _ icon: String, _ tint: Color) -> some View {
    HStack(spacing: 14) {
      Glyph(icon, 18).foregroundStyle(tint).frame(width: 36, height: 36)
        .background(tint.opacity(0.11), in: RoundedRectangle(cornerRadius: 10))
      VStack(alignment: .leading, spacing: 2) {
        Text(guide("telemetry." + key + "Title")).font(.system(size: 15.5, weight: .semibold)).frame(minHeight: 21)
        Text(guide("telemetry." + key + "Body")).font(.system(size: 13.5)).foregroundStyle(.secondary).frame(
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
    Text(title).font(.system(size: 17, weight: .medium)).frame(maxWidth: .infinity, minHeight: 50)
      .foregroundStyle(secondary ? Color.primary : Color(uiColor: .systemBackground))
      .background(secondary ? Color(uiColor: .systemGray3) : Color.ink, in: Capsule())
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

private struct WelcomeArtwork: View {
  @State private var floating = false
  @Environment(\.accessibilityReduceMotion) private var reduced
  var body: some View {
    ZStack {
      Circle().fill(Color.ink.opacity(0.06)).frame(width: 216)
      Brand(size: 78)
    }
    .frame(maxWidth: 324, minHeight: 248, maxHeight: 248)
    .overlay(alignment: .topLeading) { chip("type", "Text", .blue).padding(.leading, 6).padding(.top, 10) }
    .overlay(alignment: .topTrailing) { chip("link", "Link", .cyan).padding(.trailing, 4).padding(.top, 20) }
    .overlay(alignment: .bottomLeading) { chip("image", "Image", .green).padding(.leading, 10).padding(.bottom, 16) }
    .overlay(alignment: .bottomTrailing) { chip("file", "File", .orange).padding(.trailing, 8).padding(.bottom, 8) }
    .accessibilityHidden(true)
    .onAppear { floating = !reduced }
  }

  private func chip(_ icon: String, _ kind: String, _ color: Color) -> some View {
    let upload = kind == "Text" || kind == "File"
    return HStack(spacing: 8) {
      Glyph(icon, 13).foregroundStyle(color).frame(width: 26, height: 26)
        .background(color.opacity(0.14), in: RoundedRectangle(cornerRadius: 8))
      VStack(alignment: .leading, spacing: 1) {
        Text(kind == "Link" ? "github.com/unic" : guide("slides.card" + kind + "Title"))
          .font(.system(size: 12, weight: .semibold))
        Text(guide("slides.card" + kind + "Kind")).font(.system(size: 10)).foregroundStyle(.secondary)
      }.lineLimit(1)
    }.padding(.horizontal, 11).padding(.vertical, 8)
      .background(Color.card, in: RoundedRectangle(cornerRadius: 14))
      .overlay(RoundedRectangle(cornerRadius: 14).stroke(.secondary.opacity(0.14), lineWidth: 0.5))
      .shadow(color: .black.opacity(0.1), radius: 14, y: 6)
      .offset(y: floating ? (upload ? -6 : 6) : 0)
      .animation(
        reduced ? nil : .easeInOut(duration: upload ? 2.1 : 2.4).repeatForever(autoreverses: true), value: floating)
  }
}

private struct SyncArtwork: View {
  @State private var move = false
  @Environment(\.accessibilityReduceMotion) private var reduced
  var body: some View {
    HStack(spacing: 0) {
      VStack(spacing: 2) {
        VStack(alignment: .leading, spacing: 6) {
          HStack(spacing: 4) {
            ForEach(0..<3, id: \.self) { _ in
              Circle().fill(Color.secondary.opacity(0.11)).frame(width: 5, height: 5)
            }
          }
          Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 86, height: 7)
          Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 58, height: 7)
          Spacer()
          Text("⌘C · git push").font(.system(size: 10, weight: .semibold)).padding(.horizontal, 7)
            .frame(maxWidth: .infinity, minHeight: 22, alignment: .leading).background(
              .quaternary, in: RoundedRectangle(cornerRadius: 8))
        }.padding(10).frame(width: 136, height: 98).background(Color.card, in: RoundedRectangle(cornerRadius: 13))
          .shadow(color: .black.opacity(0.1), radius: 16, y: 8)
        Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 156, height: 6)
      }
      ZStack {
        Rectangle().fill(Color.secondary.opacity(0.11)).frame(height: 1)
        Circle().fill(Color.ink).frame(width: 9).offset(x: reduced ? 0 : move ? 22 : -22)
          .animation(reduced ? nil : .linear(duration: 1.8).repeatForever(autoreverses: false), value: move)
        HStack(spacing: 3) { Glyph("lock", 10); Text("E2EE").font(.system(size: 10, weight: .semibold)) }
          .foregroundStyle(.green).fixedSize().padding(4).background(Color.card, in: Capsule()).offset(y: -21)
      }.frame(maxWidth: .infinity)
      VStack(spacing: 7) {
        Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 30, height: 5)
        Text(guide("slides.syncReceived")).font(.system(size: 10, weight: .semibold)).foregroundStyle(.green)
          .frame(maxWidth: .infinity, minHeight: 25).background(
            .green.opacity(0.12), in: RoundedRectangle(cornerRadius: 9))
        ForEach(0..<2, id: \.self) { _ in
          RoundedRectangle(cornerRadius: 8).fill(Color.secondary.opacity(0.11)).frame(height: 22)
        }
        Spacer()
      }.padding(9).frame(width: 94, height: 156).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
        .shadow(color: .black.opacity(0.12), radius: 16, y: 9)
    }.padding(.horizontal, 8).frame(maxWidth: 324, minHeight: 224)
      .accessibilityHidden(true).onAppear { move = true }
  }
}

private struct KeyboardArtwork: View {
  var body: some View {
    VStack(spacing: 10) {
      HStack {
        Text(guide("slides.iosKeyboardLabel")).font(.system(size: 11.5, weight: .semibold)).foregroundStyle(.secondary)
        Spacer()
        Text(guide("slides.iosKeyboardPill")).font(.system(size: 10, weight: .semibold))
          .foregroundStyle(.green).padding(.horizontal, 8).padding(.vertical, 2).background(
            .green.opacity(0.12), in: Capsule())
      }
      HStack(spacing: 8) {
        VStack(spacing: 5) {
          ForEach(0..<3, id: \.self) { index in
            RoundedRectangle(cornerRadius: 3.5).fill(index == 0 ? Color.ink : .secondary.opacity(0.26)).frame(
              width: 11, height: 11)
          }
        }.frame(width: 26, height: 62).background(Color.card, in: RoundedRectangle(cornerRadius: 9))
        VStack(spacing: 6) {
          HStack {
            Text("482 917").font(.system(size: 12, weight: .bold)).monospacedDigit().foregroundStyle(.purple)
            Spacer()
            Text("MacBook Pro").font(.system(size: 10)).foregroundStyle(.secondary)
          }.padding(.horizontal, 9).frame(height: 28).background(Color.card, in: RoundedRectangle(cornerRadius: 9))
          Text("uniclipboard.app").font(.system(size: 12, weight: .semibold)).padding(.horizontal, 9)
            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading).background(
              Color.card, in: RoundedRectangle(cornerRadius: 9))
        }
      }.padding(9).background(Color.secondary.opacity(0.09), in: RoundedRectangle(cornerRadius: 15))
      HStack(spacing: 9) {
        Brand(size: 26)
        VStack(alignment: .leading, spacing: 1) {
          Text(guide("slides.iosShareTitle")).font(.system(size: 12, weight: .semibold))
          Text(guide("slides.iosShareSub")).font(.system(size: 10)).foregroundStyle(.secondary)
        }
        Spacer()
        Glyph("chevron-right", 15).foregroundStyle(.tertiary)
      }.padding(.horizontal, 10).frame(height: 44).background(
        Color.secondary.opacity(0.09), in: RoundedRectangle(cornerRadius: 14))
    }.lineLimit(1).padding(14).frame(maxWidth: 300).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      .shadow(color: .black.opacity(0.1), radius: 20, y: 10).accessibilityHidden(true)
  }
}
