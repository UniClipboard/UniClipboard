import AppIntents
import Foundation
import UniformTypeIdentifiers

@available(iOS 16.0, *)
struct UnicTargetDeviceEntity: AppEntity {
  static var typeDisplayRepresentation: TypeDisplayRepresentation = "Device"
  static var defaultQuery = UnicTargetDeviceQuery()

  var id: String
  var name: String
  var operatingSystem: String
  var kind: String

  var displayRepresentation: DisplayRepresentation {
    let symbol: String
    switch kind {
    case "phone":
      symbol = "iphone"
    case "tablet":
      symbol = "ipad"
    default:
      symbol = "laptopcomputer"
    }
    return DisplayRepresentation(
      title: LocalizedStringResource(stringLiteral: name),
      subtitle: operatingSystem.isEmpty ? nil : LocalizedStringResource(stringLiteral: operatingSystem),
      image: .init(systemName: symbol)
    )
  }

  init(device: UnicShortcutDevice) {
    self.id = device.id
    self.name = device.name
    self.operatingSystem = device.operatingSystem
    self.kind = device.kind
  }
}

@available(iOS 16.0, *)
struct UnicTargetDeviceQuery: EntityQuery {
  func entities(for identifiers: [String]) async throws -> [UnicTargetDeviceEntity] {
    let wanted = Set(identifiers)
    let devices = UnicShortcutSyncCoordinator.shared.loadTrustedDevices().filter { wanted.contains($0.id) }
    // An unresolved saved entity must not become an omitted optional parameter.
    guard Set(devices.map(\.id)) == wanted else { throw TargetError.unavailable }
    return devices.map(UnicTargetDeviceEntity.init(device:))
  }

  private enum TargetError: LocalizedError {
    case unavailable
    var errorDescription: String? { ux("home.outbound.unknownDevice") }
  }

  func suggestedEntities() async throws -> [UnicTargetDeviceEntity] {
    UnicShortcutSyncCoordinator.shared
      .loadTrustedDevices()
      .map(UnicTargetDeviceEntity.init(device:))
  }
}

/// Background-capable App Intent designed to pair with Shortcuts' built-in
/// "Get Clipboard" action: `Get Clipboard -> Sync to Unic`.
///
/// Running with `openAppWhenRun = false` avoids switching away from the active app
/// and avoids iOS background `UIPasteboard` restrictions by receiving clipboard
/// content directly from Shortcuts.
@available(iOS 16.0, *)
struct SyncContentToUnicIntent: AppIntent {
  static var title: LocalizedStringResource = "Sync to Unic"
  static var description = IntentDescription(
    "Sync text, links, images, or files to your paired Unic devices in the background."
  )
  static var openAppWhenRun: Bool = false

  @Parameter(
    title: "Content",
    description: "Text, URL, image, or file to sync (for example, from Get Clipboard).",
    supportedTypeIdentifiers: [
      "public.plain-text",
      "public.url",
      "public.image",
      "public.data"
    ],
    inputConnectionBehavior: .connectToPreviousIntentResult
  )
  var content: IntentFile

  @Parameter(
    title: "Target Device",
    description: "Optional paired device. Leave empty to use your default Unic setting."
  )
  var targetDevice: UnicTargetDeviceEntity?

  static var parameterSummary: some ParameterSummary {
    Summary("Sync \(\.$content) to Unic") {
      \.$targetDevice
    }
  }

  func perform() async throws -> some IntentResult & ProvidesDialog {
    guard let payload = Self.extractPayload(from: content) else {
      return .result(dialog: IntentDialog(stringLiteral: Self.localized(.emptyContent)))
    }

    let targetID = targetDevice?.id
    let outcome = await Task.detached(priority: .userInitiated) {
      UnicShortcutSyncCoordinator.shared.sync(payload: payload, targetDeviceID: targetID)
    }.value

    return .result(dialog: IntentDialog(stringLiteral: Self.dialogText(for: outcome, targetName: targetDevice?.name)))
  }

