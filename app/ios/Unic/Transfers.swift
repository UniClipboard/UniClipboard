import SwiftUI

/// The sheet can close while the Engine still owns the transfer. Keep status
/// keyed by both the history item and the recipient across presentations.
@MainActor
final class Transfers: ObservableObject {
  struct Key: Hashable {
    let history, peer: String
  }
  struct Entry: Identifiable {
    let id: Key
    let request: String
    var status: ShareDelivery
    var route = ""
  }
  @Published private(set) var entries = [Entry]()
  var active: [Entry] { entries.filter { $0.status.active } }

  func status(_ history: String, _ peer: String) -> ShareDelivery? {
    entries.first { $0.id == Key(history: history, peer: peer) }?.status
  }

  func start(_ state: AppState, history: String, peer: String, share: Bool) {
    let id = Key(history: history, peer: peer)
    if let status = status(history, peer), status.active { return }
    let key = "mobile-resend-\(UUID())"
    entries.removeAll { $0.id == id }
    entries.insert(Entry(id: id, request: key, status: .preparing), at: 0)
    if entries.count > 40, let index = entries.lastIndex(where: { !$0.status.active }) { entries.remove(at: index) }
    Task {
      do {
        var fields: Fields = ["request_id": key, "history_id": history, "device_ids": [peer]]
        if share { fields["send_intent"] = "share" }
        let item = try decode(Submission.self, await state.host.submit(request(fields)))
        guard item.requestId == key, item.historyId == history, let operationID = item.operationId,
          !operationID.isEmpty
        else {
          change(state, key, item.syncDisposition == "no_targets" ? .unavailable : .unconfirmed)
          return
        }
        change(state, key, .queued)
        try await observe(state, key: key, operationID: operationID, target: id)
        return
      } catch { /* A lost result is not proof of a failed delivery. */ }
      change(state, key, .unconfirmed)
    }
  }

  private func observe(_ state: AppState, key: String, operationID: String, target: Key) async throws {
    let history = target.history
    let peer = target.peer
    for _ in 0..<120 {
      try await Task.sleep(nanoseconds: 500_000_000)
      guard entries.contains(where: { $0.request == key }) else { return }
      guard state.active else { continue }
      let result = try decode(SendOperation.self, await state.host.operation(operationID))
      guard result.matches(operation: operationID, request: key, history: history) else { break }
      if let delivery = result.delivery(for: peer, ended: result.done) {
        let route = result.targets?.first { ($0.targetId ?? $0.peerId) == peer }?.transportRoute
        change(state, key, delivery, route)
        if !delivery.active { return }
      }
      if result.done { break }
    }
    change(state, key, .unconfirmed)
  }

  func reset() { entries.removeAll() }

  private func change(_ state: AppState, _ key: String, _ status: ShareDelivery, _ route: String? = nil) {
    guard let index = entries.firstIndex(where: { $0.request == key }) else { return }
    var entry = entries[index]
    entry.status = status
    if let route { entry.route = route }
    guard entries[index].status != status || entries[index].route != entry.route else { return }
    entries[index] = entry
    let running = active
    guard !running.isEmpty else { state.host.updateActivity(nil); return }
    let routes = Set(running.map(\.route).filter { !$0.isEmpty })
    let progress = running.reduce(0.0) { $0 + ($1.status.fraction ?? 0) } / Double(running.count)
    // Do not put clipboard previews, filenames or device identifiers on the lock screen.
    state.host.updateActivity(SendLiveActivityPayload(
      contentTitle: ux("history.receiveQueue.clipboardContent"), contentKind: "text", direction: "send",
      phase: running.allSatisfy { $0.status == .confirming } ? "confirming" : "sending",
      progress: progress, targetSummary: ux("history.transfer.sendingToCount", ["count": "\(running.count)"]),
      targetCount: running.count, succeededCount: 0, failedCount: 0,
        route: routes.count > 1 ? "hybrid" : routes.first ?? "", detailText: ux("history.transfer.liveSendDetail"),
        etaText: nil))
  }
}

