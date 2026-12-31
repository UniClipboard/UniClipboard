import SwiftUI

struct TransportPolicySection: View {
  @EnvironmentObject private var state: AppState
  private let channels = ["p2p", "cloud", "lan_direct"]
  private let defaults = ["enabled": false, "p2p": true, "cloud": true, "lan_direct": true]
  private var sync: Fields { state.settings["sync"] as? Fields ?? [:] }
  private var policy: [String: Bool] { sync["transport_policy"] as? [String: Bool] ?? defaults }
  private var enabled: Bool { policy["enabled"] == true }
  private var warning: Bool {
    enabled && policy["cloud"] == true && (sync["relay"] as? Fields)?["enabled"] as? Bool != true
  }
  private func label(_ key: String) -> String { ux("settings.developerTransport." + key) }
  private func name(_ channel: String) -> String { channel == "lan_direct" ? "lanDirect" : channel }
  private var summary: String {
    guard enabled else { return label("summaryDefault") }
    let active = channels.filter { policy[$0] == true }
    if active == ["cloud"] && warning { return label("summaryCloudDisabled") }
    return active.map { label(name($0) + "Short") }.joined(separator: " + ")
  }

  var body: some View {
    Section {
      LabeledContent(label("activeRoute"), value: summary).accessibilityIdentifier("developer-transport-status")
      toggle("enabled", "enable").accessibilityIdentifier("developer-transport-enabled")
      ForEach(channels, id: \.self) { key in
        toggle(key, name(key)).accessibilityIdentifier("developer-transport-" + (key == "lan_direct" ? "lan" : key))
      }
      Button(label("resetDefault")) { save(nil, false) }.accessibilityIdentifier("developer-transport-reset")
    } header: {
      Text(label("sectionTitle"))
    } footer: {
      VStack(alignment: .leading) {
        if warning { Text(label("cloudDisabledHint")).foregroundStyle(.orange) }
        Text(label("footer"))
      }
    }
  }

  private func toggle(_ key: String, _ title: String) -> some View {
    Toggle(isOn: Binding(get: { policy[key] == true }, set: { save(key, $0) })) {
      VStack(alignment: .leading, spacing: 3) {
        Text(label(title + "Title"))
        Text(label(title + "Description")).font(.footnote).foregroundStyle(.secondary)
      }
    }
  }

  private func save(_ key: String?, _ value: Bool) {
    let baseline = defaults, paths = channels
    if let key, key != "enabled", enabled, !value, !paths.contains(where: { $0 != key && policy[$0] == true }) {
      state.issue = label("atLeastOne")
      return
    }
    state.editSettings { root in
      guard var sync = root["sync"] as? Fields else { throw NativeFailure.malformed }
      var next = sync["transport_policy"] as? [String: Bool] ?? baseline
      if let key { next[key] = value } else { next = baseline }
      if next["enabled"] == true && !paths.contains(where: { next[$0] == true }) {
        guard key == "enabled" else { throw NativeFailure.malformed }
        next = baseline
        next["enabled"] = true
      }
      sync["transport_policy"] = next
      root["sync"] = sync
    }
  }
}

struct SmoothnessSection: View {
  @EnvironmentObject private var state: AppState
  @State private var snapshot = Fields()
  private func label(_ key: String) -> String { ux("settings.developerSmoothness." + key) }
  private func value(_ source: Fields, _ key: String) -> String {
    (source[key] as? NSNumber)?.stringValue ?? "—"
  }

  var body: some View {
    Section {
      if let overall = snapshot["overall"] as? Fields {
        LabeledContent(
          label("refreshRate"),
          value: value(snapshot, "refresh_rate_hz") + " Hz · " + value(snapshot, "frame_budget_ms") + " ms"
        )
          .accessibilityIdentifier("developer-smoothness-refresh-rate")
        LabeledContent(label("hitchRatio"), value: value(overall, "hitch_time_ratio_ms_per_sec") + " ms/s")
          .accessibilityIdentifier("developer-smoothness-hitch")
        LabeledContent(label("jankyFrames"), value: value(overall, "janky_pct") + "%")
          .accessibilityIdentifier("developer-smoothness-janky")
        LabeledContent(
          label("framePercentiles"), value: value(overall, "p95_ms") + " / " + value(overall, "p99_ms") + " ms"
        )
          .accessibilityIdentifier("developer-smoothness-percentiles")
        LabeledContent(label("frozenFrames"), value: value(overall, "frozen_frames"))
          .accessibilityIdentifier("developer-smoothness-frozen")
      } else { Text(label("unavailable")) }
      Button(label("refresh")) { update() }.accessibilityIdentifier("developer-smoothness-refresh")
      Button(label("reset")) { state.host.smoothnessMonitor.reset(); update() }
        .accessibilityIdentifier("developer-smoothness-reset")
    } header: { Text(label("sectionTitle")) } footer: { Text(label("footer")) }
    .onAppear { update() }
    if let screens = snapshot["screens"] as? [String: Fields] {
      Section(label("perScreen")) {
        ForEach(screens.keys.sorted(), id: \.self) { name in
          let data = screens[name] ?? [:]
          LabeledContent(
            name, value: value(data, "hitch_time_ratio_ms_per_sec") + " ms/s · " + value(data, "janky_pct") + "%"
          )
            .accessibilityIdentifier("developer-smoothness-screen-" + name)
        }
      }
    }
  }

  private func update() { snapshot = (try? object(state.host.smoothnessMonitor.snapshotJSON())) ?? [:] }
}
