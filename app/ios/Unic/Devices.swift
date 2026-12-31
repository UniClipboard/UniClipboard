import SwiftUI

struct Peer: Identifiable, Decodable {
  let id, trust, fingerprint: String
  let revision: Int64
  let name, reportedName, lanRequestId: String?
  let lanRequestSent, lanRequestRestore: Bool?
  let lanRequestExpiresMs: Int64?
  struct DeviceInfo: Decodable { let kind: String? }
  let deviceInfo: DeviceInfo?
  let bindings: [BindingInfo]?
  struct BindingInfo: Decodable {
    let id, instanceId, state, connection: String
    let revision: Int64
    let syncEnabled: Bool
    let relayRouteReady: Bool?
  }
  var title: String { [name, reportedName].compactMap { $0 }.first { !$0.isEmpty } ?? String(id.prefix(8)) }
  var relayReady: Bool {
    bindings?.contains { $0.state == "authorized" && $0.syncEnabled && $0.relayRouteReady == true } == true
  }
  var online: Bool {
    bindings?.contains { $0.state == "authorized" && $0.syncEnabled && $0.connection == "connected" } == true
  }
}

struct Devices: View {
  @EnvironmentObject private var state: AppState
  @State private var pairing = false
  @State private var review: Peer?
  @State private var scanAfterDismiss = false
  @State private var scanner: PairingQRScanner?

  private func scan() {
    guard scanner == nil, state.active else { return }
    let reader = PairingQRScanner(cancelLabel: String(localized: "Cancel"),
      hint: String(localized: "Place the QR code inside the frame"),
      onResult: { value in
        guard let value, state.active else { return }
        state.perform { try await state.join(value) }
      },
      onError: { _, _ in state.report(NativeFailure.camera) },
      onFinish: { scanner = nil })
    scanner = reader
    reader.start()
  }

  @EnvironmentObject private var shell: AppNavigation
  @State private var refreshing = false

  private var pending: [Peer] { state.devices.filter { $0.trust == "pending" || $0.lanRequestId != nil } }
  private var connected: Int { state.devices.filter { $0.trust == "trusted" && $0.online }.count }
  private var overview: (String, String, String, Color) {
    if !pending.isEmpty {
      return (pair("overviewPendingTitle"), pair("overviewPendingBody", ["count": "\(pending.count)"]),
              "exclamationmark.shield.fill", .orange)
    }
    if state.devices.isEmpty {
      return (pair("overviewEmptyTitle"), pair("overviewEmptyBody"), "laptopcomputer.and.iphone", .blue)
    }
    let offline = state.devices.count - connected
    let parts = [(connected, "overviewOnline"), (offline, "overviewOffline")].compactMap { count, label in
      count > 0 ? pair(label, ["count": "\(count)"]) : nil
    }
    return (pair(connected > 0 ? "overviewReadyTitle" : "overviewOfflineTitle"),
            parts.joined(separator: " · "), connected > 0 ? "checkmark" : "laptopcomputer.and.iphone",
            connected > 0 ? .green : .blue)
  }

