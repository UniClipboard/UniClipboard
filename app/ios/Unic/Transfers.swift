import SwiftUI

/// The sheet can close while the Engine still owns the transfer. Keep status
/// keyed by both the history item and the recipient across presentations.
@MainActor
final class Transfers: ObservableObject {
  struct Key: Hashable {
    let history, peer: String
    // Multiple captures may legitimately reuse one history item.
    var capture: String?
  }
  struct Entry: Identifiable, Equatable {
    let id: Key
    let request: String
    let share: Bool
    var status: ShareDelivery
    var operation: String?
    var route = ""
  }
  private var observer: Task<Void, Never>?
  private var pending = false
  @Published private(set) var entries = [Entry]()
  var active: [Entry] { entries.filter { $0.status.active } }

  func status(_ history: String, _ peer: String) -> ShareDelivery? {
    let matches = entries.lazy.filter { $0.id.history == history && $0.id.peer == peer }
    return (matches.first { $0.status.active } ?? matches.first)?.status
  }

  func canRetry(_ entry: Entry) -> Bool {
    let id = entry.id
    guard entry.status.retryable, !id.history.isEmpty, !id.peer.isEmpty else { return false }
    let current = entries.first { $0.id.history == id.history && $0.id.peer == id.peer }
    return current?.request == entry.request && current?.status.retryable == true
      && status(id.history, id.peer)?.active == false
  }

  func retry(_ state: AppState, _ entry: Entry) {
    guard canRetry(entry) else { return }
    start(state, id: entry.id, share: entry.share)
  }

  func start(_ state: AppState, history: String, peer: String, share: Bool) {
    start(state, id: Key(history: history, peer: peer), share: share)
  }

  private func start(_ state: AppState, id: Key, share: Bool) {
    guard status(id.history, id.peer)?.active != true else { return }
    let key = "mobile-resend-\(UUID())"
    entries.removeAll { $0.id == id }
    entries.insert(Entry(id: id, request: key, share: share, status: .preparing), at: 0)
    if entries.count > 40 { trim(&entries) }
    Task {
      guard entries.contains(where: { $0.request == key }) else { return }
      do {
        let item = try await state.host.submit(key, history: id.history, peer: id.peer, share: share)
        if item.syncDisposition == "queued", item.operationId?.isEmpty == false {
          return // The host registered this operation before returning.
        }
        if item.syncDisposition == "no_targets", item.operationId == nil {
          finishSubmission(state, key, .unavailable)
          return
        }
      } catch { /* A lost result is not proof of a failed delivery. */ }
      finishSubmission(state, key, .unconfirmed)
    }
  }

  private func finishSubmission(_ state: AppState, _ key: String, _ status: ShareDelivery) {
    guard let index = entries.firstIndex(where: { $0.request == key && $0.status == .preparing }) else { return }
    entries[index].status = status
    updateActivity(state)
  }

  // Coalesce Engine progress events. Registration, resync and activation
  // also read the current operation, including retained background results.
  func observe(_ state: AppState) {
    pending = true
    guard observer == nil else { return }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    PixelScenes.shared.subscriptions += 1
#endif
    observer = Task {
      defer { if !Task.isCancelled { observer = nil } }
      while pending && state.active && !Task.isCancelled {
        pending = false
        let epoch = state.generation
        guard let snapshots = try? await state.host.sendSnapshots() else { continue }
        guard !Task.isCancelled, epoch == state.generation else { continue }
        apply(snapshots)
        state.host.forgetSends(Set(snapshots.filter(\.ended).map(\.id)))
        if !snapshots.isEmpty { updateActivity(state) }
      }
    }
  }

  private func apply(_ sends: [EngineHost.TrackedSend]) {
    var next = entries
    for send in sends {
      if !send.resend {
        applyCapture(send, to: &next)
        continue
      }
      guard let key = send.submission.requestId,
            let index = next.firstIndex(where: { $0.request == key && $0.status.active }) else { continue }
      let entry = next[index]
      guard entry.id.history == send.submission.historyId, entry.operation == nil || entry.operation == send.id
      else { continue }
      next[index].operation = send.id
      let target = send.operation?.targets?.first { $0.device == entry.id.peer }
      next[index].status = target?.delivery(ended: send.ended) ?? (send.ended ? .unconfirmed : .queued)
      next[index].route = target?.transportRoute ?? ""
    }
    trim(&next)
    if next != entries { entries = next }
  }

  // Observe the targets admitted by the Engine, including automatic clipboard
  // observations that supply an operation ID but no request ID to the host.
  private func applyCapture(_ send: EngineHost.TrackedSend, to rows: inout [Entry]) {
    guard let operation = send.operation else { return }
    let history = operation.historyId ?? send.submission.historyId ?? ""
    for target in operation.targets ?? [] {
      guard let peer = target.device else { continue }
      let id = Key(history: history, peer: peer, capture: operation.id)
      let status = target.delivery(ended: send.ended)
      let row = Entry(id: id, request: operation.requestId, share: false, status: status,
                      operation: operation.id, route: target.transportRoute ?? "")
      if let index = rows.firstIndex(where: { $0.id == id }) {
        // A sibling may still be sending after this target has been retried.
        if rows[index].request == operation.requestId && rows[index].status.active { rows[index] = row }
      } else {
        rows.insert(row, at: 0)
      }
    }
  }

