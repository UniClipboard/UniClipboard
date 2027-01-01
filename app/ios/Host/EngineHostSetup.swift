import UIKit
import UnicCore

extension EngineHost {
  private func ensureSetupSession() throws -> MobileMigrationSession {
    if let existing = setupSession {
      return existing
    }
    let dataDir = try dataDirectoryPath()
    UnicStartup.profileResolved(dataDir)
    let defaultV1 = defaultV1SourceDirectory()
    var err: NSError?
    guard let created = MobileOpenSetupFlow(dataDir, defaultV1, &err) else {
      if let err = err {
        throw UnicModuleException(formatGoError(err))
      }
      throw UnicModuleException("[unic:internal] {\"code\":\"internal\",\"message\":\"open setup flow failed\"}")
    }
    try created.configureLegacyMobile(legacyMobileConfigJSON())
    setupSession = created
    return created
  }

  private func stopSecurityScopedSetupURL() {
    if let prev = securityScopedSetupURL {
      prev.stopAccessingSecurityScopedResource()
      securityScopedSetupURL = nil
    }
  }

  private func setIdleTimerDisabled(_ disabled: Bool) {
    DispatchQueue.main.async {
      UIApplication.shared.isIdleTimerDisabled = disabled
    }
  }

  func setupState() async throws -> (complete: Bool, source: SetupSource) {
    try await queued {
      let session = try self.ensureSetupSession()
      let state = try callGoString { session.getState($0) }
      if try object(state)["complete"] as? Bool == true { return (true, .none) }
      return (false, try SetupSource(detection: callGoString { session.detectSource("", error: $0) }))
    }
  }

  func selectBackup(_ url: URL) async throws -> SetupSource {
    try await queued {
      let scoped = url.startAccessingSecurityScopedResource()
      do {
        let session = try self.ensureSetupSession()
        let raw = try callGoString { session.selectSource(url.resolvingSymlinksInPath().path, error: $0) }
        let source = try SetupSource(detection: raw)
        self.stopSecurityScopedSetupURL()
        if scoped { self.securityScopedSetupURL = url }
        return source
      } catch {
        if scoped { url.stopAccessingSecurityScopedResource() }
        throw error
      }
    }
  }

  func beginLaterMigration() async throws {
    try await queued {
      self.stopPasteboardObserver()
      self.stopNetworkMonitor()
      self.shutdownEngineInternal()
      try self.checkEngineReleased()
      try self.ensureSetupSession().beginLaterMigration()
    }
  }

  func migrate(passphrase: String?, progress: @escaping (String, Int, Int) -> Void) async throws -> Fields {
    try await queued {
      try self.checkEngineReleased()
      guard self.engine == nil, let token = MobileNewCancelToken() else { throw NativeFailure.migration }
      let session = try self.ensureSetupSession()
      self.setIdleTimerDisabled(true)
      self.foregroundLock.withLock { self.migrationToken = token }
      defer {
        self.foregroundLock.withLock { self.migrationToken = nil }
        self.setIdleTimerDisabled(false)
      }
      let password = passphrase.flatMap { $0.isEmpty ? nil : Data($0.utf8) }
      do {
        return try object(callGoString {
          session.run(token, passphrase: password, secrets: KeychainSecretBridge(),
                      sink: MigrationProgressBridge(progress), error: $0)
        })
      } catch let failure as UnicModuleException {
        switch failure.code {
        case "permission_denied": throw MigrationError.unlock
        case "in_use": throw MigrationError.busy
        case "cancelled": throw CancellationError()
        default: throw failure
        }
      }
    }
  }

  func stopMigration() { foregroundLock.withLock { migrationToken }?.cancel() }

  func completeSetup() async throws {
    try await queued {
      try self.ensureSetupSession().markComplete()
      self.stopSecurityScopedSetupURL()
    }
  }

  func start(capture: Bool) async throws {
    let _: String = try await withCheckedThrowingContinuation { result in
      engineQueue.async {
        self.automaticCapture = capture
        self.pendingEngineInitializations.append((nil, HostReply(result)))
        self.resolvePendingEngineInitializationsLocked()
      }
    }
  }

  func keyboardPreferences() async throws -> KeyboardBridge.Preferences {
    try await queued { self.keyboardBridge.loadPreferences() }
  }

  func keyboardObservation(since start: Date) async throws -> KeyboardBridge.Observation {
    try await queued { self.keyboardBridge.observation(since: start) }
  }

  func saveKeyboardPreferences(_ prefs: KeyboardBridge.Preferences) async throws {
    try await queued {
      try self.keyboardBridge.savePreferences(soundEnabled: prefs.soundEnabled, hapticEnabled: prefs.hapticEnabled,
        autoSyncEnabled: prefs.autoSyncEnabled)
    }
  }
}
