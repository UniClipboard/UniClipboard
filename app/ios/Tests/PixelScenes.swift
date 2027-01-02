#if UNIC_UI_GATE && targetEnvironment(simulator)
import Combine
import SwiftUI
import UnicCore

extension View {
  @MainActor func pixelCommand(_ route: String, perform: @escaping (Bool) -> Void) -> some View {
    onReceive(PixelScenes.shared.command) { key, show in
      if key == route { perform(show) }
    }
  }
}

// Each marker belongs to the SwiftUI subtree it describes. Never export labels,
// model IDs, values from text fields or native object addresses.
struct PixelAnchor: UIViewRepresentable {
  enum Role: String { case page, clock, card, toggle, image, list, action, status, navigation }
  let role: Role
  let name: String
  let value: Bool?

  init(_ role: Role, _ name: String, value: Bool? = nil) {
    self.role = role
    self.name = name
    self.value = value
  }

  final class Node: UIView {
    var controlEnabled = true
  }

  func makeUIView(context: Context) -> Node {
    let view = Node()
    view.isUserInteractionEnabled = false
    view.accessibilityElementsHidden = true
    PixelScenes.shared.register(view, self)
    return view
  }

  func updateUIView(_ view: Node, context: Context) {
    view.controlEnabled = context.environment.isEnabled
    PixelScenes.shared.update(view, self)
  }

  static func dismantleUIView(_ view: Node, coordinator: ()) {
    PixelScenes.shared.remove(view)
  }
}

@MainActor
final class PixelScenes {
  static let shared = PixelScenes()
  let open = PassthroughSubject<String, Never>()
  var subscriptions = 0
  var reads = 0
  static let peer = Peer(id: "sample", trust: "pending", fingerprint: "sample", revision: 1,
    name: "Sample", reportedName: nil, lanRequestId: "sample", lanRequestSent: false, lanRequestRestore: nil,
    lanRequestExpiresMs: nil, deviceInfo: nil, bindings: nil)
  static let account = CloudAccount(signedIn: true, reauthRequired: nil, email: nil, account: "Sample",
    cloudUrl: nil, signedInAtMs: nil)
  let command = PassthroughSubject<(String, Bool), Never>()
  let enabled = ProcessInfo.processInfo.arguments.contains("-unic-pixel-scenes")
  private var started = false
  private var serial = 0
  private var anchors: [ObjectIdentifier: (PixelAnchor.Node, PixelAnchor, Int)] = [:]
  private var switches: [String: [Bool]] = [:]
  private var records: [Fields] = []
  private var moves: [Fields] = []
  private let directory = FileManager.default.temporaryDirectory.appendingPathComponent("pixel-scenes")

  func register(_ view: PixelAnchor.Node, _ anchor: PixelAnchor) {
    guard enabled else { return }
    serial += 1
    anchors[ObjectIdentifier(view)] = (view, anchor, serial)
  }

  func update(_ view: UIView, _ anchor: PixelAnchor) {
    guard enabled, let value = anchor.value else { return }
    switches[anchor.name, default: []].append(value)
  }

  func remove(_ view: UIView) { anchors.removeValue(forKey: ObjectIdentifier(view)) }

  private func visible(_ name: String) -> UIView? {
    anchors.values.first { $0.1.name == name && $0.0.window != nil }?.0
  }

  private func wait(_ name: String) async throws -> UIView {
    for _ in 0..<300 {
      if let view = visible(name), !view.bounds.isEmpty { return view }
      try await Task.sleep(for: .milliseconds(50))
    }
    throw Failure.missing(name)
  }

  private enum Failure: Error { case missing(String), capture }

  private func sample() -> Fields {
    let regions: [Fields] = anchors.values.compactMap { view, anchor, token in
      guard let window = view.window, !view.bounds.isEmpty else { return nil }
      let frame = view.convert(view.bounds, to: window)
      let scale = window.screen.scale
      return ["name": anchor.name, "role": anchor.role.rawValue, "token": token, "enabled": view.controlEnabled,
              "bounds": [frame.minX, frame.minY, frame.maxX, frame.maxY].map { Int(($0 * scale).rounded()) }]
    }
    return ["regions": regions, "reads": reads, "subscriptions": subscriptions]
  }

