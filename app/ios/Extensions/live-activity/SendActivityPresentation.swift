import ActivityKit
import SwiftUI
import WidgetKit

func isActivePhase(_ phase: String) -> Bool {
  phase == "preparing" || phase == "queued" || phase == "sending" || phase == "confirming"
}

func clampedProgress(_ value: Double) -> Double {
  guard value.isFinite else { return 0 }
  return min(1, max(0, value))
}

func directionArrowSymbol(for direction: String) -> String {
  switch direction {
  case "receive":
    return "arrow.down"
  case "both":
    return "arrow.up.arrow.down"
  default:
    return "arrow.up"
  }
}

func lockBadgeSymbol(for state: SendActivityAttributes.ContentState) -> String {
  switch state.phase {
  case "success":
    return "checkmark"
  case "relay_stored":
    return "icloud.and.arrow.up"
  case "failed", "unconfirmed":
    return "exclamationmark"
  default:
    return directionArrowSymbol(for: state.direction)
  }
}

func statusSymbol(for state: SendActivityAttributes.ContentState) -> String {
  switch state.phase {
  case "success":
    return "checkmark.circle.fill"
  case "relay_stored":
    return "icloud.and.arrow.up.fill"
  case "failed", "unconfirmed":
    return "exclamationmark.circle.fill"
  default:
    return state.direction == "receive" ? "arrow.down.circle.fill" : "arrow.up.circle.fill"
  }
}

func statusColor(for state: SendActivityAttributes.ContentState) -> Color {
  switch state.phase {
  case "success":
    return .green
  case "relay_stored":
    return .blue
  case "failed", "unconfirmed":
    return .red
  default:
    return state.direction == "receive" ? .green : .blue
  }
}

func routeTint(for route: String) -> Color {
  switch route {
  case "p2p":
    return .green
  case "hybrid":
    return .purple
  default:
    return .blue
  }
}

func routeSymbol(for route: String) -> String {
  switch route {
  case "lan_direct":
    return "wifi"
  case "p2p":
    return "bolt.horizontal.fill"
  case "relay":
    return "icloud.fill"
  case "hybrid":
    return "arrow.triangle.branch"
  default:
    return "network"
  }
}

func routeBadgeText(for route: String) -> String {
  switch route {
  case "p2p":
    return "P2P"
  case "relay":
    return "Relay"
  case "hybrid":
    return "Hybrid"
  case "lan_direct":
    return "LAN Direct"
  default:
    return route.uppercased()
  }
}

func displaySubtitle(
  attributes: SendActivityAttributes,
  state: SendActivityAttributes.ContentState
) -> String {
  if !state.detailText.isEmpty {
    return state.detailText
  }
  return attributes.contentTitle
}

func trailingBadgeText(for state: SendActivityAttributes.ContentState) -> String {
  switch state.phase {
  case "success":
    if state.direction == "receive" {
      return "Saved"
    }
    return state.targetCount > 1 ? "\(state.succeededCount)/\(state.targetCount)" : "Sent"
  case "relay_stored":
    return "Relay"
  case "failed", "unconfirmed":
    return "Failed"
  default:
    return "\(Int((clampedProgress(state.progress) * 100).rounded()))%"
  }
}