  var body: some View {
    NavigationStack {
      ZStack(alignment: .top) {
        ScrollView {
          VStack(alignment: .leading, spacing: 0) {
            hero
            peers(pending, title: "pending")
            peers(state.devices.filter { $0.trust != "pending" && $0.lanRequestId == nil }, title: "trusted")
            sectionTitle(pair("thisDevice"))
            Button {
              state.perform { try await state.host.copyLocalText(state.localID) }
            } label: {
              HStack(spacing: 16) {
                DeviceCat(features: .init(fingerprint: nil, id: state.localID))
                  .frame(width: 28, height: 25).frame(width: 36, height: 36).accessibilityIdentifier(
                    "devices-local-avatar")
                VStack(alignment: .leading, spacing: 3) {
                  Text(state.name).font(.system(size: 17)).lineLimit(1)
                  Text(pair("deviceID", ["id": state.localID])).font(.system(size: 12, design: .monospaced))
                    .foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 0)
                Image(systemName: "doc.on.doc").font(.system(size: 15)).foregroundStyle(.secondary)
              }.padding(.horizontal, 16).frame(minHeight: 78).background(
                Color.card, in: RoundedRectangle(cornerRadius: 26))
            }.buttonStyle(.plain).accessibilityIdentifier("devices-local-identity")
          }.padding(.horizontal, shell.tabletTabs ? 92 : 16).padding(.top, 71).padding(.bottom, 100)
        }.trackDock(shell).refreshable { state.scheduleRefresh() }
        RootTitle(tab: .devices) {
          Button {
            state.scheduleRefresh()
            refreshing = true
            Task { try? await Task.sleep(nanoseconds: 600_000_000); refreshing = false }
          } label: {
            Glyph("rotate-cw", 18).rotationEffect(.degrees(refreshing ? 360 : 0))
              .animation(refreshing ? .easeInOut(duration: 0.58) : nil, value: refreshing)
              .frame(width: 44, height: 44).contentShape(Circle())
          }.buttonStyle(.plain).floatingGlass().accessibilityLabel(ux("common.action.refresh"))
            .accessibilityIdentifier("devices-refresh")
        }
      }.background(Color.page.ignoresSafeArea()).toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $pairing, onDismiss: {
          if scanAfterDismiss { scanAfterDismiss = false; scan() }
        }, content: {
          PairMethods(onScan: { scanAfterDismiss = true; pairing = false },
                      onFinish: { pairing = false }, onboarding: false)
            .presentationDragIndicator(.visible)
        })
        .sheet(item: $review) { peer in DeviceReview(peer: peer) }
    }
  }

  @ViewBuilder private func peers(_ items: [Peer], title: String) -> some View {
    if !items.isEmpty {
      sectionTitle(pair(title))
      VStack(spacing: 0) {
        ForEach(items) { peer in
          Button { review = peer } label: {
            HStack(spacing: 12) {
              DeviceCat(features: .init(fingerprint: peer.fingerprint, id: peer.id)).frame(width: 36, height: 36)
              VStack(alignment: .leading, spacing: 3) {
                Text(peer.title).lineLimit(1)
                Text(
                  peer.trust == "pending" || peer.lanRequestId != nil
                    ? "Review" : peer.online ? "Online" : "Offline"
                )
                  .foregroundStyle(.secondary).font(.subheadline)
              }
              Spacer()
              Image(systemName: "chevron.right").foregroundStyle(.tertiary)
            }.padding(16).contentShape(Rectangle())
          }.buttonStyle(.plain).accessibilityIdentifier("device-\(peer.id)")
          if peer.id != items.last?.id { Divider().padding(.leading, 64) }
        }
      }.background(Color.card, in: RoundedRectangle(cornerRadius: 26))
    }
  }

  private func sectionTitle(_ text: String) -> some View {
    Text(text).font(.system(size: 15, weight: .semibold)).foregroundStyle(.secondary)
      .padding(.horizontal, 16).frame(minHeight: 40).padding(.top, 17)
  }

  private var hero: some View {
    let (title, message, icon, color) = overview
    return HStack(alignment: .top, spacing: 14) {
      Image(systemName: icon).font(.system(size: 20)).foregroundStyle(.white)
        .frame(width: 44, height: 44).background(color, in: Circle())
      VStack(alignment: .leading, spacing: 3) {
        Text(title).font(.system(size: 17, weight: .semibold))
        Text(message).font(.system(size: 14)).foregroundStyle(.secondary).padding(.trailing, 8).lineLimit(2...8)
          .fixedSize(horizontal: false, vertical: true)
        HStack(spacing: 10) { heroButtons }
          .fixedSize(horizontal: false, vertical: true).padding(.top, 11)
      }
      Spacer(minLength: 0)
    }.padding(.horizontal, 16).padding(.vertical, 20)
      .frame(maxWidth: .infinity, alignment: .leading).background(Color.card, in: RoundedRectangle(cornerRadius: 26))
  }

  @ViewBuilder private var heroButtons: some View {
    Button { pairing = true } label: {
      HStack(spacing: 5) { Image(systemName: "plus").font(.system(size: 14)); Text(pair("addDeviceTitle")) }
        .padding(.horizontal, 13).padding(.vertical, 7).frame(minHeight: 34)
        .foregroundStyle(Color(uiColor: .systemBackground)).background(Color.ink, in: Capsule())
    }.buttonStyle(.plain).font(.system(size: 17, weight: .semibold)).accessibilityIdentifier("devices-join")
    Button(action: scan) {
      HStack(spacing: 5) { Image(systemName: "qrcode.viewfinder").font(.system(size: 14)); Text(pair("scanShort")) }
        .padding(.horizontal, 13).padding(.vertical, 7).frame(minHeight: 34)
        .background(Color(uiColor: .systemFill), in: Capsule())
    }.buttonStyle(.plain).font(.system(size: 17, weight: .semibold)).accessibilityIdentifier("devices-scan")
  }
}