  private func capture(_ file: String) throws {
    guard let window = visible("shell")?.window ?? visible("welcome")?.window ?? visible("zoom")?.window else { throw Failure.capture }
    let renderer = UIGraphicsImageRenderer(bounds: window.bounds)
    var complete = false
    let data = renderer.pngData { _ in
      complete = window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
    }
    guard complete else { throw Failure.capture }
    try data.write(to: directory.appendingPathComponent(file + ".png"))
  }

  // Sample from before the action, including frames where the destination
  // has not attached yet. Keep full-resolution stills for pixel comparisons.
  private var traces: [String: [Fields]] = [:]
  private var frames: [UIImage] = []
  private var link: CADisplayLink?
  private var track = ""
  private var target = ""
  private var startTime = 0.0
  private let tile = CGSize(width: 96, height: 208)
  private lazy var renderer: UIGraphicsImageRenderer = {
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    return UIGraphicsImageRenderer(size: tile, format: format)
  }()

  private func begin(_ name: String, target: String) {
    self.target = target
    track = name
    startTime = CACurrentMediaTime()
    traces[name] = []
    link = CADisplayLink(target: self, selector: #selector(tick))
    link?.add(to: .main, forMode: .common)
    tick()
  }

  @objc private func tick() {
    guard let window = visible("shell")?.window ?? visible("welcome")?.window ?? visible("zoom")?.window,
          frames.count < 256 else { return }
    var observation: Fields = ["ms": (CACurrentMediaTime() - startTime) * 1000]
    if let view = visible(target), !view.bounds.isEmpty {
      let layer = view.layer.presentation() ?? view.layer
      let rect = layer.convert(layer.bounds, to: window.layer.presentation() ?? window.layer)
      observation["rect"] = [rect.minX, rect.minY, rect.width, rect.height]
    }
    if target == "settings-diagnostics" {
      observation["capture"] = captureState()
    }
    var complete = false
    let frame = renderer.image { context in
      context.cgContext.scaleBy(x: tile.width / window.bounds.width, y: tile.height / window.bounds.height)
      complete = window.drawHierarchy(in: window.bounds, afterScreenUpdates: false)
    }
    observation["complete"] = complete
    frames.append(frame)
    traces[track, default: []].append(observation)
  }

  private func end() throws {
    link?.invalidate()
    link = nil
    tick()
    defer { frames.removeAll() }
    guard !frames.isEmpty, frames.count < 256 else { throw Failure.missing(track) }
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    let size = CGSize(width: tile.width * 8, height: tile.height * CGFloat((frames.count + 7) / 8))
    let data = UIGraphicsImageRenderer(size: size, format: format).pngData { _ in
      for (index, image) in frames.enumerated() {
        image.draw(at: CGPoint(x: CGFloat(index % 8) * tile.width, y: CGFloat(index / 8) * tile.height))
      }
    }
    try data.write(to: directory.appendingPathComponent(track + ".png"))
  }

  // Only the explicitly driven read pauses. A concurrent background refresh
  // must never consume the observation or wait on the driver.
  @TaskLocal static var pendingRoute: String?
  private var inflight: Fields?

  func beforeApply(_ route: String) async throws {
    try await Task.sleep(for: .milliseconds(100))
    try capture(route + "-inflight")
    inflight = sample()
  }

  private var holding = false
  private var result: Bool?
  private var delayed: [Fields] = []

  func delayDiagnostics(active: Bool) async throws {
    guard enabled && holding else { return }
    result = active
    while holding { try await Task.sleep(for: .milliseconds(16)) }
  }

  private func captureState() -> [String] {
    ["capture-start", "capture-stop", "capture-loading", "capture-ready"].filter { visible($0) != nil }
  }

  private func inspectLoad() async throws {
    for _ in 0..<300 {
      if result != nil { break }
      try await Task.sleep(for: .milliseconds(50))
    }
    guard result != nil else { throw Failure.missing("diagnostics-result") }
    for index in 0..<2 {
      try capture("load-\(index)")
      delayed.append(sample())
      try await Task.sleep(for: .milliseconds(200))
    }
    holding = false
    _ = try await wait("capture-ready")
    try capture("load-2")
    delayed.append(sample())
  }

  // Exercise real controls in the disposable profile. Never synthesize approval,
  // network exposure, sign-in, telemetry consent, uploads or destructive actions.
  private var interactions: [Fields] = []
  private var pendingAction: String?
  var draftVerified = false
  private var rejectRead = false

  private var buttonStates: [String: [Fields]] = [:]
}

extension PixelScenes {
  func capturePendingAction() async throws {
    guard let name = pendingAction else { return }
    try await Task.sleep(for: .milliseconds(180))
    try capture(name + "-pending")
    pendingAction = nil
  }

