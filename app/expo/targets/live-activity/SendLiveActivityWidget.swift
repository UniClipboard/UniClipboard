import ActivityKit
import SwiftUI
import WidgetKit

@main
struct UniClipboardLiveActivityBundle: WidgetBundle {
  var body: some Widget {
    SendLiveActivityWidget()
  }
}

struct SendLiveActivityWidget: Widget {
  var body: some WidgetConfiguration {
    ActivityConfiguration(for: SendActivityAttributes.self) { context in
      LockScreenSendView(
        attributes: context.attributes,
        state: context.state
      )
      .activityBackgroundTint(Color(.secondarySystemBackground).opacity(0.92))
      .activitySystemActionForegroundColor(.primary)
    } dynamicIsland: { context in
      DynamicIsland {
        DynamicIslandExpandedRegion(.leading) {
          HStack(spacing: 6) {
            Image(systemName: statusSymbol(for: context.state.phase))
              .font(.system(size: 18, weight: .semibold))
              .foregroundStyle(statusColor(for: context.state.phase))
            if !context.state.route.isEmpty {
              Text(routeBadgeText(for: context.state.route))
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.secondary)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(Color.white.opacity(0.14), in: Capsule())
            }
          }
        }

        DynamicIslandExpandedRegion(.trailing) {
          Text(trailingBadgeText(for: context.state))
            .font(.system(size: 13.5, weight: .bold, design: .monospaced))
            .foregroundStyle(statusColor(for: context.state.phase))
        }

        DynamicIslandExpandedRegion(.center) {
          VStack(alignment: .leading, spacing: 2) {
            Text(context.state.targetSummary)
              .font(.subheadline.weight(.semibold))
              .lineLimit(1)
            Text(context.attributes.contentTitle)
              .font(.caption)
              .foregroundStyle(.secondary)
              .lineLimit(1)
          }
          .frame(maxWidth: .infinity, alignment: .leading)
        }

        DynamicIslandExpandedRegion(.bottom) {
          ProgressView(value: clampedProgress(context.state.progress))
            .tint(statusColor(for: context.state.phase))
            .padding(.top, 4)
        }
      } compactLeading: {
        CompactLeadingBadge(state: context.state)
      } compactTrailing: {
        Text(trailingBadgeText(for: context.state))
          .font(.system(size: 12, weight: .semibold, design: .monospaced))
          .foregroundStyle(statusColor(for: context.state.phase))
          .contentTransition(.numericText())
      } minimal: {
        CompactLeadingBadge(state: context.state)
      }
      .keylineTint(statusColor(for: context.state.phase))
    }
  }
}

private struct CompactLeadingBadge: View {
  let state: SendActivityAttributes.ContentState

  var body: some View {
    if isActivePhase(state.phase) {
      Gauge(value: clampedProgress(state.progress), in: 0...1) {
        Image(systemName: "arrow.up")
          .font(.system(size: 8, weight: .bold))
      }
      .gaugeStyle(.accessoryCircularCapacity)
      .tint(.blue)
      .scaleEffect(0.62)
      .frame(width: 20, height: 20)
    } else {
      Image(systemName: statusSymbol(for: state.phase))
        .font(.system(size: 14, weight: .semibold))
        .foregroundStyle(statusColor(for: state.phase))
    }
  }
}

private struct LockScreenSendView: View {
  let attributes: SendActivityAttributes
  let state: SendActivityAttributes.ContentState

  var body: some View {
    VStack(alignment: .leading, spacing: 10) {
      HStack(spacing: 10) {
        Image(systemName: statusSymbol(for: state.phase))
          .font(.system(size: 20, weight: .semibold))
          .foregroundStyle(statusColor(for: state.phase))

        VStack(alignment: .leading, spacing: 2) {
          Text(state.targetSummary)
            .font(.subheadline.weight(.semibold))
            .lineLimit(1)
          Text(attributes.contentTitle)
            .font(.caption)
            .foregroundStyle(.secondary)
            .lineLimit(1)
        }

        Spacer(minLength: 8)

        Text(trailingBadgeText(for: state))
          .font(.system(size: 13, weight: .bold, design: .monospaced))
          .foregroundStyle(statusColor(for: state.phase))
      }

      ProgressView(value: clampedProgress(state.progress))
        .tint(statusColor(for: state.phase))
    }
    .padding(14)
  }
}

private func isActivePhase(_ phase: String) -> Bool {
  phase == "preparing" || phase == "queued" || phase == "sending" || phase == "confirming"
}

private func clampedProgress(_ value: Double) -> Double {
  guard value.isFinite else { return 0 }
  return min(1, max(0, value))
}

private func statusSymbol(for phase: String) -> String {
  switch phase {
  case "success":
    return "checkmark.circle.fill"
  case "relay_stored":
    return "icloud.and.arrow.up.fill"
  case "failed", "unconfirmed":
    return "exclamationmark.circle.fill"
  default:
    return "arrow.up.circle.fill"
  }
}

private func statusColor(for phase: String) -> Color {
  switch phase {
  case "success":
    return .green
  case "relay_stored":
    return .blue
  case "failed", "unconfirmed":
    return .red
  default:
    return .blue
  }
}

private func routeBadgeText(for route: String) -> String {
  switch route {
  case "p2p":
    return "P2P"
  case "relay":
    return "Relay"
  case "hybrid":
    return "Hybrid"
  default:
    return route.uppercased()
  }
}

private func trailingBadgeText(for state: SendActivityAttributes.ContentState) -> String {
  switch state.phase {
  case "success":
    return state.targetCount > 1 ? "\(state.succeededCount)/\(state.targetCount)" : "Sent"
  case "relay_stored":
    return "Relay"
  case "failed", "unconfirmed":
    return "Failed"
  default:
    return "\(Int((clampedProgress(state.progress) * 100).rounded()))%"
  }
}
