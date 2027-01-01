import SwiftUI
import UniformTypeIdentifiers

enum SetupSource {
  case none, invalid, mobile, vault
  init(detection: String) throws {
    let data = try object(detection)
    if data["status"] as? String == "none" {
      self = .none
    } else if data["source_kind"] as? String == "mobile_sqlite" {
      self = .mobile
    } else if data["source_kind"] as? String == "v1_vault" {
      self = .vault
    } else {
      self = .invalid
    }
  }
}

enum MigrationError: Error { case unlock, busy }

struct MigrationPage: View {
  private enum Phase { case welcome, unlock, running, done, partial, stopped, conflict, failed }
  @EnvironmentObject private var state: AppState
  @State private var phase = Phase.welcome
  @State private var passphrase = ""
  @State private var authError = false
  @State private var picking = false
  @State private var confirmingStop = false
  @State private var confirmingSkip = false
  @State private var report = Fields()
  @State private var progress = 0
  @State private var total = 0
  @State private var verifying = false
  @State private var job = UUID()
  private var mobile: Bool { state.source == .mobile }
  private func label(_ key: String) -> String { ux("settingsStorage.migration." + key) }

  var body: some View {
    VStack(spacing: 0) {
      HStack {
        if phase == .unlock {
          Button { phase = .welcome; passphrase = ""; authError = false } label: {
            Glyph("chevron-left", 18).frame(width: 34, height: 34).floatingGlass().controlTarget()
          }.accessibilityLabel("Back").accessibilityIdentifier("setup-back-to-detected")
        }
        Spacer(minLength: 0)
        Text(label("stepBadge")).font(.caption.bold()).padding(.horizontal, 12).padding(.vertical, 6)
          .background(Color.secondary.opacity(0.12), in: Capsule())
        Spacer(minLength: 0)
        if [.welcome, .unlock, .failed, .conflict].contains(phase) {
          Button(label("skip")) { confirmingSkip = true }
            .accessibilityIdentifier("setup-skip-migration")
        }
      }.foregroundStyle(.secondary).font(.subheadline.weight(.semibold))
        .padding(.horizontal, 20).frame(minHeight: 52)
      ScrollView {
        VStack(spacing: 16) {
          switch phase {
          case .welcome:
            if state.source == .invalid || state.source == .none {
              hero(
                "folder", state.source == .none ? "chooseTitle" : "invalid",
                state.source == .none ? "chooseBody" : "invalidBody")
            } else {
              hero("square.and.arrow.down", mobile ? "mobileDetectedShortTitle" : "detectedShortTitle",
                   mobile ? "mobileDetectedShortSub" : "detectedShortSub")
              HStack {
                TileIcon(icon: "externaldrive", color: .blue)
                Text(label(mobile ? "sourceMobile" : "sourceV1"))
                Spacer()
                Button(label("changeSource")) { picking = true }.accessibilityIdentifier("setup-change-source")
              }.padding().background(Color.card, in: RoundedRectangle(cornerRadius: 18))
              Label(label("scopeTitle"), systemImage: "checkmark.circle.fill").font(.subheadline)
              Text(label("scopeSub")).font(.footnote).foregroundStyle(.secondary)
            }
          case .unlock:
            hero("lock", "unlock", "unlockBody")
            SecureField(label("passphraseHint"), text: $passphrase)
              .textContentType(.password).textInputAutocapitalization(.never).autocorrectionDisabled()
              .submitLabel(.go).onSubmit { if !passphrase.isEmpty { run() } }
              .padding(16).background(Color.card, in: RoundedRectangle(cornerRadius: 16))
              .privacySensitive().accessibilityIdentifier("setup-passphrase-input")
            if authError {
              Text(label("unlockFailed")).foregroundStyle(.red).accessibilityIdentifier("setup-auth-error")
            }
          case .running:
            hero("arrow.triangle.2.circlepath", verifying ? "verifying" : "importing",
                 verifying ? "verifyingBody" : mobile ? "mobileImportingBody" : "importingBody")
            ProgressView(value: total > 0 ? Double(min(total, progress)) / Double(total) : nil)
            Text(label("keepForeground")).font(.footnote).foregroundStyle(.secondary)
          case .done, .partial:
            hero(phase == .done ? "checkmark" : "exclamationmark.triangle", phase == .done ? "done" : "partial",
                 phase == .partial ? "partialBody" : mobile ? "mobileDoneBody" : "doneBody")
            if phase == .done {
              Label(label("verified"), systemImage: "checkmark.shield.fill").foregroundStyle(.green)
            }
            VStack(spacing: 14) {
              metric("newCount", "imported")
              metric("skippedCount", "skipped")
              metric("verifiedCount", "verified")
              metric("tagsCount", "tags")
              if phase == .partial {
                metric("failedCount", "failed")
                metric("missingCount", "missing_parts")
              }
            }.padding().background(Color.card, in: RoundedRectangle(cornerRadius: 18))
          case .stopped: hero("pause", "stopped", "stoppedBody")
          case .failed: hero("exclamationmark.triangle", "failed", "failedBody")
          case .conflict: hero("exclamationmark.triangle", "conflict", "conflictBody")
          }
        }.padding(20).frame(maxWidth: 480).frame(maxWidth: .infinity)
      }
      VStack(spacing: 10) {
        switch phase {
        case .welcome:
          if state.source == .none || state.source == .invalid {
            primary(label("choose"), id: "setup-choose-custom-folder") { picking = true }
          } else {
            primary(label("startMigration"), id: "setup-start-migration", action: start)
          }
        case .unlock:
          primary(label("confirm"), id: "setup-submit-passphrase", action: run).disabled(passphrase.isEmpty)
        case .running:
          primary(label("stop"), id: "setup-stop", secondary: true) { confirmingStop = true }
        case .done:
          primary(label("enter"), id: "setup-enter-history", action: enter)
        case .partial:
          primary(label("retryPartial"), id: "setup-retry-partial", action: start)
          primary(label("skipEnter"), id: "setup-enter-after-partial", secondary: true, action: enter)
        case .failed, .conflict, .stopped:
          primary(label("retry"), id: "setup-retry", action: start)
          primary(label("skipEnter"), id: "setup-skip-from-result", secondary: true, action: enter)
        }
      }.welcomeFooter()
    }.background(Color.page.ignoresSafeArea())
    .fileImporter(isPresented: $picking, allowedContentTypes: [.folder]) { result in
      guard case .success(let url) = result else { return }
      Task {
        do { state.source = try await state.host.selectBackup(url) } catch { state.source = .invalid }
      }
    }
    .confirmationDialog(label("skipTitle"), isPresented: $confirmingSkip, titleVisibility: .visible) {
      Button(label("skip"), action: enter)
    } message: { Text(label("skipBody")) }
    .confirmationDialog(label("stopConfirmTitle"), isPresented: $confirmingStop, titleVisibility: .visible) {
      Button(label("stopConfirmAction"), role: .destructive) { state.host.stopMigration() }
    } message: { Text(label("stopConfirmBody")) }
  }