  // These state fixtures exercise rendering only. No account or report request is sent.
  private func exerciseButtonState(_ name: String) async throws {
    command.send((name + "-fixture", true))
    _ = try await wait(name + "-action")
    for phase in ["before", "pending", "restored"] {
      if phase != "before" { command.send((name + "-action", phase == "pending")) }
      try await Task.sleep(for: .milliseconds(700))
      try capture(name + "-" + phase)
      buttonStates[name, default: []].append(sample())
      if phase == "pending" {
        command.send((name + "-wait", true))
        try await Task.sleep(for: .milliseconds(750))
        try capture(name + "-wait")
        command.send((name + "-wait", false))
        try await Task.sleep(for: .milliseconds(550))
      }
    }
    command.send((name + "-fixture", false))
    try await Task.sleep(for: .milliseconds(400))
  }

  // Read back independently of UISwitch.setOn. A disconnected or misordered
  // binding must fail even if UIKit still displays the requested value.
  private func confirmed(_ route: String, _ key: String, _ state: AppState) async throws -> Bool? {
    if route == "settings-keyboard" {
      let prefs = try await state.host.keyboardPreferences()
      return ["auto": prefs.autoSyncEnabled, "sound": prefs.soundEnabled, "haptic": prefs.hapticEnabled][key]
    }
    return try await state.host.withEngine { engine -> Bool? in
      if route == "settings-externalAccess" {
        let config = try object(callGoString { engine.externalAccess("status", error: $0) })
        return config[key == "enabled" ? key : "allow_" + key] as? Bool
      }
      let snapshot = try object(callGoString { engine.getState($0) })
      guard let settings = snapshot["settings"] as? Fields,
            let values = settings["value"] as? Fields else { return nil }
      if route == "settings-history" {
        guard let history = values["history"] as? Fields else { return nil }
        if key == "cleanup" { return history["auto_cleanup"] as? Bool }
        return (history["excluded_tags"] as? [String] ?? []).contains(key)
      }
      guard let sync = values["sync"] as? Fields else { return nil }
      if route == "settings-developer" {
        let policy = sync["transport_policy"] as? Fields
        return policy?[key == "lan" ? "lan_direct" : key] as? Bool ?? true
      }
      return sync[key == "on-restore" ? "on_restore" : key] as? Bool
    }
  }

  private func controls(_ view: UIView) -> [UISwitch] {
    guard !view.isHidden, view.alpha > 0 else { return [] }
    if let toggle = view as? UISwitch { return [toggle] }
    return view.subviews.flatMap(controls)
  }

  private func switchesOnPage(_ window: UIWindow) -> [UISwitch] {
    func box(_ view: UIView) -> CGRect { view.convert(view.bounds, to: window) }
    return controls(window).filter { window.bounds.contains(box($0)) }.sorted { box($0).minY < box($1).minY }
  }

  private func preferenceKeys(_ route: String) -> [String] {
    switch route {
    case "settings-externalAccess": return ["enabled", "read", "write"]
    case "settings-keyboard": return ["auto", "sound", "haptic"]
    case "settings-sync": return ["enabled", "on-restore", "files", "introductions"]
    case "settings-developer": return ["p2p", "cloud", "lan"]
    case "settings-history": return ["cleanup", "starred", "pinned"]
    default: return []
    }
  }