func pair(_ key: String, _ values: [String: String] = [:]) -> String {
  ux("settingsSync.pairing." + key, values)
}

struct TileIcon: View {
  let icon: String
  let color: Color
  var size: CGFloat = 28
  var body: some View {
    Image(systemName: icon).font(.system(size: size * 0.54, weight: .medium)).foregroundStyle(.white)
      .frame(width: size, height: size).background(color, in: RoundedRectangle(cornerRadius: size * 0.24))
  }
}

extension AppState {
  func join(_ input: String) async throws {
    let raw = input.trimmingCharacters(in: .whitespacesAndNewlines)
    let digits = raw.filter { !$0.isWhitespace && $0 != "-" }
    let ticket = raw.hasPrefix("unic-pair:") && raw.count > "unic-pair:".count
    guard ticket || (digits.count == 6 && digits.allSatisfy { $0.isASCII && $0.isNumber })
    else { throw NativeFailure.malformed }
    let payload = try request(["request_id": "mobile-join-\(UUID())",
                               ticket ? "ticket" : "code": ticket ? raw : "\(digits.prefix(3))-\(digits.suffix(3))"])
    try await host.withEngine { engine in
      _ = try callGoString { err in
        ticket ? engine.join(byTicket: nil, reqJSON: payload, error: err)
               : engine.join(byCode: nil, reqJSON: payload, error: err)
      }
    }
  }
}