  private func trim(_ rows: inout [Entry]) {
    while rows.count > 40, let index = rows.lastIndex(where: { !$0.status.active }) {
      rows.remove(at: index)
    }
  }

  func reset() {
    observer?.cancel()
    observer = nil
    pending = false
    entries.removeAll()
  }

  private func updateActivity(_ state: AppState) {
    guard state.active else { return }
    let running = active
    guard !running.isEmpty else { state.host.updateActivity(nil); return }
    let routes = Set(running.map(\.route))
    let progress = running.reduce(0.0) { $0 + ($1.status.fraction ?? 0) } / Double(running.count)
    // Do not put clipboard previews, filenames or device identifiers on the lock screen.
    state.host.updateActivity(SendLiveActivityPayload(
      contentTitle: ux("history.receiveQueue.clipboardContent"), contentKind: "text", direction: "send",
      phase: running.allSatisfy { $0.status == .confirming } ? "confirming" : "sending",
      progress: progress, targetSummary: ux("history.transfer.sendingToCount", ["count": "\(running.count)"]),
      targetCount: running.count, succeededCount: 0, failedCount: 0,
      route: routes.contains("") ? "" : routes.count > 1 ? "hybrid" : routes.first ?? "",
      detailText: ux("history.transfer.liveSendDetail"), etaText: nil))
  }
}

private extension SendOperation.Target {
  var device: String? {
    guard targetKind == nil || targetKind == "device", let id = targetId ?? peerId, !id.isEmpty,
          peerId == nil || id == peerId else { return nil }
    return id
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
    case .unconfirmed: return String(localized: "Receipt unconfirmed", bundle: mobileLocalization.bundle)
    case .confirming: return String(localized: "Waiting for receipt", bundle: mobileLocalization.bundle)
    case .declined: return String(localized: "Declined", bundle: mobileLocalization.bundle)
    case .preparing, .queued, .connecting: return ux("history.transfer.targetQueued")
    case .stopped: return ux("history.transferQueue.status.cancelled")
    default: return ux("history.transfer.targetFailed")
    }
  }
}

struct TransferDock: View {
  @EnvironmentObject private var transfers: Transfers
  @Environment(\.accessibilityReduceMotion) private var reduced
  @EnvironmentObject private var shell: AppNavigation
  var body: some View {
    let count = transfers.active.count
    Group {
      if count > 0 {
        Button { shell.showingTransfers = true } label: {
          HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text(ux("history.transfer.sendingToCount", ["count": "\(count)"]))
              .font(.subheadline.weight(.semibold)).multilineTextAlignment(.center)
            Glyph("chevron-right", 16)
          }.padding(.vertical, 8).frame(minHeight: 48).padding(.horizontal, 16).floatingGlass()
        }.buttonStyle(.plain).accessibilityIdentifier("transfer-dock")
          .transition(.move(edge: .bottom).combined(with: .opacity))
      }
    }
    .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.85), value: count)
  }
}

struct ReceivedSheet: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  @EnvironmentObject private var transfers: Transfers
  @Environment(\.dismiss) private var dismiss
  @State private var tab = "All"
  private var tabs: some View {
    Picker(ux("history.transfer.centerTitle"), selection: $tab) {
      ForEach(["All", "Send", "Receive"], id: \.self) { Text(ux("history.transfer.tab" + $0)).tag($0) }
    }
  }

  private func name(_ id: String?) -> String {
    state.devices.first { $0.id == id }?.title ?? ux("home.outbound.unknownDevice")
  }
  var body: some View {
    NavigationStack {
      let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
        : AnyLayout(HStackLayout())
      List {
        if typeSize.isAccessibilitySize {
          tabs.pickerStyle(.menu)
        } else {
          tabs.pickerStyle(.segmented).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
        }
        if tab != "Receive" {
          ForEach(transfers.entries) { item in
            row {
              Image(systemName: "arrow.up.circle.fill").foregroundStyle(.blue)
              VStack(alignment: .leading) {
                Text(name(item.id.peer)).lineLimit(1)
                Text(item.status.title).font(.footnote).foregroundStyle(.secondary)
                if item.status.active { ProgressView(value: item.status.fraction) }
              }
              if !typeSize.isAccessibilitySize { Spacer() }
              if transfers.canRetry(item) {
                Button(ux("history.transfer.retryAction")) {
                  transfers.retry(state, item)
                }
              }
            }
          }
        }
        if tab != "Send" {
          ForEach(state.received, id: \.receiptId) { receipt in
            row {
              Image(systemName: "arrow.down.circle.fill").foregroundStyle(.green)
              Text(ux("history.transfer.fromDevice", ["device": name(receipt.peerId)])).lineLimit(1)
              if !typeSize.isAccessibilitySize { Spacer() }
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
          Button { dismiss() } label: { Glyph("x", 20).controlTarget() }
            .accessibilityLabel("Close")
        }
    }
  }
}