  private func exerciseControls(_ route: String, state: AppState) async throws {
    guard let window = visible("shell")?.window else { throw Failure.capture }
    let names = preferenceKeys(route)
    guard !names.isEmpty else { return }
    var scroll: UIScrollView?
    let originalOffset: CGPoint?
    if route == "settings-keyboard" {
      var ancestor = controls(window).first?.superview
      while let view = ancestor {
        if let list = view as? UIScrollView { scroll = list; break }
        ancestor = view.superview
      }
      guard let scroll else { throw Failure.missing(route + "-scroll") }
      originalOffset = scroll.contentOffset
      let bottom = scroll.contentSize.height - scroll.bounds.height + scroll.adjustedContentInset.bottom
      scroll.setContentOffset(CGPoint(x: 0, y: max(scroll.contentOffset.y, bottom)), animated: false)
      try await Task.sleep(for: .milliseconds(900))
    } else { originalOffset = nil }
    let toggles = switchesOnPage(window)
    let offset = route == "settings-developer" ? 1 : 0
    let extra = ["settings-externalAccess", "settings-sync"].contains(route) ? 1 : offset
    guard toggles.count == names.count + extra else {
      throw Failure.missing(route + "-controls-" + String(toggles.count))
    }
    if route == "settings-externalAccess" && (toggles[0].isOn || toggles[3].isOn) {
      throw Failure.missing("expected closed loopback")
    }
    if offset == 1 && toggles[0].isOn { throw Failure.missing("expected default routing") }
    for (position, key) in names.enumerated() {
      let index = position + offset
      try await exerciseSwitch(route, key, index, toggles, state)
    }
    if route == "settings-keyboard" || route == "settings-externalAccess" {
      try await exercisePair(route, names, window, state)
    }
    if route == "settings-externalAccess" {
      try await exerciseDraft()
      try await exerciseSaveFailure(window, state)
    }
    if let originalOffset { scroll?.setContentOffset(originalOffset, animated: false) }
  }

  func checkPermissionWrite(_ key: String?) throws {
    if rejectRead && key == "allow_read" {
      rejectRead = false
      throw CocoaError(.fileWriteNoPermission)
    }
  }

  private func exerciseSaveFailure(_ window: UIWindow, _ state: AppState) async throws {
    let route = "settings-externalAccess"
    let controls = switchesOnPage(window)
    guard controls.count == 4, !controls[0].isOn, !controls[3].isOn,
          controls[1].isOn, controls[2].isOn, state.issue == nil else { throw Failure.missing("permission-defaults") }
    rejectRead = true
    for control in controls[1...2] {
      control.setOn(false, animated: false)
      control.sendActions(for: .valueChanged)
    }
    try await Task.sleep(for: .milliseconds(1600))
    guard !rejectRead, state.issue != nil,
          try await confirmed(route, "read", state) == true,
          try await confirmed(route, "write", state) == false else { throw Failure.missing("permission-error") }
    try capture("permission-error")
    state.issue = nil
    try await Task.sleep(for: .milliseconds(650))
    let restored = switchesOnPage(window)
    guard restored.count == 4, restored[1].isOn, !restored[2].isOn else { throw Failure.missing("permission-ui") }
    restored[2].setOn(true, animated: false)
    restored[2].sendActions(for: .valueChanged)
    try await Task.sleep(for: .milliseconds(1200))
    guard try await confirmed(route, "read", state) == true,
          try await confirmed(route, "write", state) == true else { throw Failure.missing("permission-restore") }
    try capture("permission-restored")
  }

  private func exerciseDraft() async throws {
    for changed in [true, false] {
      draftVerified = false
      command.send(("port-edit", changed))
      for _ in 0..<80 {
        try await Task.sleep(for: .milliseconds(50))
        command.send(("port-confirm", changed))
        if draftVerified { break }
      }
      guard draftVerified else { throw Failure.missing("port-draft") }
      try await Task.sleep(for: .milliseconds(500))
      try capture(changed ? "port-draft" : "port-restored")
    }
  }

