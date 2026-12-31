import SwiftUI

struct SendSheet: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let clip: Clip
  var systemShare = false
  @EnvironmentObject private var transfers: Transfers
  @State private var started = Set<String>()
  @State private var selecting = false
  @State private var selected = Set<String>()
  private var peers: [Peer] { state.devices.filter { $0.trust == "trusted" } }
  private var available: [Peer] { peers.filter { $0.online || $0.relayReady } }
  private var targets: [Peer] { selecting ? peers.filter { selected.contains($0.id) } : available }
  private var blocked: Bool { targets.isEmpty || targets.contains(where: { !canSend($0) }) }
  private var heading: String {
    let counts = ux("share.send.availableSummary", ["available": "\(available.count)", "total": "\(peers.count)"])
    return ux("share.send.devices") + (peers.isEmpty ? "" : " (\(counts))")
  }

  var body: some View {
    VStack(spacing: 0) {
      ZStack {
        Text(selecting ? ux("share.send.selectedCount", ["count": "\(selected.count)"]) : ux("home.detail.sendTo"))
          .font(.system(size: 17, weight: .semibold)).lineLimit(1)
        HStack {
          if !peers.isEmpty {
            Button(ux(selecting ? "share.send.done" : "share.send.multiSelect")) {
              selected.removeAll()
              selecting.toggle()
            }.font(.system(size: 15, weight: .medium)).padding(.horizontal, 16)
              .frame(height: 44).background(Color.card.opacity(0.72), in: Capsule())
              .accessibilityIdentifier("send-toggle-multiselect")
          }
          Spacer()
          Button { dismiss() } label: {
            Glyph("x", 20).frame(width: 44, height: 44).background(Color.card.opacity(0.72), in: Circle())
          }.accessibilityLabel("Close").accessibilityIdentifier("send-close")
        }
      }.padding(.top, 18).padding(.bottom, 16)
      ScrollView {
        VStack(spacing: 0) {
          HStack(spacing: 12) {
            Glyph(clip.displayKind == .text ? "file-text" : clip.displayKind.icon, 22)
              .foregroundStyle(clip.displayKind.tint).frame(width: 42, height: 42)
              .background(clip.displayKind.tint.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 2) {
              Text(clip.title).font(.system(size: 15, weight: .semibold)).lineLimit(1)
              Text(clip.bytes).font(.system(size: 13)).foregroundStyle(.secondary)
            }
            Spacer()
          }.padding(.horizontal, 14).frame(minHeight: 66).background(Color.card, in: RoundedRectangle(cornerRadius: 18))
          HStack(spacing: 8) {
            Text(heading).font(.system(size: 13, weight: .medium))
            Button { state.scheduleRefresh() } label: { Glyph("refresh-cw", 14) }.accessibilityLabel("Refresh")
            Spacer(minLength: 0)
            if !peers.isEmpty {
              Text(ux(selecting ? "share.send.selectHint" : "share.send.tapToSendHint")).font(.caption)
                .foregroundStyle(.tertiary)
            }
          }.foregroundStyle(.secondary).padding(.horizontal, 4).frame(minHeight: 44)
          if peers.isEmpty {
            Text(ux("share.send.noDevices")).foregroundStyle(.secondary).font(.system(size: 15))
              .frame(maxWidth: .infinity, minHeight: 54).background(Color.card, in: RoundedRectangle(cornerRadius: 18))
          } else {
            LazyVGrid(columns: [.init(.flexible(), spacing: 12), .init(.flexible())], spacing: 12) {
              ForEach(peers) { peer in tile(peer) }
            }
          }
        }
      }
      if !peers.isEmpty {
        HStack {
          VStack(alignment: .leading, spacing: 4) {
            Text(
              ux(
                selecting ? "share.send.selectedCount" : "share.send.allAvailableTitle",
                ["count": "\(targets.count)"])
            )
              .font(.system(size: 15, weight: .semibold))
            Text(ux("share.send.allAvailableHint")).font(.footnote).foregroundStyle(.secondary)
          }
          Spacer()
          Button(ux(selecting ? "share.send.sendAll" : "share.send.sendAllAvailable")) {
            for peer in targets { start(peer) }
          }.font(.system(size: 15, weight: .semibold)).padding(.horizontal, 16).frame(minHeight: 38)
            .foregroundStyle(Color(uiColor: .systemBackground)).background(Color.ink, in: Capsule())
            .disabled(blocked).opacity(blocked ? 0.4 : 1).accessibilityIdentifier("send-all-available")
        }.padding(14).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      }
    }
    .padding(.horizontal, 16).padding(.bottom, 8).buttonStyle(.plain)
    .background(Color.page.ignoresSafeArea()).presentationDragIndicator(.visible)
  }

  private func tile(_ peer: Peer) -> some View {
    let color: Color = peer.online ? .green : peer.relayReady ? .blue : .secondary
    let status = ux("share.compose." + (peer.online ? "connected" : peer.relayReady ? "relayReady" : "offline"))
    return Button {
      if selecting {
        if !selected.insert(peer.id).inserted { selected.remove(peer.id) }
      } else { start(peer) }
    } label: {
      VStack(spacing: 8) {
        DeviceCat(features: .init(fingerprint: peer.fingerprint, id: peer.id)).frame(width: 42, height: 42)
          .frame(width: 56, height: 56).background(Color.page, in: Circle()).padding(5)
          .overlay(
            Circle().stroke(selected.contains(peer.id) ? Color.blue : Color.secondary.opacity(0.18), lineWidth: 2)
          )
          .overlay(alignment: .bottomTrailing) {
            Image(systemName: peer.deviceInfo?.kind == "phone" ? "iphone" : "laptopcomputer")
              .font(.system(size: 11)).foregroundStyle(.secondary).frame(width: 18, height: 18).background(
                Color.card, in: Circle())
          }
        Text(peer.title).font(.system(size: 16, weight: .semibold)).lineLimit(1)
        if let current = transfers.status(clip.id, peer.id), current.active || started.contains(peer.id) {
          Text(current.title).font(.system(size: 13))
        } else {
          Text(status).font(.system(size: 13)).foregroundStyle(.secondary)
        }
      }.padding(.horizontal, 8).frame(maxWidth: .infinity, minHeight: 153)
        .background(Color.card, in: RoundedRectangle(cornerRadius: 20))
        .overlay(alignment: .topLeading) { Circle().fill(color).frame(width: 7, height: 7).padding(14) }
        .overlay(alignment: .topTrailing) {
          if selecting {
            Image(systemName: selected.contains(peer.id) ? "checkmark.circle.fill" : "circle").foregroundStyle(
              .blue
            ).padding(12)
          }
        }.contentShape(Rectangle())
    }
    .accessibilityIdentifier("send-device-tile-" + peer.id)
    .disabled(!canSend(peer))
    .simultaneousGesture(LongPressGesture().onEnded { _ in selecting = true; selected.insert(peer.id) })
  }

  private func canSend(_ peer: Peer) -> Bool {
    guard let delivery = transfers.status(clip.id, peer.id) else { return true }
    return !delivery.active && (delivery.retryable || !started.contains(peer.id))
  }
  private func start(_ peer: Peer) {
    guard canSend(peer) else { return }
    started.insert(peer.id)
    transfers.start(state, history: clip.id, peer: peer.id, share: systemShare)
  }
}
