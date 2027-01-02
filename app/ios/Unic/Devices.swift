import SwiftUI

struct Peer: Identifiable, Decodable, Equatable {
  let id, trust, fingerprint: String
  let revision: Int64
  let name, reportedName, lanRequestId: String?
  let lanRequestSent, lanRequestRestore: Bool?
  let lanRequestExpiresMs: Int64?
  struct DeviceInfo: Decodable, Equatable { let kind: String? }
  let deviceInfo: DeviceInfo?
  let bindings: [BindingInfo]?
  struct BindingInfo: Decodable, Equatable {
    let id, instanceId, state: String
    let connection: String?
    let revision: Int64
    let syncEnabled: Bool
    let relayRouteReady: Bool?
  }
  var title: String { [name, reportedName].compactMap { $0 }.first { !$0.isEmpty } ?? String(id.prefix(8)) }
  var relayReady: Bool {
    bindings?.contains { $0.state == "authorized" && $0.syncEnabled && $0.relayRouteReady == true } == true
  }
  var hasConnectedBinding: Bool {
    bindings?.contains { $0.state == "authorized" && $0.syncEnabled && $0.connection == "connected" } == true
  }

  func connection(using policy: ConnectionPolicy?) -> DeviceConnection {
    guard let policy else { return .unknown }
    var status = DeviceConnection.noPath
    for binding in bindings ?? [] where binding.state == "authorized" {
      status.include(enabled: binding.syncEnabled && policy.allows(binding.instanceId), connection: binding.connection)
    }
    return status
  }
}

extension DeviceConnection {
  fileprivate var indicatorColor: Color {
    switch self {
    case .online: .green
    case .connecting: .blue
    default: .secondary
    }
  }

  fileprivate var shortTitle: String {
    switch self {
    case .connecting: String(localized: "Connecting")
    case .noPath: String(localized: "No connection")
    case .unknown: String(localized: "Unknown")
    default: title
    }
  }

  var title: String {
    switch self {
    case .online: String(localized: "Online")
    case .offline: String(localized: "Offline")
    case .connecting: pair("connecting")
    case .paused: String(localized: "Paused")
    case .noPath: pair("noBinding")
    case .unknown: ux("settingsSync.space.overview.statusUnavailable")
    }
  }
}

