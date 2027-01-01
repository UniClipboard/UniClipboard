import SwiftUI
import UIKit

struct FloatingBar: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var shell: AppNavigation
  @EnvironmentObject private var state: AppState
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.colorScheme) private var scheme
  @Environment(\.scenePhase) private var phase
  @State private var menuID = UUID()
  @State private var pendingAction: AddAction?
  @GestureState private var dragging: CGFloat?
  private var hover: Int? { dragging.map { Int(($0 / slot).rounded()) } }
  let width: CGFloat

  private var mini: Bool { shell.minimized && !shell.expanded && !shell.tabletTabs }
  private var size: CGFloat { mini ? 48 : 62 }
  private var inset: CGFloat { mini ? 29 : 21 }
  private var pillWidth: CGFloat { max(186, min(304, width - 114)) }
  private var slot: CGFloat { (pillWidth - 8) / 3 }
  private var ink: Color { scheme == .dark ? Color(white: 0.96) : Color(white: 0.11) }
  private var tint: Color {
    scheme == .dark ? Color(red: 0.416, green: 0.663, blue: 1) : Color(red: 0, green: 0.478, blue: 1)
  }

  var body: some View {
    // Keep escape on the container. Attaching it to the first accessible
    // child can enlarge Add to include the clipboard prompt after a sheet.
    bar.accessibilityElement(children: .contain)
      .accessibilityAction(.escape) { cancelMenu() }
      .onValueChange(of: shell.expanded) { if !$0 { pendingAction = nil } }
      .onValueChange(of: phase) { if $0 != .active && shell.expanded { cancelMenu() } }
      .onDisappear { cancelMenu() }
  }

  private func cancelMenu() {
    menuID = UUID()
    pendingAction = nil
    if shell.expanded { shell.expanded = false }
  }

  private var bar: some View {
    ZStack(alignment: shell.tabletTabs ? .bottomLeading : .bottomTrailing) {
      if state.hint != nil && shell.tab == .clipboard && !mini && !shell.expanded {
        if shell.tabletTabs {
          ClipboardPrompt().frame(maxWidth: min(410, shell.workspace.grid - 32))
            .padding(.leading, 96).padding(.bottom, 26)
        } else {
          ClipboardPrompt().padding(.bottom, 74)
        }
      }
      HStack(spacing: 0) {
        if !shell.tabletTabs {
          tabs
            .opacity(shell.expanded ? 0 : 1)
            .scaleEffect(shell.expanded ? 0.9 : 1).offset(y: shell.expanded ? 14 : 0)
            .allowsHitTesting(!shell.expanded).accessibilityHidden(shell.expanded)
        }
        Spacer(minLength: 10)
        if !shell.tabletTabs { addButton }
      }
      if shell.tabletTabs { addButton.padding(.bottom, 26) }
      if shell.expanded && pendingAction == nil {
        Group {
          if typeSize.isAccessibilitySize {
            ViewThatFits(in: .vertical) {
              menu.fixedSize(horizontal: false, vertical: true)
              ScrollView { menu }
            }.padding(.top, 20).padding(.bottom, shell.tabletTabs ? 94 : 74)
          } else {
            menu.padding(.bottom, shell.tabletTabs ? 94 : 74)
          }
        }.onDisappear { [menuID] in
          if #unavailable(iOS 17) { finishMenu(menuID) }
        }
      }
    }.padding(.horizontal, inset).padding(.bottom, mini ? 7 : 0)
      .animation(reduceMotion ? nil : .interpolatingSpring(mass: 0.85, stiffness: 280, damping: 24), value: mini)
  }

  private var menu: some View {
    VStack(alignment: shell.tabletTabs ? .leading : .trailing, spacing: 9) {
      ForEach(AddAction.allCases, id: \.rawValue) { action in
        Button { choose(action) } label: {
          HStack(spacing: 11) {
            Glyph(action.icon, 16).foregroundStyle(action.tint)
              .frame(width: 30, height: 30).background(action.tint.opacity(0.14), in: Circle())
            Text(ux("home.fab." + action.title)).font(.subheadline.weight(.semibold)).tracking(-0.15)
              .fixedSize(horizontal: false, vertical: true).multilineTextAlignment(.leading)
          }.padding(.leading, 10).padding(.trailing, 18).frame(minHeight: action == .sync ? 44 : 48)
            .background(Color.card.opacity(scheme == .dark ? 0.56 : 0.83), in: Capsule())
            .contentShape(Capsule()).floatingGlass()
        }.buttonStyle(.plain).accessibilityIdentifier("home-add-action-" + action.rawValue)
          .padding(.bottom, action == .sync ? 6 : 1)
          .transition(.scale(scale: 0.68, anchor: shell.tabletTabs ? .bottomLeading : .bottomTrailing)
            .combined(with: .opacity)
            .animation(reduceMotion ? nil : .interpolatingSpring(mass: 0.72, stiffness: 300, damping: 20)
              .delay(0.032 * Double(action.delay))))
      }
    }
  }

  private var addButton: some View {
    Button {
          UIImpactFeedbackGenerator(style: .light).impactOccurred()
          menuID = UUID()
          pendingAction = nil
          shell.expanded.toggle()
        } label: {
          Glyph("plus", mini ? 21.5 : 25).rotationEffect(.degrees(shell.expanded ? 45 : 0))
        .animation(
          reduceMotion ? nil : .interpolatingSpring(mass: 0.72, stiffness: 260, damping: 18), value: shell.expanded
        )
            .foregroundStyle(ink).frame(width: shell.tabletTabs ? 56 : size, height: shell.tabletTabs ? 56 : size)
            .contentShape(Circle())
        }.buttonStyle(.plain).floatingGlass().accessibilityIdentifier("home-add-menu")
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.action, "add"))
#endif
          .accessibilityLabel(ux(shell.expanded ? "home.a11y.closeMenu" : "home.a11y.addContent"))
  }

  private var pending: Int {
    state.devices.filter { $0.trust == "pending" || $0.lanRequestId != nil }.count
  }

  private func tabStatus(_ tab: AppNavigation.Tab) -> String {
    if tab == .devices && pending > 0 { return pair("overviewPendingTitle") + " \(pending)" }
    if tab == .settings && state.cloudAccount?.reauthRequired == true {
      return ux("settings.live.cloudReauthRequired")
    }
    return ""
  }

  private func tabIcon(_ tab: AppNavigation.Tab, active: Bool) -> some View {
    Glyph(tab.icon + (active ? "-selected" : ""), mini ? 21 : 23).foregroundStyle(active ? tint : ink)
      .overlay(alignment: .topTrailing) {
        if tab == .settings && state.cloudAccount?.reauthRequired == true {
          Circle().fill(.yellow).frame(width: 11, height: 11)
            .overlay(Circle().stroke(Color.card, lineWidth: 1.5)).offset(x: 5, y: -5)
        } else if tab == .devices && pending > 0 {
          if mini {
            Circle().fill(.red).frame(width: 8, height: 8).offset(x: 3, y: -3)
          } else {
            Text(pending > 99 ? "99+" : String(pending)).font(.system(size: 11, weight: .bold))
              .foregroundStyle(.white).padding(.horizontal, 4).frame(minWidth: 17, minHeight: 17)
              .background(.red, in: Capsule()).fixedSize().drawingGroup().offset(x: 8, y: -3)
          }
        }
      }
  }

  private var tabs: some View {
    ZStack(alignment: .leading) {
      if mini {
        Button { shell.minimized = false } label: {
          tabIcon(shell.tab, active: true).frame(width: 48, height: 48).contentShape(Circle())
        }.buttonStyle(.plain).accessibilityIdentifier("main-tab-expand").accessibilityLabel(shell.tab.title)
          .accessibilityValue(tabStatus(shell.tab))
      } else {
        Capsule().fill(scheme == .dark ? Color(white: 0.075).opacity(0.56) : Color.black.opacity(0.075))
          .frame(width: slot, height: 54)
          .overlay(Capsule().stroke(Color.white.opacity(scheme == .dark ? 0.09 : 0.65), lineWidth: 0.5))
          .scaleEffect(dragging == nil || reduceMotion ? 1 : 1.04)
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.navigation, "highlight"))
#endif
          .offset(x: 4 + (dragging ?? CGFloat(shell.tab.rawValue) * slot))
          .animation(
            reduceMotion || dragging != nil ? nil : .interpolatingSpring(mass: 0.82, stiffness: 320, damping: 24),
            value: dragging ?? CGFloat(shell.tab.rawValue) * slot)
        HStack(spacing: 0) {
          ForEach(AppNavigation.Tab.allCases, id: \.rawValue) { tab in
            let active = (hover ?? shell.tab.rawValue) == tab.rawValue
            Button { shell.select(tab) } label: {
              tabIcon(tab, active: active)
                .frame(width: slot, height: 54).contentShape(Rectangle())
            }
            .buttonStyle(.plain).accessibilityLabel(tab.title).accessibilityValue(tabStatus(tab))
            .accessibilityIdentifier("main-tab-" + tab.identifier)
            .accessibilityAddTraits(tab == shell.tab ? .isSelected : [])
          }
        }.padding(4)
        .simultaneousGesture(DragGesture(minimumDistance: 8).updating($dragging) { drag, position, _ in
          position = min(2 * slot, max(0, drag.location.x - 4 - slot / 2))
        }.onEnded { drag in
          let position = min(2 * slot, max(0, drag.location.x - 4 - slot / 2))
          if let next = AppNavigation.Tab(rawValue: Int((position / slot).rounded())) { shell.select(next) }
        })
        .onValueChange(of: hover) { next in
          if next != nil { UISelectionFeedbackGenerator().selectionChanged() }
        }
      }
    }.frame(width: mini ? 48 : pillWidth, height: size).floatingGlass()
  }

  private enum AddAction: String, CaseIterable {
    case sync, camera, image, file, clipboard
    var delay: Int {
      switch self {
      case .sync: return 4
      case .camera: return 3
      case .image: return 2
      case .file: return 1
      case .clipboard: return 0
      }
    }
    var icon: String { ["clipboard", "file-text", "image", "camera", "refresh-cw"][delay] }
    var title: String { ["uploadClipboard", "pickFile", "pickImage", "takePhoto", "syncNow"][delay] }
    var tint: Color { [.blue, .orange, .green, .cyan, .primary][delay] }
  }

  private func choose(_ action: AddAction) {
    guard pendingAction == nil, shell.expanded, state.active, phase == .active else { return }
    // Keep the backdrop and underlying controls blocked through the last pill's exit.
    if #available(iOS 17, *) {
      withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2), completionCriteria: .removed) {
        pendingAction = action
      } completion: { [menuID] in finishMenu(menuID) }
    } else {
      withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { pendingAction = action }
    }
  }

  private func finishMenu(_ id: UUID) {
    guard menuID == id, let action = pendingAction else { return }
    pendingAction = nil
    guard shell.expanded, !shell.immersive, !shell.showingTransfers, !shell.importing,
          phase == .active, state.active, state.stage == .main, state.incoming == nil else {
      cancelMenu()
      return
    }
    shell.select(.clipboard)
    switch action {
    case .sync, .clipboard: state.readPasteboard(current: true)
    case .file: shell.importing = true
    case .image, .camera:
      let epoch = state.generation
      state.pickImage(camera: action == .camera) {
        menuID == id && !shell.expanded && shell.tab == .clipboard && !shell.immersive
          && !shell.showingTransfers && state.generation == epoch && state.active && state.incoming == nil
      }
    }
  }
}

