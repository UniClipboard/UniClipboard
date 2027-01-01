import SwiftUI

struct PairMethods: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  let onScan: () -> Void
  let onFinish: () -> Void
  let onboarding: Bool
  private enum Mode { case nearby, enter, show }
  @EnvironmentObject private var state: AppState
  @State private var mode = Mode.nearby
  @State private var code = ""
  @State private var ticket = false
  @Environment(\.scenePhase) private var scene
  @State private var issued: Code?
  private struct Ticket: Decodable { let ticket, qrPng: String; let expiresAtMs: Int64 }
  @State private var offline: Ticket?
  @State private var busy = false
  @State private var failed = false
  @FocusState private var focused: Bool
  private struct Code: Decodable { let code: String; let expiresAtMs: Int64 }

  var body: some View {
    VStack(spacing: 0) {
      if !onboarding || mode != .nearby {
        ZStack {
          Text(pair(mode == .nearby ? "addDeviceTitle" : mode == .enter ? "enterCodeTab" : "myCodeTab"))
            .font(.body.weight(.semibold)).multilineTextAlignment(.center)
            .padding(.horizontal, 68).accessibilityAddTraits(.isHeader)
          HStack {
            if mode != .nearby {
              Button {
                reset()
              } label: {
                Glyph("chevron-left", 18).foregroundStyle(.secondary).frame(width: 34, height: 34)
                  .floatingGlass().controlTarget()
              }
              .buttonStyle(.plain).accessibilityIdentifier("devices-pairing-back")
              .accessibilityLabel("Back")
            }
            Spacer()
            Button(action: onFinish) {
              Glyph("x", 19).foregroundStyle(.secondary).frame(width: 34, height: 34)
                .floatingGlass().controlTarget()
            }
              .buttonStyle(.plain).accessibilityIdentifier("devices-pairing-close")
              .accessibilityLabel("Close")
          }.padding(.horizontal, 16)
        }.frame(minHeight: 64).padding(.top, 7)
      }
      ScrollView {
        VStack(alignment: .leading, spacing: 0) {
          switch mode {
          case .nearby:
            if onboarding && typeSize.isAccessibilitySize {
              Text(guide("pair.title")).font(.title2.bold()).accessibilityAddTraits(.isHeader)
              Text(guide("pair.subtitle")).font(.subheadline).foregroundStyle(.secondary)
            }
            Text(pair("chooseMethodHeading")).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
              .padding(.horizontal, onboarding ? 4 : 16).frame(minHeight: 35)
            VStack(spacing: 0) {
              row("scanQrRowTitle", "scanQrRowSub", ("qrcode.viewfinder", .blue), "scan", onScan)
              Divider().padding(.leading, 56)
              row("enterCodeRowTitle", "enterCodeRowSub", ("number", .indigo), "enter") { mode = .enter }
              Divider().padding(.leading, 56)
              row("showMyCodeRow", "showMyCodeRowSub", ("qrcode", .green), "show") { mode = .show; issueCode() }
            }.background(Color.card, in: RoundedRectangle(cornerRadius: 24))
            NearbyDevices().padding(.top, onboarding ? 19 : 29)
          case .enter:
            Text(pair("enterCodeHelp")).font(.footnote).foregroundStyle(.secondary)
              .padding(.horizontal, 16).padding(.vertical, 10)
            VStack(alignment: .leading, spacing: 0) {
              TextField(ticket ? ux("onboarding.guide.pair.ticketPlaceholder") : pair("inputHint"), text: $code)
                .textInputAutocapitalization(.never).autocorrectionDisabled()
                .submitLabel(.join).focused($focused)
                .onSubmit(submit)
                .onValueChange(of: code) { value in if value.hasPrefix("unic-pair:") { ticket = true } }
                .font(ticket ? .system(.subheadline, design: .monospaced)
                  : .system(.title3, design: .monospaced, weight: .semibold))
                .frame(minHeight: 56)
                .accessibilityIdentifier("devices-join-input").privacySensitive()
                .onAppear { focused = true }
              Divider()
              Button {
                ticket.toggle()
                code = ""
                focused = true
              } label: {
                Text(ticket ? pair("switchToCode") : pair("pasteTicket"))
                  .font(.subheadline.weight(.semibold)).frame(minHeight: 52).controlTarget()
              }.accessibilityIdentifier("devices-join-ticket-mode")
            }.padding(.horizontal, 16).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
            Text(pair("tempLabelFootnote")).font(.footnote).foregroundStyle(.secondary)
              .padding(.horizontal, 16).padding(.vertical, 10)
          case .show: codePanel
          }
          if mode == .enter && typeSize.isAccessibilitySize { joinActions }
          if failed { Text("Couldn’t pair. Check the code and try again.").foregroundStyle(.red).padding() }
        }.padding(.horizontal, onboarding ? 18 : 16).padding(.top, onboarding ? 4 : 1)
      }.scrollDismissesKeyboard(.interactively)
      if mode == .enter {
        if !typeSize.isAccessibilitySize { joinActions }
      } else if onboarding {
        primary(ux("onboarding.guide.pair.later"), id: "onboarding-pair-later", secondary: true, action: onFinish)
          .welcomeFooter()
      }
    }.disabled(busy).interactiveDismissDisabled(busy).background(Color.page.ignoresSafeArea())
      .onDisappear { cancelCode() }
  }

  private var joinActions: some View {
    VStack(spacing: 10) {
      primary(pair("connect"), id: "devices-join-submit", action: submit)
        .opacity(canJoin ? 1 : 0.15).disabled(!canJoin)
      primary(pair("switchToScanFull"), id: "devices-switch-scan", secondary: true, action: onScan)
    }.welcomeFooter()
  }

  private func row(
    _ title: String, _ sub: String, _ symbol: (icon: String, tint: Color), _ key: String,
    _ action: @escaping () -> Void
  ) -> some View {
    Button(action: action) {
      HStack(spacing: onboarding ? 11 : 12) {
        TileIcon(icon: onboarding && key == "show" ? "iphone" : symbol.icon,
                 color: symbol.tint, size: onboarding ? 32 : 28)
        VStack(alignment: .leading, spacing: 3) {
          Text(onboarding && key == "show" ? ux("onboarding.guide.pair.myCodeRowTitle") : pair(title)).font(
            onboarding ? .callout.weight(.semibold) : .body)
          Text(onboarding && key == "show" ? ux("onboarding.guide.pair.myCodeRowSub") : pair(sub)).font(
            .footnote
          ).foregroundStyle(.secondary)
        }
        Spacer(minLength: 0)
        Image(systemName: "chevron.right").font(.system(size: 13, weight: .semibold)).foregroundStyle(.tertiary)
      }.padding(.horizontal, onboarding ? 14 : 16).padding(.vertical, 8)
        .frame(minHeight: onboarding ? 61 : 68).contentShape(Rectangle())
    }.buttonStyle(.plain).accessibilityIdentifier((onboarding ? "onboarding-pair-" : "devices-other-") + key)
  }

  private var canJoin: Bool {
    let digits = code.filter { !$0.isWhitespace && $0 != "-" }
    return (code.hasPrefix("unic-pair:") && code.count > 10) ||
      (digits.count == 6 && digits.allSatisfy { $0.isASCII && $0.isNumber })
  }

  private func submit() {
    guard canJoin, !busy else { return }
    busy = true
    let value = code
    Task {
      defer { busy = false }
      do { try await state.join(value); onFinish() } catch { failed = true }
    }
  }

  private var codePanel: some View {
    VStack(alignment: .leading, spacing: 10) {
      VStack(spacing: 12) {
        Text(pair("myCodeCardLabel")).font(.subheadline).foregroundStyle(.secondary)
        if let issued, scene == .active {
          TimelineView(.periodic(from: .now, by: 1)) { time in
            let seconds = Int((Double(issued.expiresAtMs) / 1000 - time.date.timeIntervalSince1970).rounded(.up))
            if seconds > 0 {
              Text(issued.code).font(.system(.largeTitle, design: .monospaced, weight: .bold)).privacySensitive()
                .accessibilityIdentifier("devices-my-code-value")
              Text(pair("codeExpiresIn", ["time": String(format: "%02d:%02d", seconds/60, seconds%60)]))
                .font(.caption.monospacedDigit()).foregroundStyle(.secondary)
              Button(pair("copyCode")) { copy(issued.code, until: issued.expiresAtMs) }
                .accessibilityIdentifier("devices-copy-code").buttonStyle(.borderedProminent).tint(Color.ink)
            } else { Text("Code expired") }
          }
        } else if busy { ProgressView() }
        Button(pair(issued == nil ? "generateCode" : "regenerateCode"), action: issueCode)
          .accessibilityIdentifier("devices-create-code")
      }.frame(maxWidth: .infinity).padding().background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      Text(pair("myCodeAutoPopupHint")).font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 16)
      Text(pair("offlineSectionTitle")).font(.subheadline.bold()).foregroundStyle(.secondary)
        .padding(.horizontal, 16).padding(.top, 16)
      VStack(spacing: 12) {
        if let offline, scene == .active {
          TimelineView(.periodic(from: .now, by: 1)) { time in
            if time.date.timeIntervalSince1970 * 1000 < Double(offline.expiresAtMs) {
              if let data = Data(base64Encoded: offline.qrPng), let image = UIImage(data: data) {
                Image(uiImage: image).interpolation(.none).resizable().scaledToFit().frame(width: 194, height: 194)
                  .privacySensitive().accessibilityLabel(pair("ticketTitle")).accessibilityIdentifier(
                    "devices-pairing-qr")
              }
              Button(pair("copyTicket")) { copy(offline.ticket, until: offline.expiresAtMs) }
                .accessibilityIdentifier("devices-copy-ticket")
            } else { Text("Code expired") }
          }
          Button(pair("collapseQr")) { self.offline = nil }.accessibilityIdentifier("devices-hide-qr")
        } else {
          Button(pair("showOfflineQR")) {
            busy = true
            Task {
              defer { busy = false }
              do {
                let payload = try await state.host.withEngine { engine in
                  try decode(Ticket.self, callGoString { engine.exportPairingTicket(nil, error: $0) })
                }
                if mode == .show && scene == .active { offline = payload }
              } catch { failed = true }
            }
          }.accessibilityIdentifier("devices-export-ticket")
        }
      }.padding().frame(maxWidth: .infinity).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      Text(pair("offlineSectionHelp")).font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 16)
    }.padding(.top, 12)
  }

  private func copy(_ value: String, until expiration: Int64) {
    state.perform {
      try await state.host.copyLocalText(value, expires: Date(timeIntervalSince1970: Double(expiration) / 1000))
    }
  }

  private func reset() { cancelCode(); mode = .nearby; code = ""; failed = false; ticket = false }
  private func cancelCode() {
    offline = nil
    if issued != nil {
      issued = nil
      state.perform { try await state.host.withEngine { try $0.cancelPairingCode() } }
    }
  }
  private func issueCode() {
    guard !busy else { return }
    busy = true
    Task {
      defer { busy = false }
      do {
        issued = try await state.host.withEngine { engine in
          try decode(Code.self, callGoString { engine.createPairingCode(nil, error: $0) })
        }
      } catch { failed = true }
    }
  }
}