  // Deliver the second input before the first task can commit its snapshot.
  private func exercisePair(_ route: String, _ names: [String], _ window: UIWindow, _ state: AppState) async throws {
    let baseline = switchesOnPage(window).map(\.isOn)
    guard baseline.count >= 3 else { throw Failure.missing(route + "-pair") }
    try capture(route + "-pair-before")
    for (phase, order) in [("changed", [1, 2]), ("restored", [2, 1])] {
      let current = switchesOnPage(window)
      guard current.count == baseline.count else { throw Failure.missing(route + "-pair-size") }
      for index in order {
        guard current[index].isEnabled else { throw Failure.missing(route + "-pair-locked") }
        current[index].setOn(!current[index].isOn, animated: false)
        current[index].sendActions(for: .valueChanged)
      }
      try await Task.sleep(for: .milliseconds(1600))
      for index in order {
        let expected = phase == "changed" ? !baseline[index] : baseline[index]
        guard try await confirmed(route, names[index], state) == expected else {
          throw Failure.missing(route + "-pair-" + phase + "-" + names[index])
        }
      }
      try capture(route + "-pair-" + phase)
    }
  }

  private func exerciseSwitch(_ route: String, _ key: String, _ index: Int, _ toggles: [UISwitch],
                              _ state: AppState) async throws {
    guard let window = toggles[index].window else { throw Failure.capture }
    let scale = window.screen.scale
    func box(_ view: UIView) -> CGRect { view.convert(view.bounds, to: window) }
    let name = route + "-" + key
    let bounds = box(toggles[index])
    let original = toggles[index].isOn
    guard try await confirmed(route, key, state) == original else { throw Failure.missing(name + "-baseline") }
    var status = CGRect.null
    func observeStatus() {
      if let label = visible("external-state") { status = status.union(box(label)) }
    }
    observeStatus()
    try capture(name + "-before")
    for (phase, value) in [("change", !original), ("restore", original)] {
      let current = switchesOnPage(window)
      guard current.count == toggles.count, current[index].isEnabled, current[index].isOn != value else {
        throw Failure.missing(name + "-" + phase + "-input")
      }
      let action = name + "-" + phase
      pendingAction = action
      current[index].setOn(value, animated: false)
      current[index].sendActions(for: .valueChanged)
      for _ in 0..<100 {
        if pendingAction == nil { break }
        try await Task.sleep(for: .milliseconds(25))
      }
      // Allow the native switch spring to finish before the next baseline.
      try await Task.sleep(for: .milliseconds(1500))
      let result = switchesOnPage(window)
      guard pendingAction == nil, result.count == toggles.count, result[index].isOn == value,
            try await confirmed(route, key, state) == value else {
        throw Failure.missing(action + "-result")
      }
      observeStatus()
      try capture(action)
    }
    var record: Fields = ["action": name, "original": original,
      "bounds": [bounds.minX, bounds.minY, bounds.maxX, bounds.maxY].map { Int(($0 * scale).rounded()) }]
    if name == "settings-externalAccess-enabled", !status.isNull {
      record["status"] = [status.minX, status.minY, status.maxX, status.maxY].map { Int(($0 * scale).rounded()) }
    }
    interactions.append(record)
  }
}

extension PixelScenes {
  private func exercise(_ route: String, state: AppState, shell: AppNavigation, root: Bool) async throws {
    try await Task.sleep(for: .milliseconds(1100))
    if link != nil { try end() }
    if route == "Clipboard" {
      // The first full-size draw can change glass rounding even without a read.
      // Keep it with the launch trace, then take the refresh baseline separately.
      try capture(route + "-initial")
      try await Task.sleep(for: .milliseconds(80))
    }
    try capture(route + "-before")
    var samples = [sample()]
    inflight = nil
    for index in 0..<10 {
      try await Self.$pendingRoute.withValue(index == 0 ? route : nil) {
        try await state.refreshGateSnapshot()
      }
      state.objectWillChange.send()
      try await Task.sleep(for: .milliseconds(32))
      samples.append(sample())
      if index == 0 { try capture(route + "-pending") }
    }
    try capture(route + "-after")
    if root {
      for _ in 0..<5 { shell.select(shell.tab) }
      try await Task.sleep(for: .milliseconds(300))
      samples.append(sample())
    }
    guard let inflight else { throw Failure.missing("refresh-" + route) }
    records.append(["route": route, "samples": samples, "inflight": inflight])
  }

