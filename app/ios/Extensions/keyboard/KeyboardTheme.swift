import UIKit

enum KeyboardLayoutMetrics {
  static let isPad = UIDevice.current.userInterfaceIdiom == .pad

  static let outerPaddingTop: CGFloat = 8
  static let outerPaddingHorizontal: CGFloat = 8
  static let outerPaddingBottom: CGFloat = 5
  static let sectionGap: CGFloat = 7

  static let railWidth: CGFloat = 48
  static let railButtonSize = CGSize(width: 40, height: 39)
  static let editBarHeight: CGFloat = 38
  static let globeStripHeight: CGFloat = isPad ? 38 : 34

  static func targetHeight(
    phoneScreenSize: CGSize?,
    hasFullAccess: Bool,
    needsInputModeSwitchKey: Bool
  ) -> CGFloat {
    let base: CGFloat
    if let screen = phoneScreenSize {
      if screen.width > screen.height {
        base = hasFullAccess ? min(max(screen.height * 0.55, 210), 248)
          : min(max(screen.height * 0.50, 194), 226)
      } else {
        base = hasFullAccess ? min(max(screen.height * 0.36, 280), 350)
          : min(max(screen.height * 0.27, 200), 260)
      }
    } else {
      base = hasFullAccess ? (isPad ? 326 : 302) : 228
    }

    return base.rounded() + (needsInputModeSwitchKey ? globeStripHeight : 0)
  }
}

enum KeyboardTheme {
  static func dynamic(light: UIColor, dark: UIColor) -> UIColor {
    UIColor { trait in
      trait.userInterfaceStyle == .dark ? dark : light
    }
  }

  /// unic v2 signature monochrome ink accent (#15171C light / #F4F2EE dark).
  static let accent = dynamic(
    light: UIColor(red: 0.082, green: 0.090, blue: 0.110, alpha: 1),
    dark: UIColor(red: 0.957, green: 0.949, blue: 0.933, alpha: 1)
  )

  static let onAccent = dynamic(
    light: .white,
    dark: UIColor(red: 0.082, green: 0.090, blue: 0.110, alpha: 1)
  )

  static let railBackground = dynamic(
    light: UIColor.white.withAlphaComponent(0.68),
    dark: UIColor(white: 0.18, alpha: 0.68)
  )

  static let cardBackground = dynamic(
    light: UIColor.white.withAlphaComponent(0.94),
    dark: UIColor(white: 0.17, alpha: 0.92)
  )

  static let cardSpotlightBackground = dynamic(
    light: UIColor(red: 0.980, green: 0.984, blue: 0.996, alpha: 0.98),
    dark: UIColor(red: 0.20, green: 0.205, blue: 0.225, alpha: 0.96)
  )

  static let cardOTPBackground = dynamic(
    light: UIColor(red: 0.968, green: 0.945, blue: 0.996, alpha: 0.96),
    dark: UIColor(red: 0.22, green: 0.17, blue: 0.27, alpha: 0.94)
  )

  static let cardBorder = dynamic(
    light: UIColor.black.withAlphaComponent(0.07),
    dark: UIColor.white.withAlphaComponent(0.10)
  )

  static let spotlightBorder = dynamic(
    light: UIColor(red: 0.082, green: 0.090, blue: 0.110, alpha: 0.20),
    dark: UIColor(red: 0.957, green: 0.949, blue: 0.933, alpha: 0.26)
  )

  static let otpBorder = dynamic(
    light: UIColor(red: 0.576, green: 0.200, blue: 0.918, alpha: 0.28),
    dark: UIColor(red: 0.753, green: 0.518, blue: 0.988, alpha: 0.34)
  )

  static let keyBackground = dynamic(
    light: UIColor.white.withAlphaComponent(0.95),
    dark: UIColor(white: 0.24, alpha: 1.0)
  )

  static let keyMutedBackground = dynamic(
    light: UIColor.white.withAlphaComponent(0.58),
    dark: UIColor.white.withAlphaComponent(0.13)
  )

  static let keyActiveBackground = dynamic(
    light: UIColor(red: 0.89, green: 0.905, blue: 0.94, alpha: 1),
    dark: UIColor(white: 0.33, alpha: 1)
  )

  static let fill = dynamic(
    light: UIColor(red: 0.47, green: 0.47, blue: 0.50, alpha: 0.12),
    dark: UIColor(red: 0.47, green: 0.47, blue: 0.50, alpha: 0.26)
  )