extension ShareDelivery {
  var fraction: Double? {
    switch self {
    case .sending(let value): return value
    case .confirming, .stored, .received: return 1
    default: return nil
    }
  }
  var title: String {
    switch self {
    case .sending(let value):
      if let value { return ux("history.transfer.targetSending", ["percent": String(Int(value * 100))]) }
      return ux("history.transferQueue.status.running")
    case .received: return ux("history.transfer.targetSent")
    case .stored: return ux("history.transfer.targetRelayStored")
    case .unconfirmed: return String(localized: "Receipt unconfirmed")
    case .confirming: return String(localized: "Waiting for receipt")
    case .declined: return String(localized: "Declined")
    case .preparing, .queued, .connecting: return ux("history.transfer.targetQueued")
    case .stopped: return ux("history.transferQueue.status.cancelled")
    default: return ux("history.transfer.targetFailed")
    }
  }
}

struct TransferDock: View {
  @EnvironmentObject private var transfers: Transfers
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var show = false
  var body: some View {
    let count = transfers.active.count
    Group {
      if count > 0 {
        Button { show = true } label: {
          HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text(ux("history.transfer.sendingToCount", ["count": "\(count)"]))
              .font(.system(size: 15, weight: .semibold)).lineLimit(1)
            Glyph("chevron-right", 16)
          }.frame(height: 48).padding(.horizontal, 16).floatingGlass()
        }.buttonStyle(.plain).accessibilityIdentifier("transfer-dock")
          .transition(.move(edge: .bottom).combined(with: .opacity))
      }
    }
    .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.85), value: count)
    .sheet(isPresented: $show) { ReceivedSheet() }
  }
}

struct ReceivedSheet: View {
  @EnvironmentObject private var state: AppState
  @EnvironmentObject private var transfers: Transfers
  @Environment(\.dismiss) private var dismiss
  @State private var tab = "All"
  private func name(_ id: String?) -> String {
    state.devices.first { $0.id == id }?.title ?? ux("home.detail.unknownDevice")
  }
  var body: some View {
    NavigationStack {
      List {
        Picker(ux("history.transfer.centerTitle"), selection: $tab) {
          ForEach(["All", "Send", "Receive"], id: \.self) { Text(ux("history.transfer.tab" + $0)).tag($0) }
        }.pickerStyle(.segmented).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
        if tab != "Receive" {
          ForEach(transfers.entries) { item in
            HStack {
              Image(systemName: "arrow.up.circle.fill").foregroundStyle(.blue)
              VStack(alignment: .leading) {
                Text(name(item.id.peer)).lineLimit(1)
                Text(item.status.title).font(.footnote).foregroundStyle(.secondary)
                if item.status.active { ProgressView(value: item.status.fraction) }
              }
              Spacer()
              if item.status.retryable {
                Button(ux("history.transfer.retryAction")) {
                  transfers.start(state, history: item.id.history, peer: item.id.peer, share: false)
                }
              }
            }
          }
        }
        if tab != "Send" {
          ForEach(state.received, id: \.receiptId) { receipt in
            HStack {
              Image(systemName: "arrow.down.circle.fill").foregroundStyle(.green)
              Text(ux("history.transfer.fromDevice", ["device": name(receipt.peerId)])).lineLimit(1)
              Spacer()
              if receipt.applyState == "applied" {
                Text(ux("history.transfer.copiedAction")).foregroundStyle(.secondary)
              } else {
                Button(ux("history.transfer.copyAction")) {
                  state.perform { try await state.host.applyReceipt(receipt.receiptId, automatic: false) }
                }.disabled(receipt.applyState != "available")
              }
            }
          }
        }
        if (tab == "Receive" || transfers.entries.isEmpty) && (tab == "Send" || state.received.isEmpty) {
          Text(ux("history.transfer.empty" + tab)).foregroundStyle(.secondary)
        }
      }.navigationTitle(ux("history.transfer.centerTitle")).navigationBarTitleDisplayMode(.inline)
        .toolbar {
          Button { dismiss() } label: { Glyph("x", 20).frame(width: 44, height: 44) }
            .accessibilityLabel("Close")
        }
    }
  }
}
