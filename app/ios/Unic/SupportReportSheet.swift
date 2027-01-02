import SwiftUI
import UnicCore

struct SupportReportSheet: View {
  let host: EngineHost

  @Environment(\.dismiss) private var dismiss
  @Environment(\.scenePhase) private var scenePhase
  @State private var session: MobileSupportReports?
  @State private var operation: Operation? = .open
  @State private var page: Page = .reports
  @State private var reports: [Report] = []
  @State private var problem = ""
  @State private var confirmingDeletion = false
  @State private var waiting = false
  @State private var closing = false
  @State private var activeToken: MobileCancelToken?

  private enum Page {
    case reports
    case preview(Preview)
    case receipt(Int)
  }

  private enum Operation: Equatable {
    case open, prepare, upload
    case check(Int), retry(Int), delete(Int), copy(Int)
  }

  private struct Report: Decodable {
    let reportId: String
    let createdAtMs: Double
    let expiresAtMs: Double
    let deleting: Bool
    let canRetry: Bool

    var created: Date { Date(timeIntervalSince1970: createdAtMs / 1000) }
    var expires: Date { Date(timeIntervalSince1970: expiresAtMs / 1000) }
    var title: String {
      if deleting { return SupportReportSheet.copy("deleting") }
      return reportId.isEmpty ? SupportReportSheet.copy("pending") : reportId
    }
  }

  private struct Preview: Decodable {
    let count: Int
    let size: Int
    let partial: Bool
    let problem: String
  }

  private struct ReportState: Decodable {
    let records: [Report]
    let index: Int
    let problem: String
  }

  var body: some View {
    NavigationStack {
      Form {
        switch page {
        case .reports: history
        case .preview(let preview): review(preview)
        case .receipt(let index): receipt(reports[index], index: index)
        }
        if !problem.isEmpty {
          Section {
            Text(Self.copy(problem)).foregroundStyle(.secondary)
              .accessibilityIdentifier("support-report-status")
          }
        }
      }
      .navigationTitle(Self.copy("title"))
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button(ux("common.action.cancel"), action: close)
            .accessibilityIdentifier("support-report-close")
        }
        ToolbarItem(placement: .primaryAction) {
          if operation != nil {
            ProgressView().accessibilityLabel(Self.copy("working"))
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.status, "report-progress"))
#endif
          }
        }
      }
      .confirmationDialog(Self.copy("deleteTitle"), isPresented: $confirmingDeletion, titleVisibility: .visible) {
        Button(Self.copy("confirmDelete"), role: .destructive) {
          if case .receipt(let index) = page { start(.delete(index)) }
        }.accessibilityIdentifier("support-report-confirm-delete")
        Button(ux("common.action.cancel"), role: .cancel) {}
      } message: {
        Text(Self.copy("deleteDescription"))
      }
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("report-fixture") { show in
      guard show, operation == nil else { return }
      reports = [Report(reportId: "", createdAtMs: 1700000000000, expiresAtMs: 0, deleting: false, canRetry: true)]
      page = .receipt(0)
    }
    .pixelCommand("report-wait") { if $0 { showHistory() } else { waiting = false } }
    .pixelCommand("report-action") { operation = $0 ? .check(0) : nil }