  private static func extractPayload(from file: IntentFile) -> UnicShortcutSyncPayload? {
    let data = file.data
    guard !data.isEmpty else { return nil }
    let type = file.type

    if let type, type.conforms(to: .image) {
      return .image(data, mimeType: type.preferredMIMEType ?? type.identifier)
    }
    if let type, type.conforms(to: .plainText) || type.conforms(to: .url) {
      if let text = String(data: data, encoding: .utf8),
         !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return .text(text)
      }
      return nil
    }
    if type == nil,
       let text = String(data: data, encoding: .utf8),
       !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
      return .text(text)
    }

    let mime = type?.preferredMIMEType ?? "application/octet-stream"
    let filename = file.filename.isEmpty ? "clipboard-item" : file.filename
    return .file(data, mimeType: mime, fileName: filename)
  }

  private enum MessageKey {
    case emptyContent
    case notInitialized
    case noDevices
    case targetUnavailable
    case busy
    case tooLarge
    case unsupported
    case savedLocally
    case failed
  }

  private static var isChinese: Bool {
    Locale.preferredLanguages.first?.lowercased().hasPrefix("zh") == true
  }

  private static func localized(_ key: MessageKey) -> String {
    if isChinese { return chineseMessage(key) }
    switch key {
    case .emptyContent: return "Clipboard is empty."
    case .notInitialized: return "Open Unic first to finish setup."
    case .noDevices: return "Saved to Unic, but no paired devices were found."
    case .targetUnavailable: return "Target device is unavailable."
    case .busy: return "Unic is busy. Please try again."
    case .tooLarge: return "Content is too large to sync via Shortcuts."
    case .unsupported: return "This image format is not supported for sync."
    case .savedLocally: return "Saved to Unic. Nothing was sent."
    case .failed: return "Sync failed. Open Unic to check connection status."
    }
  }

  private static func chineseMessage(_ key: MessageKey) -> String {
    switch key {
    case .emptyContent: return "剪贴板为空，没有可同步的内容。"
    case .notInitialized: return "请先打开 Unic 完成初始化设置。"
    case .noDevices: return "已保存到 Unic，但尚未配对其他设备。"
    case .targetUnavailable: return "目标设备不可用。"
    case .busy: return "Unic 正忙，请稍后重试。"
    case .tooLarge: return "内容过大，超出快捷指令同步限制。"
    case .unsupported: return "此图片格式暂不支持同步。"
    case .savedLocally: return "已保存到 Unic，未发送。"
    case .failed: return "同步失败，请打开 Unic 检查连接状态。"
    }
  }

  private static func dialogText(for outcome: UnicShortcutSyncOutcome, targetName: String?) -> String {
    switch outcome.status {
    case .synced, .delivery:
      return deliveryMessage(for: outcome, targetName: targetName)
    case .savedLocally:
      return localized(.savedLocally)
    case .noDevices:
      return localized(.noDevices)
    case .targetUnavailable:
      return localized(.targetUnavailable)
    case .notInitialized:
      return localized(.notInitialized)
    case .busy:
      return localized(.busy)
    case .emptyContent:
      return localized(.emptyContent)
    case .tooLarge:
      return localized(.tooLarge)
    case .unsupported:
      return localized(.unsupported)
    case .failed:
      return outcome.historyID == nil ? localized(.failed) : ux("errors.upload.failedSavedLocal")
    }
  }

  private static func deliveryMessage(for outcome: UnicShortcutSyncOutcome, targetName: String?) -> String {
    if case .delivery(let stored, let unconfirmed, let failed) = outcome.status {
      let counts: [(ShareDelivery, Int)] = [
        (.received, outcome.targetCount), (.stored, stored), (.unconfirmed, unconfirmed), (.failed, failed)
      ]
      let results = counts.filter { $0.1 > 0 }
      if results.count == 1, let (state, count) = results.first, count == 1 { return state.title }
      return results.map { "\($0.0.title) × \($0.1)" }.joined(separator: " · ")
    }
    if let targetName, !targetName.isEmpty {
      return isChinese ? "已同步到 \(targetName)。" : "Synced to \(targetName)."
    }
    if outcome.targetCount > 1 {
      return isChinese
        ? "已同步到 \(outcome.targetCount) 台设备。"
        : "Synced to \(outcome.targetCount) devices."
    }
    return isChinese ? "已同步到 Unic 设备。" : "Synced to your Unic device."
  }
}

/// Foreground App Shortcut registered in `AppShortcutsProvider` so Unic appears
/// immediately in the Shortcuts app gallery, Siri, Spotlight, and Action Button.
@available(iOS 16.0, *)
struct OpenUnicToSyncClipboardIntent: AppIntent {
  static var title: LocalizedStringResource = "Sync Clipboard with Unic"
  static var description = IntentDescription(
    "Open Unic to immediately capture and sync your current clipboard."
  )
  static var openAppWhenRun: Bool = true

  func perform() async throws -> some IntentResult {
    UnicShortcutSyncCoordinator.shared.markPendingForegroundClipboardSync()
    return .result()
  }
}

@available(iOS 16.0, *)
struct UnicAppShortcuts: AppShortcutsProvider {
  static var appShortcuts: [AppShortcut] {
    AppShortcut(
      intent: OpenUnicToSyncClipboardIntent(),
      phrases: [
        "Sync clipboard with \(.applicationName)",
        "Send clipboard in \(.applicationName)"
      ],
      shortTitle: "Sync Clipboard",
      systemImageName: "doc.on.clipboard"
    )
  }
}
