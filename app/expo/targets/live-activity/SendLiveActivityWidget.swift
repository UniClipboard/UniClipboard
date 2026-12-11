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
          ExpandedLeadingBadge(state: context.state)
            .padding(.leading, 4)
            .padding(.top, 2)
        }

        DynamicIslandExpandedRegion(.trailing) {
          ExpandedTrailingMetric(state: context.state)
            .padding(.trailing, 4)
            .padding(.top, 2)
        }

        DynamicIslandExpandedRegion(.bottom) {
          ExpandedBottomContent(
            attributes: context.attributes,
            state: context.state
          )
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

private struct ExpandedLeadingBadge: View {
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    Group {
      if isActivePhase(state.phase) {
        let clamped = clampedProgress(state.progress)
        ZStack {
          Circle()
            .fill(tint.opacity(0.14))
          Circle()
            .inset(by: 1.5)
            .stroke(tint.opacity(0.22), lineWidth: 3)
          if clamped > 0 {
            Circle()
              .inset(by: 1.5)
              .trim(from: 0, to: max(clamped, 0.02))
              .stroke(
                tint,
                style: StrokeStyle(lineWidth: 3, lineCap: .round)
              )
              .rotationEffect(.degrees(-90))
          }
          Image(systemName: directionArrowSymbol(for: state.direction))
            .font(.system(size: 13, weight: .bold))
            .foregroundStyle(tint)
        }
        .frame(width: 36, height: 36)
      } else {
        ZStack {
          Circle()
            .fill(tint.opacity(0.18))
          Circle()
            .inset(by: 0.75)
            .stroke(tint.opacity(0.36), lineWidth: 1.5)
          Image(systemName: lockBadgeSymbol(for: state))
            .font(.system(size: 15, weight: .bold))
            .foregroundStyle(tint)
        }
        .frame(width: 36, height: 36)
      }
    }
    .fixedSize()
  }
}

private struct ExpandedTrailingMetric: View {
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    Group {
      if isActivePhase(state.phase) {
        Text(trailingBadgeText(for: state))
          .font(.system(size: 22, weight: .bold, design: .rounded))
          .monospacedDigit()
          .foregroundStyle(tint)
          .contentTransition(.numericText())
          .lineLimit(1)
      } else {
        Text(trailingBadgeText(for: state))
          .font(.system(size: 13, weight: .semibold, design: .rounded))
          .foregroundStyle(tint)
          .padding(.horizontal, 10)
          .padding(.vertical, 5)
          .background(tint.opacity(0.18), in: Capsule())
          .lineLimit(1)
      }
    }
    .frame(height: 36, alignment: .trailing)
    .fixedSize()
  }
}

private struct ExpandedBottomContent: View {
  let attributes: SendActivityAttributes
  let state: SendActivityAttributes.ContentState

  var body: some View {
    let tint = statusColor(for: state)
    VStack(alignment: .leading, spacing: 10) {
      VStack(alignment: .leading, spacing: 4) {
        HStack(alignment: .center, spacing: 8) {
          Text(state.targetSummary)
            .font(.system(size: 16, weight: .semibold))
            .foregroundStyle(.white)
            .lineLimit(1)
            .truncationMode(.tail)
          Spacer(minLength: 4)
          if !state.route.isEmpty {
            RoutePillBadge(route: state.route)
          }
        }

        HStack(alignment: .firstTextBaseline, spacing: 8) {
          Text(displaySubtitle(attributes: attributes, state: state))
            .font(.system(size: 12.5, weight: .medium))
            .monospacedDigit()
            .foregroundStyle(.white.opacity(0.68))
            .lineLimit(1)
            .truncationMode(.tail)
          if !state.etaText.isEmpty {
            Spacer(minLength: 6)
            Text(state.etaText)
              .font(.system(size: 12, weight: .medium))
              .monospacedDigit()
              .foregroundStyle(.white.opacity(0.52))
              .lineLimit(1)
              .fixedSize()
          }
        }
      }

      ExpandedProgressBar(
        progress: state.progress,
        tint: tint
      )
    }
    .padding(.horizontal, 6)
    .padding(.top, 6)
    .padding(.bottom, 4)
  }
}

private struct RoutePillBadge: View {
  let route: String

  var body: some View {
    let tint = routeTint(for: route)
    HStack(spacing: 3.5) {
      Image(systemName: routeSymbol(for: route))
        .font(.system(size: 9.5, weight: .bold))
      Text(routeBadgeText(for: route))
        .font(.system(size: 11, weight: .semibold))
    }
    .foregroundStyle(tint)
    .padding(.horizontal, 7.5)
    .padding(.vertical, 3)
    .background(tint.opacity(0.16), in: Capsule())
    .lineLimit(1)
    .fixedSize()
  }
}

private struct ExpandedProgressBar: View {
  let progress: Double
  let tint: Color

  var body: some View {
    let clamped = clampedProgress(progress)
    GeometryReader { proxy in
      let width = proxy.size.width
      let fillWidth = clamped > 0 ? max(6, width * clamped) : 0
      ZStack(alignment: .leading) {
        Capsule()
          .fill(Color.white.opacity(0.14))
        if fillWidth > 0 {
          Capsule()
            .fill(
              LinearGradient(
                colors: [tint.opacity(0.84), tint],
                startPoint: .leading,
                endPoint: .trailing
              )
            )
            .frame(width: min(width, fillWidth))
        }
      }
    }
    .frame(height: 6)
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

private func routeSymbol(for route: String) -> String {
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