struct Devices: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  @Environment(\.accessibilityReduceMotion) private var reduced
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
  private struct Overview {
    let title: String
    let message: String
    let icon: String
    let color: Color
  }

  private var overview: Overview {
    if !pending.isEmpty {
      return Overview(
        title: pair("overviewPendingTitle"), message: pair("overviewPendingBody", ["count": "\(pending.count)"]),
        icon: "exclamationmark.shield.fill", color: .orange)
    }
    if state.devices.isEmpty {
      return Overview(
        title: pair("overviewEmptyTitle"), message: pair("overviewEmptyBody"),
        icon: "laptopcomputer.and.iphone", color: .blue)
    }
    var counts: [DeviceConnection: Int] = [:]
    for peer in state.devices where peer.trust == "trusted" {
      counts[peer.connection(using: state.connectionPolicy), default: 0] += 1
    }
    let connected = counts[.online, default: 0]
    let statuses: [DeviceConnection] = [.online, .connecting, .paused, .offline, .noPath, .unknown]
    let parts = statuses.compactMap { status -> String? in
      guard let count = counts[status] else { return nil }
      if status == .online || status == .offline {
        return pair(status == .online ? "overviewOnline" : "overviewOffline", ["count": "\(count)"])
      }
      return "\(status.title) \(count)"
    }
    return Overview(
      title: counts[.unknown] != nil && connected == 0 ? DeviceConnection.unknown.title
        : pair(connected > 0 ? "overviewReadyTitle" : "overviewOfflineTitle"),
      message: parts.joined(separator: " · "), icon: connected > 0 ? "checkmark" : "laptopcomputer.and.iphone",
      color: connected > 0 ? .green : .blue)
  }

  var body: some View {
    NavigationStack {
      ZStack(alignment: .top) {
        ScrollView {
          VStack(alignment: .leading, spacing: 0) {
            hero
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.status, "overview"))
#endif
            peers(pending, title: "pending")
            peers(state.devices.filter { $0.trust == "trusted" && $0.lanRequestId == nil }, title: "trusted")
            sectionTitle(pair("thisDevice"))
            Button {
              state.perform { try await state.host.copyLocalText(state.localID) }
            } label: {
              HStack(spacing: 16) {
                DeviceCat(features: .init(fingerprint: nil, id: state.localID))
                  .frame(width: 28, height: 25).frame(width: 36, height: 36).accessibilityIdentifier(
                    "devices-local-avatar")
                VStack(alignment: .leading, spacing: 3) {
                  Text(state.name).font(.body).lineLimit(1)
                  Text(pair("deviceID", ["id": state.localID])).font(.system(.caption, design: .monospaced))
                    .foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 0)
                Image(systemName: "doc.on.doc").font(.system(size: 15)).foregroundStyle(.secondary)
              }.padding(.horizontal, 16).frame(minHeight: 78).background(
                Color.card, in: RoundedRectangle(cornerRadius: 26))
            }.buttonStyle(.plain).accessibilityIdentifier("devices-local-identity")
          }.padding(.horizontal, shell.tabletTabs ? 92 : 16).padding(.top, 23).padding(.bottom, 100)
        }.trackDock(shell).refreshable { state.scheduleRefresh() }
        .safeAreaInset(edge: .top, spacing: 0) {
          RootTitle(tab: .devices) {
            Button {
              state.scheduleRefresh()
              refreshing = true
              Task { try? await Task.sleep(nanoseconds: 600_000_000); refreshing = false }
            } label: {
              Glyph("rotate-cw", 18).rotationEffect(.degrees(refreshing ? 360 : 0))
                .animation(refreshing && !reduced ? .easeInOut(duration: 0.58) : nil, value: refreshing)
                .frame(width: 44, height: 44).contentShape(Circle())
            }.buttonStyle(.plain).floatingGlass().accessibilityLabel(ux("common.action.refresh"))
              .accessibilityIdentifier("devices-refresh")
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.action, "refresh"))
#endif
          }
        }
      }.background(Color.page.ignoresSafeArea()).toolbar(.hidden, for: .navigationBar)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .pixelCommand("pairing") { pairing = $0 }