  static let separator = dynamic(
    light: UIColor(red: 0.235, green: 0.235, blue: 0.263, alpha: 0.14),
    dark: UIColor.white.withAlphaComponent(0.11)
  )

  static let glassOverlayBackground = dynamic(
    light: UIColor.white.withAlphaComponent(0.94),
    dark: UIColor(white: 0.18, alpha: 0.95)
  )

  static let tintText = dynamic(
    light: UIColor(red: 0.0, green: 0.478, blue: 1.0, alpha: 1),
    dark: UIColor(red: 0.039, green: 0.518, blue: 1.0, alpha: 1))
  static let tintURL = dynamic(
    light: UIColor(red: 0.008, green: 0.518, blue: 0.780, alpha: 1),
    dark: UIColor(red: 0.220, green: 0.741, blue: 0.973, alpha: 1))
  static let tintImage = dynamic(
    light: UIColor(red: 0.141, green: 0.541, blue: 0.239, alpha: 1),
    dark: UIColor(red: 0.188, green: 0.820, blue: 0.345, alpha: 1))
  static let tintOTP = dynamic(
    light: UIColor(red: 0.576, green: 0.200, blue: 0.918, alpha: 1),
    dark: UIColor(red: 0.753, green: 0.518, blue: 0.988, alpha: 1))
  static let tintPin = dynamic(
    light: UIColor(red: 0.961, green: 0.620, blue: 0.043, alpha: 1),
    dark: UIColor(red: 0.984, green: 0.749, blue: 0.141, alpha: 1))
  static let tintGreen = dynamic(
    light: UIColor(red: 0.204, green: 0.780, blue: 0.349, alpha: 1),
    dark: UIColor(red: 0.188, green: 0.820, blue: 0.345, alpha: 1))
  static let tintAmber = dynamic(
    light: UIColor(red: 1.0, green: 0.584, blue: 0.0, alpha: 1),
    dark: UIColor(red: 1.0, green: 0.624, blue: 0.039, alpha: 1))

  static let undoReadyBackground = dynamic(
    light: UIColor(red: 1.0, green: 0.584, blue: 0.0, alpha: 0.15),
    dark: UIColor(red: 1.0, green: 0.624, blue: 0.039, alpha: 0.20)
  )

  static let undoReadyBorder = dynamic(
    light: UIColor(red: 1.0, green: 0.584, blue: 0.0, alpha: 0.32),
    dark: UIColor(red: 1.0, green: 0.624, blue: 0.039, alpha: 0.40)
  )

  static func kindColor(_ kind: KeyboardItemKind) -> UIColor {
    switch kind {
    case .otp: return tintOTP
    case .url: return tintURL
    case .image: return tintImage
    case .text: return tintText
    }
  }
}

struct KeyboardStrings {
  private let isChinese: Bool

  init(languages: [String] = Locale.preferredLanguages) {
    let first = languages.first?.lowercased() ?? "en"
    self.isChinese = first.hasPrefix("zh")
  }

  var railAll: String { isChinese ? "全部" : "All" }
  var railPinned: String { isChinese ? "置顶" : "Pinned" }
  var railLinks: String { isChinese ? "链接" : "Links" }
  var railImages: String { isChinese ? "图片" : "Images" }
  var railSync: String { isChinese ? "同步" : "Sync" }
  var railRetry: String { isChinese ? "重试" : "Retry" }

  var badgeLatest: String { isChinese ? "最新" : "Latest" }
  var badgeOTP: String { isChinese ? "验证码" : "Code" }
  var tapToCopyImage: String { isChinese ? "点按复制" : "Copy" }
  var copiedBadge: String { isChinese ? "已复制" : "Copied" }
  var imageCopyHint: String { isChinese ? "点按复制图片" : "Tap to copy image" }

  var undoLabel: String { isChinese ? "撤销" : "Undo" }
  var space: String { isChinese ? "空格" : "space" }
  var spaceScrubbing: String { isChinese ? "← 移动光标 →" : "← Move Cursor →" }
  var deleteLabel: String { isChinese ? "退格删除" : "Delete" }
  var globeLabel: String { isChinese ? "切换键盘" : "Next Keyboard" }
  var dismissKeyboardLabel: String { isChinese ? "收起键盘" : "Dismiss Keyboard" }