  private func move(_ shell: AppNavigation, to target: AppNavigation.Tab, reverse: Bool = false) async throws {
    let view = try await wait("highlight")
    let start = shell.tab
    let clock = ContinuousClock()
    let began = clock.now
    var samples: [[Double]] = []
    var turn = -1
    while began.duration(to: clock.now) < .milliseconds(1400) {
      guard let window = view.window else { throw Failure.missing("highlight") }
      let layer = view.layer.presentation() ?? view.layer
      let frame = layer.convert(layer.bounds, to: window.layer.presentation() ?? window.layer)
      let time = began.duration(to: clock.now).components
      samples.append([Double(time.seconds) * 1000 + Double(time.attoseconds) / 1e15, frame.midX, frame.width, Double(layer.opacity)])
      if samples.count == 1 { shell.select(target) }
      let travel = frame.width * CGFloat(abs(target.rawValue - start.rawValue))
      if reverse && turn < 0 && abs(frame.midX - samples[0][1]) >= travel / 2 {
        turn = samples.count - 1
        shell.select(start)
      }
      try await Task.sleep(for: .milliseconds(12))
    }
    moves.append(["from": start.rawValue, "to": target.rawValue, "turn": turn, "samples": samples])
  }

  // A parent can reappear before the outgoing page detaches from the window.
  private func waitForDismissal(_ route: String, parent: String) async throws {
    for _ in 0..<150 {
      if visible(route) == nil, let view = visible(parent), !view.bounds.isEmpty { return }
      try await Task.sleep(for: .milliseconds(50))
    }
    throw Failure.missing("dismiss-" + route)
  }

  private func presentations(_ state: AppState, _ shell: AppNavigation) async throws {
    func settle() async throws { try await Task.sleep(for: .milliseconds(850)) }

    func visit(_ route: String, from parent: String, children: [String] = []) async throws {
      _ = try await wait(parent)
      guard visible(route) == nil else { throw Failure.missing("initial-" + route) }
      try capture(route + "-entry")
      let entry = sample()
      begin(route + "-open", target: route)
      command.send((route, true))
      _ = try await wait(route)
      try await exercise(route, state: state, shell: shell, root: false)
      let index = records.count - 1
      records[index]["entry"] = entry
      if route == "support" { try await exerciseButtonState("report") }
      for child in children { try await visit(child, from: route) }
      begin(route + "-close", target: route)
      command.send((route, false))
      try await settle()
      try await waitForDismissal(route, parent: parent)
      try end()
      records[index]["exit"] = sample()
      try capture(route + "-exit")
    }

    for (page, route) in [("account", "account-confirm"), ("clipboard", "paste-guide"),
                          ("network", "network-cloud"), ("network", "network-edit"),
                          ("share", "share-guide"), ("diagnostics", "support")] {
      open.send(page)
      _ = try await wait("settings-" + page)
      try await settle()
      if page == "account" { try await exerciseButtonState("quota") }
      try await visit(route, from: "settings-" + page)
      open.send("")
      try await settle()
    }
    shell.select(.devices)
    try await settle()
    try await visit("device-review", from: "overview")
    try await visit("pairing", from: "overview", children: ["nearby-review"])
    shell.select(.clipboard)
    try await settle()
    for route in ["transfers", "incoming", "history-send", "history-tags", "history-words"] {
      try await visit(route, from: "history")
    }
    try await visit("phone-detail", from: "history", children: ["detail-send", "detail-tags", "detail-words"])
    try await visit("image-detail", from: "history", children: ["zoom"])
    let original = shell.workspace
    shell.workspace = WorkspaceLayout(width: 640)
    try await settle()
    try await visit("tablet-detail", from: "history")
    shell.workspace = original
    state.stage = .welcome
    try await settle()
    try await visit("welcome-keyboard", from: "welcome")
  }