  private func hero(_ icon: String, _ title: String, _ body: String) -> some View {
    VStack(spacing: 14) {
      Image(systemName: icon).font(.system(size: 31, weight: .semibold))
        .foregroundStyle(phase == .done ? Color.green : Color.blue)
        .frame(width: 72, height: 72).background(Color.card, in: RoundedRectangle(cornerRadius: 20))
      Text(label(title)).font(.title.bold()).accessibilityIdentifier(
        phase == .welcome ? "setup-welcome-title" : "setup-result-title")
      Text(ux("settingsStorage.migration." + body, ["count": "\(report["imported"] as? Int ?? 0)"]))
        .foregroundStyle(.secondary)
    }.multilineTextAlignment(.center)
  }

  private func metric(_ title: String, _ field: String) -> some View {
    LabeledContent(label(title), value: String(report[field] as? Int ?? 0))
  }
  private func start() {
    if state.source == .vault { phase = .unlock; authError = false } else { run() }
  }
  private func enter() { Task { await state.enterHistory() } }
  private func run() {
    guard phase != .running else { return }
    let id = UUID()
    job = id
    let password = passphrase
    passphrase = ""
    authError = false
    phase = .running
    verifying = false
    total = 0
    progress = 0
    Task {
      do {
        let result = try await state.host.migrate(passphrase: password) { stage, count, maxCount in
          Task { @MainActor in
            guard job == id && phase == .running else { return }
            verifying = stage == "verify"
            progress = count
            total = maxCount
          }
        }
        guard id == job else { return }
        report = result
        updatePhase(result)
      } catch MigrationError.unlock { phase = .unlock; authError = true } catch MigrationError.busy {
        phase = .conflict
      } catch is CancellationError { phase = .stopped } catch { phase = .failed }
    }
  }

  private func updatePhase(_ result: Fields) {
    switch result["status"] as? String {
    case "complete", "done": phase = .done
    case "partial": phase = .partial
    case "cancelled": phase = .stopped
    default: phase = .failed
    }
  }
}