  var online: String { isChinese ? "在线" : "Online" }
  var connecting: String { isChinese ? "连接中" : "Connecting" }
  var offline: String { isChinese ? "离线" : "Offline" }
  var sendTo: String { isChinese ? "发送到" : "Send to" }
  var more: String { isChinese ? "更多操作" : "More actions" }
  var words: String { isChinese ? "分词" : "Words" }
  var characters: String { isChinese ? "逐字" : "Characters" }
  var previousPage: String { isChinese ? "上一页" : "Previous page" }
  var nextPage: String { isChinese ? "下一页" : "Next page" }
  var selectAll: String { isChinese ? "全选" : "Select All" }
  var deselect: String { isChinese ? "取消全选" : "Deselect" }
  var insertAll: String { isChinese ? "插入全文" : "Insert All" }
  var insertSelected: String { isChinese ? "插入所选" : "Insert Selection" }
  var noDevices: String { isChinese ? "暂无已配对设备" : "No paired devices" }
  var unavailable: String { isChinese ? "设备列表不可用，请稍后重试" : "Devices unavailable. Try again later." }
  var sending: String { isChinese ? "正在提交…" : "Submitting…" }
  var queued: String { isChinese ? "排队中" : "Queued" }
  var confirming: String { isChinese ? "等待确认" : "Confirming" }
  var received: String { isChinese ? "已送达" : "Delivered" }
  var stored: String { isChinese ? "等待接收" : "Awaiting receipt" }
  var failedRetry: String { isChinese ? "发送失败 · 重试" : "Failed · Retry" }
  var unavailableRetry: String { isChinese ? "不可用 · 重试" : "Unavailable · Retry" }
  var unconfirmed: String { isChinese ? "未确认送达" : "Unconfirmed" }
  var unsupported: String { isChinese ? "对端不支持" : "Unsupported" }
  var tooLarge: String { isChinese ? "超出大小限制" : "Too large" }
  var declined: String { isChinese ? "对方未接收" : "Not accepted" }

  func transferProgress(_ fraction: Double?) -> String {
    let label = isChinese ? "发送中" : "Sending"
    guard let fraction else { return label }
    return "\(label) \(min(99, Int(fraction * 100)))%"
  }
  var notStarted: String { isChinese ? "未能开始发送" : "Send could not start" }

  var pin: String { isChinese ? "置顶" : "Pin" }
  var unpin: String { isChinese ? "取消置顶" : "Unpin" }
  var pinnedTag: String { isChinese ? "已置顶" : "Pinned" }
  var copyImage: String { isChinese ? "复制图片" : "Copy Image" }

  var toastInserted: String { isChinese ? "已插入" : "Inserted" }
  var toastImageCopied: String { isChinese ? "图片已复制 · 点按输入框粘贴" : "Image copied · Tap field to paste" }
  var toastImageUnavailable: String { isChinese ? "图片未缓存，请在主 App 打开查看" : "Image unavailable" }
  var toastUndone: String { isChinese ? "已撤回上次插入" : "Undid last insert" }
  var toastNothingToUndo: String { isChinese ? "暂无可撤销内容" : "Nothing to undo" }
  var toastPinned: String { isChinese ? "已加入置顶" : "Pinned" }
  var toastUnpinned: String { isChinese ? "已取消置顶" : "Unpinned" }
  var toastSynced: String { isChinese ? "已刷新最新剪贴板" : "Clipboard refreshed" }
  var toastCapturedAndSynced: String { isChinese ? "已同步当前剪贴板到其他设备" : "Synced clipboard to devices" }
  var toastCapturedWaitingPeer: String { isChinese ? "已读取剪贴板 · 正在连接设备…" : "Clip saved · Connecting devices…" }
  var toastImageTooLarge: String { isChinese ? "图片过大，已跳过键盘自动同步" : "Image too large for keyboard sync" }
  var remoteDeviceFallback: String { isChinese ? "其他设备" : "Other device" }
  var sendClipImageTitle: String { isChinese ? "剪贴板图片" : "Clipboard Image" }
  var sendDetailClose: String { isChinese ? "收起" : "Close" }
  var sendRetrySingle: String { isChinese ? "重试" : "Retry" }

  func sendDetailHeader(clipTitle: String) -> String {
    let trimmed = clipTitle.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty {
      return isChinese ? "发送明细" : "Send Details"
    }
    return isChinese ? "发送明细 · \(trimmed)" : "Send · \(trimmed)"
  }