  func run(_ state: AppState, _ shell: AppNavigation) async {
    guard enabled, !started else { return }
    started = true
    var report: Fields = [:]
    do {
      try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
      let seed = ProcessInfo.processInfo.arguments.contains("-unic-pixel-seed")
      if !seed { begin("Clipboard-open", target: "history") }
      _ = try await wait("history")
      let theme = visible("shell")?.traitCollection.userInterfaceStyle == .dark ? "dark" : "light"
      if seed {
        let url = directory.appendingPathComponent("sample.png")
        let size = CGSize(width: 96, height: 96)
        let png = UIGraphicsImageRenderer(size: size).pngData { context in
          UIColor.systemPurple.setFill()
          context.fill(CGRect(origin: .zero, size: size))
        }
        try png.write(to: url)
        try await state.host.withEngine { engine in
          let handle = try object(callGoString { engine.importText("Sample words", html: "", obsKey: "", error: $0) })
          guard let lease = handle["lease_id"] as? String else { throw NativeFailure.malformed }
          defer { try? engine.releaseContent(lease) }
          let payload = try request(["lease_id": lease, "request_id": "pixel-\(UUID())"])
          _ = try callGoString { engine.commitContent(nil, reqJSON: payload, error: $0) }
        }
        try await state.host.importFile(url)
        try await state.refreshGateSnapshot()
        try JSONSerialization.data(withJSONObject: ["seeded": true]).write(
          to: directory.appendingPathComponent("observations.json"), options: .atomic)
        return
      }
      _ = try await wait("loaded")
      _ = try await wait("item-text")
      // The shell mounts before the first scheduled refresh completes. Derive the
      // oracle from a confirmed snapshot, never from the initial Swift defaults.
      try await state.refreshGateSnapshot()
      guard let automatic = state.sync["automatic"],
            let apply = UserDefaults.standard.object(forKey: AppState.applyKey) as? Bool
      else { throw Failure.missing("confirmed-switch-values") }
      let expected = ["settings-auto-apply": apply, "settings-auto-push": automatic]
      let tabs = AppNavigation.Tab.allCases
      for tab in tabs {
        if tab != shell.tab {
          begin(tab.identifier + "-open", target: tab == .devices ? "overview" : "settings-auto-apply")
          try await move(shell, to: tab)
        }
        try await exercise(tab.identifier, state: state, shell: shell, root: true)
      }
      // Complete the directed circuit without resetting the mounted bar.
      for target in [AppNavigation.Tab.clipboard, .settings, .devices, .clipboard] {
        try await move(shell, to: target)
      }
      try await move(shell, to: .settings, reverse: true)
      shell.select(.settings)
      _ = try await wait("settings-auto-apply")
      for route in Preferences.gateRoutes {
        holding = route == "diagnostics"
        begin("settings-" + route + "-open", target: "settings-" + route)
        open.send(route)
        _ = try await wait("settings-" + route)
        if holding {
          try await Task.sleep(for: .milliseconds(850))
          try await inspectLoad()
        }
        try await exercise("settings-" + route, state: state, shell: shell, root: false)
        try await exerciseControls("settings-" + route, state: state)
        begin("settings-" + route + "-close", target: "settings-" + route)
        open.send("")
        try await Task.sleep(for: .milliseconds(550))
        try await waitForDismissal("settings-" + route, parent: "settings-auto-apply")
        try end()
      }
      try await presentations(state, shell)
      guard let result else { throw Failure.missing("diagnostics-result") }
      report = ["delayed": delayed, "activeCapture": result, "theme": theme,
                "roots": tabs.map(\.identifier), "routes": Preferences.gateRoutes,
                "records": records, "moves": moves, "switches": switches, "expected": expected]
    } catch Failure.missing(let name) { report["missing"] = name }
    catch { report["failedAfter"] = records.count }
    if link != nil { try? end() }
    holding = false
    report["buttonStates"] = buttonStates
    report["interactions"] = interactions
    report["traces"] = traces
    if report["theme"] == nil { report["records"] = records }
    try? JSONSerialization.data(withJSONObject: report).write(
      to: directory.appendingPathComponent("observations.json"), options: .atomic)
  }
}
#endif