#endif
        .sheet(isPresented: $pairing, onDismiss: {
          if scanAfterDismiss { scanAfterDismiss = false; scan() }
        }, content: {
          PairMethods(onScan: { scanAfterDismiss = true; pairing = false },
                      onFinish: { pairing = false }, onboarding: false)
            .presentationDragIndicator(.visible)
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, "pairing"))
#endif
        })
        .sheet(item: $review) {
          peer in DeviceReview(peer: peer)
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, "device-review"))
#endif
        }
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .pixelCommand("device-review") { review = $0 ? PixelScenes.peer : nil }
#endif
    }
  }

  @ViewBuilder private func peers(_ items: [Peer], title: String) -> some View {
    if !items.isEmpty {
      sectionTitle(pair(title))
      VStack(spacing: 0) {
        ForEach(items) { peer in
          let needsReview = peer.trust == "pending" || peer.lanRequestId != nil
          let status = peer.connection(using: state.connectionPolicy)
          Button { review = peer } label: {
            HStack(spacing: 12) {
              DeviceCat(features: .init(fingerprint: peer.fingerprint, id: peer.id)).frame(width: 36, height: 36)
                .overlay(alignment: .bottomTrailing) {
                  Circle().fill(needsReview ? Color.orange : status.indicatorColor)
                    .frame(width: 10, height: 10)
                    .padding(2).background(Color.card, in: Circle())
                    .offset(x: 3, y: 3).accessibilityHidden(true)
                }
              VStack(alignment: .leading, spacing: 3) {
                Text(peer.title).lineLimit(typeSize.isAccessibilitySize ? nil : 1)
                  .fixedSize(horizontal: false, vertical: true)
                Text(needsReview ? pair("review") : status.shortTitle)
                  .font(.subheadline).foregroundStyle(.secondary)
                  .fixedSize(horizontal: false, vertical: true)
                  .accessibilityLabel(Text(needsReview ? pair("review") : status.title))
              }.frame(maxWidth: .infinity, alignment: .leading).multilineTextAlignment(.leading)
              Image(systemName: "chevron.right").foregroundStyle(.tertiary)
            }.padding(16).contentShape(Rectangle())
          }.buttonStyle(.plain).accessibilityIdentifier("device-\(peer.id)")
          if peer.id != items.last?.id { Divider().padding(.leading, 64) }
        }
      }.background(Color.card, in: RoundedRectangle(cornerRadius: 26))
    }
  }

  private func sectionTitle(_ text: String) -> some View {
    Text(text).font(.subheadline.weight(.semibold)).foregroundStyle(.secondary)
      .padding(.horizontal, 16).frame(minHeight: 40).padding(.top, 17)
  }

  private var hero: some View {
    let summary = overview
    let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12))
      : AnyLayout(HStackLayout(alignment: .top, spacing: 14))
    return layout {
      Image(systemName: summary.icon).font(.system(size: 20)).foregroundStyle(.white)
        .frame(width: 44, height: 44).background(summary.color, in: Circle())
      VStack(alignment: .leading, spacing: 3) {
        Text(summary.title).font(.body.weight(.semibold))
        Text(summary.message).font(.subheadline).foregroundStyle(.secondary).padding(.trailing, 8)
          .fixedSize(horizontal: false, vertical: true)
        ViewThatFits(in: .horizontal) {
          HStack(spacing: 10) { heroButtons }.fixedSize(horizontal: true, vertical: false)
          VStack(alignment: .leading, spacing: 10) { heroButtons }
        }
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
        .foregroundStyle(Color(uiColor: .systemBackground)).background(Color.ink, in: Capsule()).controlTarget()
    }.buttonStyle(.plain).font(.body.weight(.semibold)).accessibilityIdentifier("devices-join")
    Button(action: scan) {
      HStack(spacing: 5) { Image(systemName: "qrcode.viewfinder").font(.system(size: 14)); Text(pair("scanShort")) }
        .padding(.horizontal, 13).padding(.vertical, 7).frame(minHeight: 34)
        .background(Color(uiColor: .systemFill), in: Capsule()).controlTarget()
    }.buttonStyle(.plain).font(.body.weight(.semibold)).accessibilityIdentifier("devices-scan")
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

struct NearbyDevices: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  private struct Candidate: Decodable {
    let handle, label: String
  }
  private struct Window: Decodable {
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
      let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
        : AnyLayout(HStackLayout(spacing: 8))
      row {
        Text(pair("nearbySectionHeading")).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
        if snapshot?.status == "scanning" { ProgressView().controlSize(.small) }
        Spacer(minLength: 0)
        Button { attempt += 1 } label: {
          HStack(spacing: 5) {
            Text(pair("localLabelChipPrefix")).foregroundStyle(.secondary).font(.caption)
            Text(snapshot?.label ?? "—").font(.system(.footnote, design: .monospaced, weight: .semibold))
              .accessibilityIdentifier("devices-local-temp-label")
            Image(systemName: "arrow.clockwise").font(.system(size: 11))
              .rotationEffect(.degrees(360 * Double(attempt)))
              .animation(reduceMotion ? nil : .easeInOut(duration: 0.5), value: attempt)
              .frame(width: 21, height: 21).background(Color.card, in: Circle())
          }.padding(.leading, 10).padding(.trailing, 4).frame(minHeight: 28)
            .background(.quaternary, in: Capsule()).controlTarget()
        }.buttonStyle(.plain).accessibilityIdentifier("devices-nearby-refresh")
      }.frame(minHeight: 28).padding(.horizontal, 16)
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
              Text(pair("nearbyScanning")).font(.subheadline.weight(.semibold))
              Text(pair("nearbyScanningCompactSub")).foregroundStyle(.secondary).font(.footnote)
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
          .font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 16)
      }
    }
    .sheet(item: $review) {
      peer in DeviceReview(peer: peer)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "nearby-review"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("nearby-review") { review = $0 ? PixelScenes.peer : nil }
#endif
    .task(id: state.active ? attempt : -1) {
      guard state.active else { snapshot = nil; selected = nil; return }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      if PixelScenes.shared.enabled {
        snapshot = Window(window: "fixture", label: "Sample", status: "ready", expiresAtMs: 0,
                          peers: [], peerId: nil)
        return
      }
#endif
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