  func sendPillHeadline(for batch: KeyboardSendBatchState) -> String {
    switch batch.overall {
    case .connecting:
      return isChinese ? "正在连接设备…" : "Connecting devices…"
    case .sending:
      if batch.totalCount == 1, let only = batch.devices.first {
        return isChinese ? "正在发送至 \(only.name)…" : "Sending to \(only.name)…"
      }
      return isChinese
        ? "正在同步 \(batch.deliveredCount)/\(batch.totalCount)" : "Syncing \(batch.deliveredCount)/\(batch.totalCount)"
    case .delivered:
      if batch.totalCount == 1, let only = batch.devices.first {
        return isChinese ? "已发送至 \(only.name)" : "Sent to \(only.name)"
      }
      return isChinese ? "已同步至 \(batch.totalCount) 台设备" : "Synced to \(batch.totalCount) devices"
    case .partial:
      if batch.deliveredCount == 0 && batch.failedCount == 0 {
        return isChinese ? "已存入本机 · 设备离线" : "Saved locally · Offline"
      }
      let issue: String
      if batch.failedCount > 0 {
        issue = isChinese ? "\(batch.failedCount) 台失败" : "\(batch.failedCount) failed"
      } else {
        issue = isChinese ? "\(batch.offlineCount) 台离线" : "\(batch.offlineCount) offline"
      }
      return isChinese
        ? "已同步 \(batch.deliveredCount)/\(batch.totalCount) · \(issue)"
        : "Synced \(batch.deliveredCount)/\(batch.totalCount) · \(issue)"
    }
  }

  func sendDeviceStateLabel(_ state: KeyboardSendDeviceState) -> String {
    switch state {
    case .waiting: return isChinese ? "建连中…" : "Connecting…"
    case .sending(let pct):
      if let pct, pct > 0 { return "\(pct)%" }
      return isChinese ? "发送中…" : "Sending…"
    case .delivered: return isChinese ? "已送达 ✓" : "Delivered ✓"
    case .offline: return offline
    case .failed: return isChinese ? "发送失败" : "Failed"
    }
  }

  func toastReceivedAndCopied(from deviceName: String, isImage: Bool) -> String {
    if isChinese {
      return isImage
        ? "已收到来自 \(deviceName) 的图片并复制到剪贴板"
        : "已收到来自 \(deviceName) 的内容并复制到剪贴板"
    }
    return isImage
      ? "Image from \(deviceName) copied"
      : "Clip from \(deviceName) copied"
  }

  var emptyAllTitle: String { isChinese ? "暂无剪贴板记录" : "No Clipboard History" }
  var emptyPinnedTitle: String { isChinese ? "还没有置顶内容" : "No Pinned Clips" }
  var emptyLinksTitle: String { isChinese ? "暂无链接记录" : "No Links Yet" }
  var emptyImagesTitle: String { isChinese ? "暂无图片记录" : "No Images Yet" }
  var emptyAllMessage: String {
    isChinese
      ? "打开 Unic 或在其他设备复制文本、链接和图片后，会显示在这里。"
      : "Copy text, links, or images on your devices and open Unic to sync."
  }
  var emptyPinnedMessage: String {
    isChinese
      ? "长按任意剪贴卡片即可将其置顶，方便随时取用。"
      : "Long-press any clip to pin it for quick access."
  }
  var emptyLocalMessage: String {
    isChinese ? "打开 Unic，将文字或链接添加到历史记录。" : "Open Unic to add text or links to your history."
  }
  var emptyLocalPinnedMessage: String {
    isChinese ? "在 Unic 中置顶文字或链接后，即可在这里取用。" : "Pin text or links in Unic to find them here."
  }

  var errorTitle: String { isChinese ? "暂未读取到剪贴快照" : "Snapshot Unavailable" }
  var errorMessage: String {
    isChinese
      ? "请先打开一次 Unic 主应用完成同步，然后点按重试。"
      : "Open Unic once to refresh your clipboard snapshot, then retry."
  }
  var retryButton: String { isChinese ? "重试刷新" : "Retry" }