#endif
    .task(id: operation) {
#if UNIC_UI_GATE && targetEnvironment(simulator)
      // Render the pending state without sending a request for a synthetic report.
      if PixelScenes.shared.enabled && operation == .check(0) { return }
#endif
      if let operation { await run(operation) }
    }
    .onChange(of: scenePhase) { phase in
      if phase != .active { close() }
    }
    .alert(ux("settingsIos.operationPending"), isPresented: $waiting) { Button("OK", role: .cancel) {} }
    .interactiveDismissDisabled(operation != nil)
  }

  private var history: some View {
    Group {
      Section {
        Button { start(session == nil ? .open : .prepare) } label: {
          Label(Self.copy("new"), systemImage: "doc.badge.plus")
        }.disabled(operation == .open || operation == .prepare)
          .accessibilityIdentifier("support-report-new")
      } footer: { Text(Self.copy("entryDescription")) }
      if !reports.isEmpty {
        Section(Self.copy("history")) {
          ForEach(reports.indices, id: \.self) { index in
            let report = reports[index]
            Button {
              guard ready() else { return }
              problem = ""
              page = .receipt(index)
            } label: {
              LabeledContent {
                Text(report.created, format: .dateTime.month().day().hour().minute())
              } label: {
                Text(report.title)
              }
            }.accessibilityIdentifier("support-report-history-\(index)")
          }
        }
      }
    }
  }

  private func review(_ preview: Preview) -> some View {
    Group {
      Section {
        Text(Self.copy("recipient"))
        VStack(alignment: .leading, spacing: 4) {
          Text(Self.copy("window"))
          Text(Self.copy("summary", [
            "count": preview.count.formatted(),
            "size": ByteCountFormatter.string(fromByteCount: Int64(preview.size), countStyle: .file)
          ])).foregroundStyle(.secondary)
        }.accessibilityElement(children: .combine)
          .accessibilityIdentifier("support-report-summary")
        Text(Self.copy("privacy"))
        Text(Self.copy("retention"))
        if preview.partial { Text(Self.copy("partial")).foregroundStyle(.secondary) }
      }
      Section {
        Button(Self.copy("upload")) { start(.upload) }
          .disabled(operation == .upload).accessibilityIdentifier("support-report-upload")
        if !reports.isEmpty {
          Button(Self.copy("history"), action: showHistory)
            .accessibilityIdentifier("support-report-history")
        }
      }
    }
  }

  private func receipt(_ report: Report, index: Int) -> some View {
    Group {
      Section {
        if report.deleting {
          Text(Self.copy("deleteUnconfirmed"))
        } else if report.reportId.isEmpty {
          Text(Self.copy("unconfirmed"))
          LabeledContent(Self.copy("submitted")) {
            Text(report.created, format: .dateTime.month().day().hour().minute())
          }
        } else {
          Text(Self.copy("sendID"))
          Text(report.reportId)
            .font(.body.monospaced()).accessibilityIdentifier("support-report-id")
          LabeledContent(Self.copy("expires")) {
            Text(report.expires, format: .dateTime.month().day().hour().minute())
          }
        }
      }
      Section {
        if report.deleting {
          Button(Self.copy("retryDelete"), role: .destructive) { start(.delete(index)) }
            .disabled(operation == .delete(index)).accessibilityIdentifier("support-report-retry-delete")
        } else {
          if report.reportId.isEmpty {
            if report.canRetry {
              Button(Self.copy("retry")) { start(.retry(index)) }
                .disabled(operation == .retry(index)).accessibilityIdentifier("support-report-retry")
            }
            Button(Self.copy("check")) { start(.check(index)) }
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.action, "report-action"))
#endif
              .disabled(operation == .check(index)).accessibilityIdentifier("support-report-check")
          } else {
            Button(Self.copy("copyID")) { start(.copy(index)) }
              .disabled(operation == .copy(index)).accessibilityIdentifier("support-report-copy")
          }
          Button(Self.copy("delete"), role: .destructive) { if ready() { confirmingDeletion = true } }
            .disabled(operation == .delete(index)).accessibilityIdentifier("support-report-delete")
        }
        Button(Self.copy("history"), action: showHistory)
          .accessibilityIdentifier("support-report-history")
      }
    }
  }

  private static func copy(_ key: String, _ values: [String: String] = [:]) -> String {
    ux("settingsIos.supportReports." + key, values)
  }

  private func ready() -> Bool {
    guard !closing, scenePhase == .active else { return false }
    if operation != nil { waiting = true }
    return operation == nil
  }

  private func showHistory() {
    guard ready() else { return }
    problem = ""
    page = .reports
  }

  private func close() {
    closing = true
    activeToken?.cancel()
    dismiss()
  }

  private func start(_ next: Operation) {
    guard ready() else { return }
    operation = next
  }

  private func current(_ action: Operation) -> Bool {
    !closing && !Task.isCancelled && operation == action && scenePhase == .active
  }

  private func run(_ action: Operation) async {
    guard current(action), let token = MobileNewCancelToken() else { return }
    activeToken = token
    defer {
      if current(action) { operation = nil }
      activeToken = nil
    }
    do {
      try await withTaskCancellationHandler {
        if action == .open {
          let opened = try await host.openSupportReports()
          let result = try await host.reportWork { try decode(ReportState.self, callGoString { opened.history($0) }) }
          guard current(action) else { return }
          session = opened
          reports = result.records
          problem = result.problem
          if reports.isEmpty && problem.isEmpty {
            try await prepare(opened, token: token, action: action)
          }
          return
        }
        guard let session else { return }
        switch action {
        case .open: break
        case .prepare:
          try await prepare(session, token: token, action: action)
        case .copy(let index):
          let report = reports[index]
          guard report.expires > .now else { problem = "expiredID"; return }
          try await host.copyLocalText(report.reportId, expires: report.expires)
          guard current(action) else { return }
          problem = "copied"
        case .upload:
          try await update(session, token: token, action: action, command: "upload", index: -1)
        case .check(let index):
          try await update(session, token: token, action: action, command: "check", index: index)
        case .retry(let index):
          try await update(session, token: token, action: action, command: "retry", index: index)
        case .delete(let index):
          try await update(session, token: token, action: action, command: "delete", index: index)
        }
      } onCancel: {
        token.cancel()
      }
    } catch {
      guard current(action) else { return }
      problem = "unavailable"
    }
  }

  private func prepare(_ session: MobileSupportReports, token: MobileCancelToken, action: Operation) async throws {
    let engine = try await host.withEngine { $0 }
    let preview = try await host.reportWork {
      try decode(Preview.self, callGoString { session.prepare(token, engine: engine, error: $0) })
    }
    guard current(action) else { return }
    problem = preview.problem
    if problem.isEmpty { page = .preview(preview) }
  }

  private func update(
    _ session: MobileSupportReports, token: MobileCancelToken, action: Operation, command: String, index: Int
  ) async throws {
    let result = try await host.reportWork {
      try decode(ReportState.self, callGoString { session.update(token, action: command, index: index, error: $0) })
    }
    guard current(action) else { return }
    page = result.records.indices.contains(result.index) ? .receipt(result.index) : .reports
    reports = result.records
    problem = result.problem
    if command == "delete" && result.index == -1 && problem.isEmpty { problem = "deleted" }
  }
}