struct PairMethods: View {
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
            .font(.system(size: 17, weight: .semibold))
          HStack {
            if mode != .nearby {
              Button {
                reset()
              } label: {
                Glyph("chevron-left", 18).foregroundStyle(.secondary).frame(width: 34, height: 34)
              }
              .buttonStyle(.plain).floatingGlass().accessibilityIdentifier("devices-pairing-back")
              .accessibilityLabel("Back")
            }
            Spacer()
            Button(action: onFinish) { Glyph("x", 19).foregroundStyle(.secondary).frame(width: 34, height: 34) }
              .buttonStyle(.plain).floatingGlass().accessibilityIdentifier("devices-pairing-close")
              .accessibilityLabel("Close")
          }.padding(.horizontal, 21)
        }.frame(height: 64).padding(.top, 7)
      }
      ScrollView {
        VStack(alignment: .leading, spacing: 0) {
          switch mode {
          case .nearby:
            Text(pair("chooseMethodHeading")).font(.system(size: 13, weight: .semibold)).foregroundStyle(.secondary)
              .padding(.horizontal, onboarding ? 4 : 16).frame(minHeight: 35)
            VStack(spacing: 0) {
              row("scanQrRowTitle", "scanQrRowSub", "qrcode.viewfinder", .blue, "scan", onScan)
              Divider().padding(.leading, 56)
              row("enterCodeRowTitle", "enterCodeRowSub", "number", .indigo, "enter") { mode = .enter }
              Divider().padding(.leading, 56)
              row("showMyCodeRow", "showMyCodeRowSub", "qrcode", .green, "show") { mode = .show; issueCode() }
            }.background(Color.card, in: RoundedRectangle(cornerRadius: 24))
            NearbyDevices().padding(.top, onboarding ? 19 : 29)
          case .enter:
            Text(pair("enterCodeHelp")).font(.system(size: 13)).foregroundStyle(.secondary)
              .padding(.horizontal, 16).padding(.vertical, 10)
            VStack(alignment: .leading, spacing: 0) {
              TextField(ticket ? ux("onboarding.guide.pair.ticketPlaceholder") : pair("inputHint"), text: $code)
                .textInputAutocapitalization(.never).autocorrectionDisabled()
                .submitLabel(.join).focused($focused)
                .onSubmit(submit)
                .onChange(of: code) { value in if value.hasPrefix("unic-pair:") { ticket = true } }
                .font(.system(size: ticket ? 14 : 20, weight: ticket ? .regular : .semibold, design: .monospaced))
                .frame(height: 56)
                .accessibilityIdentifier("devices-join-input").privacySensitive()
                .onAppear { focused = true }
              Divider()
              Button(ticket ? pair("switchToCode") : pair("pasteTicket")) { ticket.toggle(); code = ""; focused = true }
              .frame(height: 52).font(.system(size: 14, weight: .semibold)).accessibilityIdentifier(
                "devices-join-ticket-mode")
            }.padding(.horizontal, 16).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
            Text(pair("tempLabelFootnote")).font(.system(size: 13)).foregroundStyle(.secondary)
              .padding(.horizontal, 16).padding(.vertical, 10)
          case .show: codePanel
          }
          if failed { Text("Couldn’t pair. Check the code and try again.").foregroundStyle(.red).padding() }
        }.padding(.horizontal, onboarding ? 18 : 16).padding(.top, onboarding ? 4 : 1)
      }
      if mode == .enter {
        VStack(spacing: 10) {
          primary(pair("connect"), id: "devices-join-submit", action: submit)
            .opacity(canJoin ? 1 : 0.15).disabled(!canJoin)
          primary(pair("switchToScanFull"), id: "devices-switch-scan", secondary: true, action: onScan)
        }.welcomeFooter()
      } else if onboarding {
        primary(ux("onboarding.guide.pair.later"), id: "onboarding-pair-later", secondary: true, action: onFinish)
          .welcomeFooter()
      }
    }.disabled(busy).interactiveDismissDisabled(busy).background(Color.page.ignoresSafeArea())
      .onDisappear { cancelCode() }
  }

  private func row(_ title: String, _ sub: String, _ icon: String, _ tint: Color, _ key: String,
                   _ action: @escaping () -> Void) -> some View {
    Button(action: action) {
      HStack(spacing: onboarding ? 11 : 12) {
        TileIcon(icon: onboarding && key == "show" ? "iphone" : icon, color: tint, size: onboarding ? 32 : 28)
        VStack(alignment: .leading, spacing: 3) {
          Text(onboarding && key == "show" ? ux("onboarding.guide.pair.myCodeRowTitle") : pair(title)).font(
            .system(size: onboarding ? 16 : 17, weight: onboarding ? .semibold : .regular))
          Text(onboarding && key == "show" ? ux("onboarding.guide.pair.myCodeRowSub") : pair(sub)).font(
            .system(size: 13)
          ).foregroundStyle(.secondary)
        }
        Spacer(minLength: 0)
        Image(systemName: "chevron.right").font(.system(size: 13, weight: .semibold)).foregroundStyle(.tertiary)
      }.padding(.horizontal, onboarding ? 14 : 16).frame(minHeight: onboarding ? 61 : 68).contentShape(Rectangle())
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
              Text(issued.code).font(.system(size: 36, weight: .bold, design: .monospaced)).privacySensitive()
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

private struct DeviceReview: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let peer: Peer
  @State private var remove = false
  @State private var verified = false
  @State private var localOnly = false
  @State private var busy = false

  @State private var name = ""

  private func update(_ binding: Peer.BindingInfo? = nil, enabled: Bool = false) {
    guard !busy, state.active, peer.trust == "trusted",
          let live = state.devices.first(where: { $0.id == peer.id }), live.revision == peer.revision else { return }
    let next = name.trimmingCharacters(in: .whitespacesAndNewlines)
    if let binding {
      guard
        live.bindings?.contains(where: {
          $0.id == binding.id && $0.revision == binding.revision && $0.state == "authorized"
        }) == true
      else { return }
    } else if next.isEmpty || next == peer.title { return }
    busy = true
    Task {
      defer { busy = false; state.scheduleRefresh() }
      do {
        try await state.host.withEngine { engine in
          if let binding {
            let req = try request(["id": binding.id, "expected_revision": binding.revision, "enabled": enabled])
            _ = try callGoString { engine.setBindingSync(req, error: $0) }
          } else {
            let req = try request(["id": peer.id, "expected_revision": peer.revision, "name": next])
            _ = try callGoString { engine.renameDevice(req, error: $0) }
          }
        }
        dismiss()
      } catch { dismiss(); state.report(error) }
    }
  }

  private func decide(_ action: String) {
    let pending = (peer.bindings ?? []).filter { $0.state == "pending" }
    let lan = peer.lanRequestId
    let both = !localOnly && pending.contains { $0.instanceId == "builtin.tailcat" }
    let selected = lan == nil ? pending : (peer.bindings ?? []).filter {
      $0.instanceId == "engine:lan" || (both && $0.instanceId == "builtin.tailcat" && $0.state == "pending")
    }
    let approving = action == "allow"
    guard !busy, state.active,
      state.devices.contains(where: { $0.id == peer.id && $0.revision == peer.revision &&
        $0.lanRequestId == peer.lanRequestId && $0.fingerprint == peer.fingerprint }),
      !approving || (verified && !peer.fingerprint.isEmpty && !selected.isEmpty)
    else { return }
    if approving && lan != nil && selected.count != (both ? 2 : 1) { return }
    busy = true
    let paths: [Fields] = approving ? selected.map { ["id": $0.id, "expected_revision": $0.revision] } : []
    var fields: Fields = ["id": peer.id, "expected_revision": peer.revision, "bindings": paths,
      "expected_fingerprint": peer.trust == "trusted" || !approving ? "" : peer.fingerprint]
    if let lan {
      fields["lan_request_id"] = lan
      fields["lan_action"] = action
    } else if pending.count == 1 && pending.first?.instanceId == "builtin.tailcat" {
      fields["pairing_scope"] = both ? "both" : "lan"
    }
    Task {
      defer { busy = false; state.scheduleRefresh() }
      do {
        let payload = try request(fields)
        try await state.host.withEngine { engine in
          _ = try callGoString { engine.approveDevice(payload, error: $0) }
        }
        dismiss()
      } catch { dismiss(); state.report(error) }
    }
  }

  var body: some View {
    NavigationStack {
      Form {
        Section {
          DeviceCat(features: .init(fingerprint: peer.fingerprint, id: peer.id))
            .frame(width: 76, height: 76).frame(maxWidth: .infinity)
            .accessibilityIdentifier("device-detail-avatar")
          Text(peer.title).font(.headline).frame(maxWidth: .infinity)
        }.listRowSeparator(.hidden)
        if peer.trust == "trusted" && peer.lanRequestId == nil {
          Section(pair("rename")) {
            TextField(pair("rename"), text: $name).accessibilityIdentifier("devices-rename-input")
            Button("Save") { update() }.disabled(
              name == peer.title || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
          }
          Section {
            ForEach((peer.bindings ?? []).filter { $0.state == "authorized" }, id: \.id) { binding in
              Toggle(isOn: Binding(get: { binding.syncEnabled }, set: { update(binding, enabled: $0) })) {
                VStack(alignment: .leading, spacing: 4) {
                  Text(
                    (binding.instanceId == "engine:lan" ? pair("lanPathName") : ux("settings.live.tailcat")) + " · "
                      + pair("autoSyncToggle"))
                  Text(pair(binding.syncEnabled ? "autoSyncOnHint" : "autoSyncOffHint")).font(.footnote)
                    .foregroundStyle(.secondary)
                }
              }
            }
          }
        }
        Section("Fingerprint") {
          Text(peer.fingerprint).font(.footnote.monospaced()).textSelection(.enabled)
        }
        let pending = (peer.bindings ?? []).filter { $0.state == "pending" }
        if peer.lanRequestSent == true {
          Button("Cancel request") { decide("cancel") }
        } else if (!pending.isEmpty || peer.lanRequestId != nil) &&
            !(peer.lanRequestRestore == true && peer.lanRequestExpiresMs == nil) {
          Section("Requested connections") {
            if pending.contains(where: { $0.instanceId == "builtin.tailcat" }) {
              Picker("Access", selection: $localOnly) {
                Text("Local and cross-network").tag(false)
                Text("Local network").tag(true)
              }.onChange(of: localOnly) { _ in verified = false }
            } else { Text("Local network") }
            Toggle("I verified the fingerprint", isOn: $verified)
            Button(pair("approve")) { decide("allow") }
              .disabled(!verified || peer.fingerprint.isEmpty).accessibilityIdentifier("devices-approve-confirm")
            if peer.lanRequestId != nil {
              Button("Decline", role: .destructive) { decide("reject") }
            }
          }
        }
        Button("Remove device", role: .destructive) { remove = true }
          .confirmationDialog("Remove device?", isPresented: $remove) {
            Button("Remove device", role: .destructive) {
              state.perform {
                try await state.host.withEngine { try $0.unpairDevice(peer.id, expectedRevision: peer.revision) }
                dismiss()
              }
            }
          }
      }
      .onAppear { name = peer.title }
      .onChange(of: state.active) { if !$0 { verified = false } }
      .onChange(of: state.devices.first(where: { $0.id == peer.id })?.revision) { _ in
        if !busy { dismiss() }
      }
      .disabled(busy).interactiveDismissDisabled(busy).navigationTitle(peer.title).navigationBarTitleDisplayMode(
        .inline
      )
        .toolbar { Button("Close") { dismiss() } }
    }
  }
}

private struct NearbyDevices: View {
  private struct Window: Decodable {
    struct Candidate: Decodable {
      let handle, label: String
    }
    let window, label, status: String
    let expiresAtMs: Int64
    let peers: [Candidate]
    let peerId: String?
    var selectable: Bool {
      status == "ready" && Set(peers.map(\.label)).count == peers.count &&
        Double(expiresAtMs) > Date.now.timeIntervalSince1970 * 1000
    }
  }
  @EnvironmentObject private var state: AppState
  @State private var snapshot: Window?
  @State private var selected: String?
  @State private var review: Peer?
  @State private var failed = false
  @State private var attempt = 0
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      HStack(spacing: 8) {
        Text(pair("nearbySectionHeading")).font(.system(size: 13, weight: .semibold)).foregroundStyle(.secondary)
        if snapshot?.status == "scanning" { ProgressView().controlSize(.small) }
        Spacer(minLength: 0)
        Button { attempt += 1 } label: {
          HStack(spacing: 5) {
            Text(pair("localLabelChipPrefix")).foregroundStyle(.secondary).font(.system(size: 12))
            Text(snapshot?.label ?? "—").font(.system(size: 13, weight: .semibold, design: .monospaced))
              .accessibilityIdentifier("devices-local-temp-label")
            Image(systemName: "arrow.clockwise").font(.system(size: 11))
              .rotationEffect(.degrees(360 * Double(attempt)))
              .animation(reduceMotion ? nil : .easeInOut(duration: 0.5), value: attempt)
              .frame(width: 21, height: 21).background(Color.card, in: Circle())
          }.padding(.leading, 10).padding(.trailing, 4).frame(height: 28).background(.quaternary, in: Capsule())
        }.buttonStyle(.plain).accessibilityIdentifier("devices-nearby-refresh")
      }.frame(height: 28).padding(.horizontal, 16)
      VStack(alignment: .leading, spacing: 4) {
      if let result = snapshot, !failed {
        if result.status == "review" {
          if let peer = state.devices.first(where: { $0.id == result.peerId }),
             peer.lanRequestId != nil, peer.lanRequestSent != true {
            Button("Review") { review = peer }
          } else { Text("Waiting for approval") }
        } else if result.status == "connected" {
          Label("Connected", systemImage: "checkmark.circle.fill")
        } else if result.status == "connecting" || selected != nil {
          ProgressView("Connecting…")
        } else if result.status == "duplicate" {
          Text("Duplicate labels. Try again.")
        } else if result.peers.isEmpty {
          HStack(spacing: 12) {
              Image(systemName: "antenna.radiowaves.left.and.right").font(.system(size: 15)).frame(
                width: 32, height: 32
              ).background(Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 10))
            VStack(alignment: .leading, spacing: 3) {
              Text(pair("nearbyScanning")).font(.system(size: 15, weight: .semibold))
              Text(pair("nearbyScanningCompactSub")).foregroundStyle(.secondary).font(.system(size: 13))
            }
          }
        } else {
          ForEach(result.peers, id: \.handle) { item in
            Button(item.label) {
              guard result.selectable, snapshot?.window == result.window else { return }
              selected = item.handle
            }.disabled(!result.selectable)
          }
        }
      } else if failed {
        Text("Nearby discovery is unavailable. Check Local Network access.")
        Button("Try again") { attempt += 1 }
      } else { ProgressView() }
      }.frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
        .padding(14).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
      if let result = snapshot, !result.label.isEmpty {
        Text(pair(result.peers.isEmpty ? "nearbyScanningFooter" : "nearbyReadyFooter", ["label": result.label]))
          .font(.system(size: 13)).foregroundStyle(.secondary).padding(.horizontal, 16)
      }
    }
    .sheet(item: $review) { peer in DeviceReview(peer: peer) }
    .task(id: state.active ? attempt : -1) {
      guard state.active else { snapshot = nil; selected = nil; return }
      await browse()
    }
  }

  private func update(_ action: String, window: String? = nil, handle: String? = nil) async throws -> Window {
    var fields: Fields = ["action": action]
    fields["window"] = window
    fields["handle"] = handle
    let payload = try request(fields)
    return try await state.host.withEngine { engine in
      try decode(Window.self, callGoString { engine.nearby(payload, error: $0) })
    }
  }

  private func browse() async {
    failed = false
    snapshot = nil
    selected = nil
    var window: String?
    do {
      var result = try await update("open")
      window = result.window
      while !Task.isCancelled && state.active {
        guard result.window == window, !["denied", "expired", "failed", "closed"].contains(result.status)
        else { throw NativeFailure.malformed }
        if result.status == "review" && snapshot?.status != "review" { state.scheduleRefresh() }
        snapshot = result
        if result.status == "connected" { state.scheduleRefresh(); break }
        try await Task.sleep(nanoseconds: 750_000_000)
        try Task.checkCancellation()
        if let choice = selected, result.selectable, result.peers.contains(where: { $0.handle == choice }) {
          selected = nil
          result = try await update("select", window: window, handle: choice)
        } else {
          selected = nil
          result = try await update("status", window: window)
        }
      }
    } catch { if !Task.isCancelled { failed = true } }
    if let window { _ = try? await update("close", window: window) }
  }
}
