import UIKit

extension KeyboardSendStatusPillView {
  // MARK: - Visual Helpers

  func dotColor(for state: KeyboardSendDeviceState) -> UIColor {
    switch state {
    case .waiting: return UIColor.systemGray3
    case .sending: return KeyboardTheme.tintText
    case .delivered: return KeyboardTheme.tintGreen
    case .offline: return KeyboardTheme.tintAmber
    case .failed: return UIColor.systemRed
    }
  }

  func stateTextColor(for state: KeyboardSendDeviceState) -> UIColor {
    switch state {
    case .waiting: return .secondaryLabel
    case .sending: return KeyboardTheme.tintText
    case .delivered: return KeyboardTheme.tintGreen
    case .offline: return KeyboardTheme.tintAmber
    case .failed: return UIColor.systemRed
    }
  }

  func symbolName(for deviceName: String) -> String {
    let lower = deviceName.lowercased()
    if lower.contains("ipad") { return "ipad" }
    if lower.contains("iphone") || lower.contains("phone") || lower.contains("android") || lower.contains("pixel") {
      return "iphone"
    }
    if lower.contains("macbook") || lower.contains("laptop") || lower.contains("book") {
      return "laptopcomputer"
    }
    return "desktopcomputer"
  }
}