private struct ClipboardPrompt: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  var body: some View {
    let auto = state.sync["automatic"] == true
    let image = state.hintKind == "clipboardChangedImage"
    let tint = Color.ink
    let actions = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 8))
      : AnyLayout(HStackLayout(spacing: 10))
    HStack(spacing: 6) {
      actions {
        Button { state.readPasteboard() } label: {
          HStack(spacing: 10) {
            Glyph(image ? "image" : "clipboard", 17).foregroundStyle(Color(uiColor: .systemBackground)).frame(
              width: 36, height: 36
            )
              .background(tint, in: Circle())
            VStack(alignment: .leading, spacing: 1) {
              Text(ux("history.media." + state.hintKind)).font(.footnote.weight(.semibold))
              Text(ux(auto ? "history.transfer.clipboardReadAndSendSub" : "history.transfer.clipboardReadLocalSub"))
                .font(.caption.weight(.medium)).foregroundStyle(.secondary)
            }.lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
          }.controlTarget()
        }.accessibilityIdentifier("home-read-detected-clipboard")
        Button { state.readPasteboard() } label: {
          Text(ux(auto ? "history.transfer.readAndSendAction" : "history.transfer.readAction"))
            .font(.caption.weight(.semibold)).padding(.horizontal, 13).frame(minHeight: 32)
            .foregroundStyle(Color(uiColor: .systemBackground)).background(tint, in: Capsule()).controlTarget()
        }.accessibilityIdentifier("home-read-detected-clipboard-cta")
      }
      Divider().frame(height: 22)
      Button { state.hint = nil } label: { Glyph("x", 15).controlTarget() }
        .accessibilityIdentifier("home-dismiss-detected-clipboard").accessibilityLabel("Close")
    }.buttonStyle(.plain).padding(.leading, 9).padding(.trailing, 2)
      .padding(.vertical, 5).frame(minHeight: 54).floatingGlass()
      .padding(.horizontal, -5)
  }
}
