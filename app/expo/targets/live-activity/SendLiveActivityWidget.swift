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
      LockScreenTransferView(
        attributes: context.attributes,
        state: context.state
      )
      .activityBackgroundTint(Color(.secondarySystemBackground).opacity(0.92))
      .activitySystemActionForegroundColor(.primary)
    } dynamicIsland: { context in
      let tint = statusColor(for: context.state)
      return DynamicIsland {
        DynamicIslandExpandedRegion(.leading) {
          HStack(spacing: 6) {
            ExpandedLeadingRing(state: context.state)
            if !context.state.route.isEmpty {
              Text(routeBadgeText(for: context.state.route))
                .font(.caption2.weight(.bold))
                .foregroundStyle(.white.opacity(0.88))
                .padding(.horizontal, 7)
                .padding(.vertical, 2)
                .background(Color.white.opacity(0.16), in: Capsule())
            }
          }
        }

        DynamicIslandExpandedRegion(.trailing) {
          Text(trailingBadgeText(for: context.state))
            .font(.system(size: 14, weight: .bold, design: .monospaced))
            .foregroundStyle(tint)
            .contentTransition(.numericText())
        }

        DynamicIslandExpandedRegion(.center) {
          VStack(alignment: .leading, spacing: 2) {
            Text(context.state.targetSummary)
              .font(.subheadline.weight(.semibold))
              .lineLimit(1)
            Text(displaySubtitle(attributes: context.attributes, state: context.state))
              .font(.caption)
              .foregroundStyle(.secondary)
              .lineLimit(1)
          }
          .frame(maxWidth: .infinity, alignment: .leading)
        }

        DynamicIslandExpandedRegion(.bottom) {
          VStack(alignment: .leading, spacing: 6) {
            if !context.state.etaText.isEmpty {
              HStack {
                Text(statusCaption(for: context.state))
                  .font(.caption2)
                  .foregroundStyle(.secondary)
                Spacer()
                Text(context.state.etaText)
                  .font(.system(size: 11, weight: .medium, design: .monospaced))
                  .foregroundStyle(.secondary)
              }
            }
            ProgressView(value: clampedProgress(context.state.progress))
              .tint(tint)
          }
          .padding(.top, 4)
        }
      } compactLeading: {
        CompactLeadingBadge(state: context.state)
      } compactTrailing: {
        Text(trailingBadgeText(for: context.state))
          .font(.system(size: 12.5, weight: .bold, design: .monospaced))
          .monospacedDigit()
          .lineLimit(1)
          .minimumScaleFactor(0.8)
          .foregroundStyle(tint)
          .contentTransition(.numericText())
      } minimal: {
        CompactLeadingBadge(state: context.state)
      }
      .keylineTint(tint)
    }
  }
}

private struct ProgressRingBadge: View {
  let progress: Double
  let symbolName: String
  let symbolSize: CGFloat
  let symbolColor: Color
  let ringColor: Color
  let size: CGFloat
  let lineWidth: CGFloat

  var body: some View {
    let clamped = clampedProgress(progress)
    ZStack {
      Circle()
        .inset(by: lineWidth / 2)
        .stroke(ringColor.opacity(0.24), lineWidth: lineWidth)
      if clamped > 0 {
        Circle()
          .inset(by: lineWidth / 2)
          .trim(from: 0, to: clamped)
          .stroke(
            ringColor,
            style: StrokeStyle(lineWidth: lineWidth, lineCap: .round)
          )
          .rotationEffect(.degrees(-90))
      }
      Image(systemName: symbolName)
        .font(.system(size: symbolSize, weight: .bold))
        .foregroundStyle(symbolColor)
    }
    .frame(width: size, height: size)
  }
}

private struct CompactLeadingBadge: View {
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    if isActivePhase(state.phase) {
      ProgressRingBadge(
        progress: state.progress,
        symbolName: directionArrowSymbol(for: state.direction),
        symbolSize: 8.5,
        symbolColor: .white,
        ringColor: tint,
        size: 20,
        lineWidth: 2.2
      )
    } else {
      Image(systemName: statusSymbol(for: state))
        .font(.system(size: 14, weight: .semibold))
        .foregroundStyle(tint)
        .frame(width: 20, height: 20)
    }
  }
}

