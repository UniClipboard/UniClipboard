import UIKit
import UnicCore

extension EngineHost {
  private func exportDiagnostics(action: String, promise: HostReply) {
    self.engineQueue.async {
      do {
        guard !self.outgoingShareActive else {
          throw UnicModuleException(
            "[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"share already active\"}")
        }

        let archive = try self.diagnosticArchive()
        let dirURL = archive.directory
        let fileURL = archive.file
        let buildResult = archive.result
        let cleanup = { try? FileManager.default.removeItem(at: dirURL) }
        if action != "save" {
          self.presentShare(files: [fileURL]) { completed, error in
            cleanup()
            if let error {
              promise.reject(UnicModuleException(formatGoError(error)))
            } else {
              promise.resolve(buildResult(completed))
            }
          }
          return
        }
        DispatchQueue.main.async {
          self.saveDiagnosticFile(fileURL, cleanup: cleanup, promise: promise, buildResult: buildResult)
        }
      } catch {
        promise.reject((error as? UnicModuleException) ?? UnicModuleException(formatGoError(error)))
      }
    }
  }

  private struct DiagnosticArchive {
    let directory: URL
    let file: URL
    let result: (Bool) -> String
  }

  private func diagnosticArchive() throws -> DiagnosticArchive {
    let eng = try self.requireEngine()
    let bundle = Bundle.main
    let osVersion: String = DispatchQueue.main.sync { UIDevice.current.systemVersion }
    let meta: [String: String] = [
      "app_version": (bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "",
      "app_build": (bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String) ?? "",
      "bundle_id": bundle.bundleIdentifier ?? "",
      "platform": "ios",
      "os_version": osVersion
    ]
    let metaData = try JSONSerialization.data(withJSONObject: meta)
    let metaJSON = String(data: metaData, encoding: .utf8) ?? "{}"
    let archiveJSON = try callGoString { eng.exportDiagnosticArchive(metaJSON, error: $0) }
    guard let data = archiveJSON.data(using: .utf8),
          let payload = try JSONSerialization.jsonObject(with: data) as? [String: Any],
          let dirPath = payload["directory"] as? String,
          let filePath = payload["path"] as? String,
          let fileName = payload["file_name"] as? String else {
      throw UnicModuleException(
        "[unic:internal] {\"code\":\"internal\",\"message\":\"invalid diagnostic archive payload\"}")
    }
    let dirURL = URL(fileURLWithPath: dirPath, isDirectory: true)
    let fileURL = URL(fileURLWithPath: filePath)
    let sizeBytes = (payload["size_bytes"] as? NSNumber)?.int64Value ?? 0
    let logFileCount = (payload["log_file_count"] as? NSNumber)?.intValue ?? 0
    let warnings = (payload["warnings"] as? [String]) ?? []
    let result = diagnosticResult(
      fileName: fileName, sizeBytes: sizeBytes, logFileCount: logFileCount, warnings: warnings)
    return DiagnosticArchive(directory: dirURL, file: fileURL, result: result)
  }

  private func diagnosticResult(
    fileName: String, sizeBytes: Int64, logFileCount: Int, warnings: [String]
  ) -> (Bool) -> String {
    return { saved in
      let response: [String: Any] = [
        "saved": saved,
        "file_name": fileName,
        "size_bytes": sizeBytes,
        "log_file_count": logFileCount,
        "warnings": warnings
      ]
      guard let encoded = try? JSONSerialization.data(withJSONObject: response),
            let text = String(data: encoded, encoding: .utf8) else {
        return
          "{\"saved\":\(saved ? "true" : "false"),\"file_name\":\"\","
            + "\"size_bytes\":0,\"log_file_count\":0,\"warnings\":[]}"
      }
      return text
    }
  }

  @MainActor private func saveDiagnosticFile(
    _ fileURL: URL, cleanup: @escaping () -> Void?, promise: HostReply, buildResult: @escaping (Bool) -> String
  ) {
    guard let presenter = self.presenter() else {
      cleanup()
      promise.reject(
        UnicModuleException(
          "[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"no available presenter\"}"))
      return
    }
    guard self.activePickerCoordinator == nil else {
      cleanup()
      promise.reject(
        UnicModuleException(
          "[unic:invalid_state] {\"code\":\"invalid_state\",\"message\":\"document picker already active\"}"))
      return
    }
    let picker = UIDocumentPickerViewController(forExporting: [fileURL], asCopy: true)
    let coordinator = DocumentPickerCoordinator { [weak self] urls in
      self?.activePickerCoordinator = nil
      cleanup()
      promise.resolve(buildResult(urls != nil))
    }
    self.activePickerCoordinator = coordinator
    picker.delegate = coordinator
    presenter.present(picker, animated: true)
  }

  func exportDiagnostics() async throws {
    let _: String = try await withCheckedThrowingContinuation {
      exportDiagnostics(action: "share", promise: HostReply($0))
    }
  }

  func setTelemetry(_ enabled: Bool) async throws {
    try await withEngine { engine in
      _ = try callGoString { engine.setTelemetryEnabled(enabled, error: $0) }
      self.metricKitSubscriber.setTelemetryEnabled(enabled)
    }
  }
}

// Keep the network and journal work off engineQueue. New sheets share this
// queue so a reopen cannot race the previous sheet's final journal write.
private let supportReportQueue = DispatchQueue(label: "app.uniclipboard.support-reports")

extension EngineHost {
  func openSupportReports() async throws -> MobileSupportReports {
    let logs = try await queued { try self.dataDirectoryPath() }
    return try await reportWork {
      let base = try FileManager.default.url(
        for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
      var directory = base.appendingPathComponent("SupportReports", isDirectory: true)
      try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [
        .posixPermissions: 0o700, .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
      ])
      var resources = URLResourceValues()
      resources.isExcludedFromBackup = true
      try directory.setResourceValues(resources)
      let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
      let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
      guard let reports = MobileNewSupportReports(logs, directory.path, version, build) else {
        throw NativeFailure.malformed
      }
      return reports
    }
  }

  func reportWork<T>(_ work: @escaping () throws -> T) async throws -> T {
    try Task.checkCancellation()
    return try await withCheckedThrowingContinuation { result in
      supportReportQueue.async { result.resume(with: Result { try work() }) }
    }
  }
}