  func returnTitle(for type: UIReturnKeyType) -> String {
    switch type {
    case .go: return isChinese ? "前往" : "Go"
    case .google, .search, .yahoo: return isChinese ? "搜索" : "Search"
    case .join: return isChinese ? "加入" : "Join"
    case .next: return isChinese ? "下一项" : "Next"
    case .route: return isChinese ? "路线" : "Route"
    case .send: return isChinese ? "发送" : "Send"
    case .done: return isChinese ? "完成" : "Done"
    case .continue: return isChinese ? "继续" : "Continue"
    default: return isChinese ? "换行" : "Return"
    }
  }

  func relativeTime(fromMs createdAtMs: Int64, nowMs: Int64 = Int64(Date().timeIntervalSince1970 * 1000)) -> String {
    let diffSec = max(0, (nowMs - createdAtMs) / 1000)
    if diffSec < 60 { return isChinese ? "刚刚" : "Now" }
    let mins = diffSec / 60
    if mins < 60 { return isChinese ? "\(mins)分钟前" : "\(mins)m" }
    let hours = mins / 60
    if hours < 24 { return isChinese ? "\(hours)小时前" : "\(hours)h" }
    let days = hours / 24
    return isChinese ? "\(days)天前" : "\(days)d"
  }
}

/// Shared surface for the image preview, word picker and device list.
@MainActor
final class KeyboardSheet: UIView {
  static func styleButton(_ button: UIButton, primary: Bool) {
    button.translatesAutoresizingMaskIntoConstraints = false
    button.backgroundColor = primary ? KeyboardTheme.accent : KeyboardTheme.fill
    button.tintColor = primary ? KeyboardTheme.onAccent : .label
    button.setTitleColor(button.tintColor, for: .normal)
    button.titleLabel?.font = .systemFont(ofSize: 12.5, weight: .semibold)
    button.titleLabel?.adjustsFontSizeToFitWidth = true
    button.setPreferredSymbolConfiguration(.init(pointSize: 12.5, weight: .semibold), forImageIn: .normal)
    button.layer.cornerRadius = 11
    button.layer.cornerCurve = .continuous
  }

  func install(in host: UIView, content: UIView) {
    translatesAutoresizingMaskIntoConstraints = false
    backgroundColor = KeyboardTheme.glassOverlayBackground
    layer.cornerRadius = 18
    layer.cornerCurve = .continuous
    layer.borderWidth = 0.5
    layer.borderColor = KeyboardTheme.cardBorder.cgColor
    clipsToBounds = true
    host.addSubview(self)

    let blur = UIVisualEffectView(effect: UIBlurEffect(style: .systemThickMaterial))
    blur.frame = bounds
    blur.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    addSubview(blur)
    content.translatesAutoresizingMaskIntoConstraints = false
    addSubview(content)
    NSLayoutConstraint.activate([
      leadingAnchor.constraint(equalTo: host.leadingAnchor, constant: 6),
      trailingAnchor.constraint(equalTo: host.trailingAnchor, constant: -6),
      topAnchor.constraint(equalTo: host.topAnchor, constant: 6),
      bottomAnchor.constraint(equalTo: host.bottomAnchor, constant: -6),
      content.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 14),
      content.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -14),
      content.topAnchor.constraint(equalTo: topAnchor, constant: 12),
      content.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -12)
    ])
  }

  override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
    super.traitCollectionDidChange(previousTraitCollection)
    layer.borderColor = KeyboardTheme.cardBorder.cgColor
  }
}

extension KeyboardSuggestion {
  @MainActor
  func button(insert: @escaping () -> Void) -> UIButton {
    var config = UIButton.Configuration.plain()
    config.title = value
    config.image = UIImage(systemName: symbol, withConfiguration: UIImage.SymbolConfiguration(pointSize: 12))
    config.imagePadding = 4
    config.baseForegroundColor = KeyboardTheme.accent
    config.background.backgroundColor = KeyboardTheme.fill
    config.cornerStyle = .capsule
    config.imageColorTransformer = UIConfigurationColorTransformer { _ in KeyboardTheme.tintText }
    config.titleLineBreakMode = .byTruncatingTail
    config.contentInsets = NSDirectionalEdgeInsets(top: 7, leading: 6, bottom: 7, trailing: 6)
    config.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { attributes in
      var result = attributes
      result.font = .systemFont(ofSize: 13, weight: .medium)
      return result
    }
    let button = UIButton(configuration: config, primaryAction: UIAction { _ in insert() })
    button.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
    button.accessibilityLabel = value
    return button
  }
}
