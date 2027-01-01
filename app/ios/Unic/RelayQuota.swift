import SwiftUI

struct RelayQuota: Equatable {
  let used, limit, remaining: Int64
  let reset: String

  init(_ data: Fields) throws {
    guard let total = data["quota_bytes"] as? Int64, let amount = data["used_bytes"] as? Int64 else {
      throw NativeFailure.malformed
    }
    limit = max(0, total)
    used = max(0, amount)
    remaining = max(0, data["remaining_bytes"] as? Int64 ?? (limit - used))
    reset = data["period_end"] as? String ?? ""
  }

  var fraction: Double { limit > 0 ? min(1, Double(used) / Double(limit)) : 0 }
  var exhausted: Bool { limit > 0 && (remaining == 0 || used >= limit) }
  var warning: Bool { fraction >= 0.8 }
  var color: Color { exhausted ? .red : warning ? .orange : .blue }
  var percentage: String {
    if fraction > 0 && fraction < 0.01 { return "<1%" }
    return formatted(fraction * 100, digits: 1) + "%"
  }

  private func formatted(_ value: Double, digits: Int) -> String {
    value.formatted(.number.locale(Locale(identifier: "en_US_POSIX")).grouping(.never)
      .precision(.fractionLength(0...digits)).rounded(rule: .toNearestOrAwayFromZero))
  }

  func bytes(_ count: Int64) -> String {
    let units = ["B", "KB", "MB", "GB", "TB"]
    var amount = Double(count)
    var index = 0
    while amount >= 1024 && index < units.count - 1 {
      amount /= 1024
      index += 1
    }
    return formatted(amount, digits: amount >= 100 ? 0 : 2) + " " + units[index]
  }

  func resetTime(_ locale: Locale) -> String {
    guard !reset.isEmpty else { return "—" }
    let parser = ISO8601DateFormatter()
    let date = parser.date(from: reset)
    parser.formatOptions.insert(.withFractionalSeconds)
    guard let instant = date ?? parser.date(from: reset) else { return reset }
    let formatter = DateFormatter()
    formatter.locale = locale
    if locale.identifier.hasPrefix("zh") {
      formatter.dateFormat = "M 月 d 日 HH:mm"
    } else {
      formatter.setLocalizedDateFormatFromTemplate("MMMdHHmm")
    }
    return formatter.string(from: instant)
  }
}

struct QuotaMeter: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @Environment(\.locale) private var locale
  let quota: RelayQuota
  let cached: Bool
  private func label(_ key: String, _ args: [String: String] = [:]) -> String {
    ux("settings.live.relayQuota" + key, args)
  }
  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
        : AnyLayout(HStackLayout(alignment: .firstTextBaseline))
      row {
        Text(quota.bytes(quota.used)).font(.title3.bold())
        Text(label("UsedShort")).foregroundStyle(.secondary)
        Spacer(minLength: 0)
        Text(label("CapPct", ["quota": quota.bytes(quota.limit), "pct": quota.percentage]))
          .multilineTextAlignment(.trailing).foregroundStyle(.secondary)
      }.font(.footnote)
      ProgressView(value: quota.fraction).tint(quota.color)
      row {
        Text(label("Remaining", ["remaining": quota.bytes(quota.remaining)]))
        Spacer(minLength: 4)
        Text(label("ResetShort", ["reset": quota.resetTime(locale)])).multilineTextAlignment(.trailing)
      }.foregroundStyle(.secondary)
      if cached {
        Text(label("CachedError")).foregroundStyle(.orange)
      } else if quota.exhausted || quota.warning {
        Text(label(quota.exhausted ? "ExhaustedHint" : "WarningHint")).foregroundStyle(quota.color)
      }
    }.font(.caption).monospacedDigit().padding(.vertical, 4).accessibilityElement(children: .combine)
      .accessibilityIdentifier("relay-quota-meter")
  }
}