private struct ExpandedLeadingRing: View {
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    if isActivePhase(state.phase) {
      ProgressRingBadge(
        progress: state.progress,
        symbolName: directionArrowSymbol(for: state.direction),
        symbolSize: 11,
        symbolColor: tint,
        ringColor: tint,
        size: 28,
        lineWidth: 2.8
      )
    } else {
      Image(systemName: statusSymbol(for: state))
        .font(.system(size: 20, weight: .semibold))
        .foregroundStyle(tint)
        .frame(width: 28, height: 28)
    }
  }
}

private struct LockScreenTransferView: View {
  let attributes: SendActivityAttributes
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    VStack(alignment: .leading, spacing: 10) {
      HStack(spacing: 11) {
        ZStack {
          Circle()
            .fill(tint)
            .frame(width: 34, height: 34)
          Image(systemName: lockBadgeSymbol(for: state))
            .font(.system(size: 15, weight: .bold))
            .foregroundStyle(.white)
        }

        VStack(alignment: .leading, spacing: 2) {
          HStack(spacing: 6) {
            Text(state.targetSummary)
              .font(.subheadline.weight(.semibold))
              .lineLimit(1)
            if !state.route.isEmpty {
              Text(routeBadgeText(for: state.route))
                .font(.system(size: 10.5, weight: .bold))
                .foregroundStyle(routeTint(for: state.route))
                .padding(.horizontal, 6)
                .padding(.vertical, 1.5)
                .background(routeTint(for: state.route).opacity(0.16), in: RoundedRectangle(cornerRadius: 6))
            }
          }
          Text(displaySubtitle(attributes: attributes, state: state))
            .font(.system(size: 12, weight: .regular, design: .monospaced))
            .foregroundStyle(.secondary)
            .lineLimit(1)
        }

        Spacer(minLength: 8)

        Text(trailingBadgeText(for: state))
          .font(.system(size: 13.5, weight: .bold, design: .monospaced))
          .foregroundStyle(tint)
          .contentTransition(.numericText())
      }

      ProgressView(value: clampedProgress(state.progress))
        .tint(tint)
    }
    .padding(.horizontal, 16)
    .padding(.vertical, 15)
  }
}

private func isActivePhase(_ phase: String) -> Bool {
  phase == "preparing" || phase == "queued" || phase == "sending" || phase == "confirming"
}

private func clampedProgress(_ value: Double) -> Double {
  guard value.isFinite else { return 0 }
  return min(1, max(0, value))
}

private func directionArrowSymbol(for direction: String) -> String {
  switch direction {
  case "receive":
    return "arrow.down"
  case "both":
    return "arrow.up.arrow.down"
  default:
    return "arrow.up"
  }
}

private func lockBadgeSymbol(for state: SendActivityAttributes.ContentState) -> String {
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

private func statusSymbol(for state: SendActivityAttributes.ContentState) -> String {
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

private func statusColor(for state: SendActivityAttributes.ContentState) -> Color {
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

private func routeTint(for route: String) -> Color {
  switch route {
  case "p2p":
    return .green
  case "hybrid":
    return .purple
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
  case "lan_direct":
    return "LAN Direct"
  default:
    return route.uppercased()
  }
}

private func displaySubtitle(
  attributes: SendActivityAttributes,
  state: SendActivityAttributes.ContentState
) -> String {
  if !state.detailText.isEmpty {
    return state.detailText
  }
  return attributes.contentTitle
}

private func statusCaption(for state: SendActivityAttributes.ContentState) -> String {
  switch state.direction {
  case "receive":
    return "Receiving"
  case "both":
    return "Sending & receiving"
  default:
    return "End-to-end encrypted"
  }
}

private func trailingBadgeText(for state: SendActivityAttributes.ContentState) -> String {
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
