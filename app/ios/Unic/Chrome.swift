import SwiftUI
import UIKit

// Resource keys follow the mobile namespaces. Dynamic values are never lookup keys.
func ux(_ key: String, _ values: [String: String] = [:]) -> String {
  let language = UserDefaults.standard.string(forKey: "unic.language") ?? ""
  let bundle = language.isEmpty ? Bundle.main :
    Bundle.main.path(forResource: language, ofType: "lproj").flatMap(Bundle.init(path:)) ?? Bundle.main
  var text = bundle.localizedString(forKey: key, value: nil, table: "Mobile")
  if text == key, let raw = values["count"], let count = Int(raw) {
    let locale = language.isEmpty ? Bundle.main.preferredLocalizations.first ?? "en" : language
    let form: String
    if locale.hasPrefix("ru") {
      let last = count % 10, lastTwo = count % 100
      if last == 1 && lastTwo != 11 {
        form = "one"
      } else if (2...4).contains(last) && !(12...14).contains(lastTwo) {
        form = "few"
      } else {
        form = "many"
      }
    } else { form = count == 1 || (count == 0 && locale.hasPrefix("pt")) ? "one" : "other" }
    text = bundle.localizedString(forKey: key + "_" + form, value: nil, table: "Mobile")
  }
  return values.reduce(text) { value, pair in
    value.replacingOccurrences(of: "{{" + pair.key + "}}", with: pair.value)
  }
}

struct Glyph: View {
  let name: String
  let size: CGFloat
  init(_ name: String, _ size: CGFloat = 23) {
    self.name = name
    self.size = size
  }
  var body: some View {
    Image("uc-" + name).renderingMode(name == "brand" ? .original : .template)
      .resizable().scaledToFit().frame(width: size, height: size).accessibilityHidden(true)
  }
}

extension Color {
  static let page = Color(uiColor: .systemGroupedBackground)
  static let card = Color(uiColor: .secondarySystemGroupedBackground)
  static let ink = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark ?
    UIColor(red: 0.96, green: 0.96, blue: 0.97, alpha: 1) :
    UIColor(red: 0.082, green: 0.09, blue: 0.11, alpha: 1) })
  static let subtle = Color(uiColor: .secondaryLabel)
}

extension View {
  @ViewBuilder func floatingGlass() -> some View {
    if #available(iOS 26.0, *) {
      glassEffect(.regular.interactive(), in: Capsule())
    } else {
      background(.ultraThinMaterial, in: Capsule())
        .overlay(Capsule().stroke(Color(uiColor: .separator), lineWidth: 0.5))
        .shadow(color: .black.opacity(0.13), radius: 12, y: 5)
    }
  }

  @ViewBuilder func trackDock(_ shell: AppNavigation) -> some View {
    if #available(iOS 18.0, *) {
      onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y + $0.contentInsets.top } action: { old, offset in
        shell.scrolled(offset, previous: max(0, old))
      }
    } else {
      simultaneousGesture(DragGesture(minimumDistance: 12).onEnded { drag in
        if !shell.tabletTabs && abs(drag.translation.height) > abs(drag.translation.width) {
          shell.minimized = drag.translation.height < -44
        }
      })
    }
  }
}

@MainActor
final class AppNavigation: ObservableObject {
  enum Tab: Int, CaseIterable {
    case clipboard, devices, settings
    var title: String { ux(["home.nav.clipboard", "home.nav.devices", "home.nav.settings"][rawValue]) }
    var icon: String { ["clipboard-list", "monitor-smartphone", "settings"][rawValue] }
    var identifier: String { ["Clipboard", "Devices", "Preferences"][rawValue] }
  }
  @Published var workspace = WorkspaceLayout(width: 0)
  @Published var tab = Tab.clipboard
  @Published var minimized = false
  @Published var expanded = false
  @Published var immersive = false
  @Published var importing = false

  // A landscape phone can have the same window width as a small iPad.
  var tabletTabs: Bool { workspace.expanded && UIDevice.current.userInterfaceIdiom == .pad }

  func scrolled(_ offset: CGFloat, previous: CGFloat) {
    guard !tabletTabs, !expanded, !immersive else { return }
    if offset <= 18 || offset - previous < -8 {
      minimized = false
    } else if offset > 44 && offset - previous > 4 {
      minimized = true
    }
  }

  func select(_ next: Tab) {
    expanded = false
    minimized = false
    tab = next
  }
}

struct MainShell: View {
  @EnvironmentObject private var state: AppState
  @StateObject private var shell = AppNavigation()
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.colorScheme) private var scheme

  var body: some View {
    GeometryReader { geometry in
      ZStack(alignment: .bottom) {
        TabView(selection: $shell.tab) {
          History().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.clipboard)
          Devices().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.devices)
          Preferences().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.settings)
        }
        .accessibilityHidden(shell.expanded)
        if !shell.immersive {
          if shell.tabletTabs {
            if !shell.expanded {
              TabletTabs()
                .padding(.top, 4)
                .frame(maxHeight: .infinity, alignment: .top)
                .transition(.opacity)
            }
          } else {
            LinearGradient(stops: [.init(color: .clear, location: 0), .init(color: .page.opacity(0.62), location: 0.55),
              .init(color: .page, location: 1)], startPoint: .top, endPoint: .bottom)
              .frame(height: 100 + max(14, geometry.safeAreaInsets.bottom - 13))
              .offset(y: geometry.safeAreaInsets.bottom).allowsHitTesting(false)
          }
          if shell.expanded {
            Color.black.opacity(scheme == .dark ? 0.44 : 0.24).ignoresSafeArea()
              .onTapGesture { shell.expanded = false }.accessibilityHidden(true)
          }
          if !shell.expanded && state.hint == nil {
            TransferDock().padding(.bottom, shell.tabletTabs ? 32 : 80)
          }
          FloatingBar(width: geometry.size.width)
            .offset(y: geometry.safeAreaInsets.bottom - max(14, geometry.safeAreaInsets.bottom - 13))
            .transition(.move(edge: .bottom).combined(with: .opacity))
        }
      }
      .background(Color.page.ignoresSafeArea())
      .animation(reduceMotion ? nil : .easeInOut(duration: 0.22), value: shell.immersive)
      .animation(reduceMotion ? nil : .easeOut(duration: 0.2), value: shell.expanded)
      .environmentObject(shell)
      .onAppear {
        state.host.smoothnessMonitor.start()
        state.host.smoothnessMonitor.setScreen(shell.tab.identifier)
      }
      .onChange(of: shell.tab) { state.host.smoothnessMonitor.setScreen($0.identifier) }
      .onDisappear { state.host.smoothnessMonitor.stop() }
      .onAppear { shell.workspace = WorkspaceLayout(width: geometry.size.width) }
      .onChange(of: geometry.size.width) { width in
        shell.workspace = WorkspaceLayout(width: width)
        shell.expanded = false
        shell.minimized = false
      }
      .fileImporter(isPresented: $shell.importing, allowedContentTypes: [.item]) { result in
        state.perform { try await state.host.importFile(result.get()) }
      }
    }
  }
}

struct RootTitle<Actions: View>: View {
  @EnvironmentObject private var shell: AppNavigation
  let tab: AppNavigation.Tab
  var title: Text?
  @ViewBuilder let actions: () -> Actions
  var body: some View {
    HStack(spacing: 12) {
      if shell.tabletTabs {
        (title ?? Text(tab.title)).font(.system(size: 22, weight: .bold)).tracking(-0.35)
          .lineLimit(1).minimumScaleFactor(0.75)
          .frame(maxWidth: TabletTabs.sideSpace - 28, alignment: .leading)
          .accessibilityAddTraits(.isHeader).accessibilityIdentifier("tablet-section-title")
      } else {
        Text(tab.title).font(.system(size: 22, weight: .bold)).tracking(-0.35)
          .lineLimit(2).accessibilityAddTraits(.isHeader)
      }
      Spacer(minLength: 0)
      actions()
    }
    .frame(minHeight: 44).padding(.horizontal, 16).padding(.top, 4)
    .background {
      LinearGradient(stops: [.init(color: .page.opacity(0.94), location: 0),
        .init(color: .page.opacity(0.76), location: 0.62), .init(color: .clear, location: 1)],
        startPoint: .top, endPoint: .bottom)
        .padding(.bottom, -28).ignoresSafeArea(edges: .top).allowsHitTesting(false)
    }
  }
}

private struct FloatingBar: View {
  @EnvironmentObject private var shell: AppNavigation
  @EnvironmentObject private var state: AppState
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.colorScheme) private var scheme
  @State private var dragging: CGFloat?
  @State private var hover: Int?
  let width: CGFloat

  private var rail: Bool { shell.tabletTabs || (shell.workspace.expanded && shell.tab == .clipboard) }
  private var mini: Bool { shell.minimized && !shell.expanded && !rail }
  private var size: CGFloat { mini ? 48 : 62 }
  private var inset: CGFloat { mini ? 29 : 21 }
  private var pillWidth: CGFloat { max(186, min(304, width - 114)) }
  private var slot: CGFloat { (pillWidth - 8) / 3 }
  private var ink: Color { scheme == .dark ? Color(white: 0.96) : Color(white: 0.11) }
  private var tint: Color {
    scheme == .dark ? Color(red: 0.416, green: 0.663, blue: 1) : Color(red: 0, green: 0.478, blue: 1)
  }

  var body: some View {
    if shell.tabletTabs {
      // Keep the escape action on a container. Otherwise SwiftUI can expand
      // the first button's accessibility frame to include every open action.
      controls.accessibilityElement(children: .contain)
        .accessibilityAction(.escape) { shell.expanded = false }
    } else {
      controls.accessibilityAction(.escape) { shell.expanded = false }
    }
  }

  private var controls: some View {
    ZStack(alignment: rail ? .bottomLeading : .bottomTrailing) {
      if state.hint != nil && shell.tab == .clipboard && !mini && !shell.expanded {
        if shell.tabletTabs {
          ClipboardPrompt().frame(maxWidth: min(410, shell.workspace.grid - 32))
            .padding(.leading, 96).padding(.bottom, 26)
        } else {
          ClipboardPrompt().frame(maxWidth: rail ? min(410, width - 365) : .infinity)
            .padding(.leading, rail ? 310 : 0).padding(.bottom, rail ? 4 : 74)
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
        if !rail { addButton }
      }
      if rail { addButton.padding(.bottom, shell.tabletTabs ? 26 : 74) }
      if shell.expanded {
        VStack(alignment: rail ? .leading : .trailing, spacing: 9) {
          ForEach(AddAction.allCases, id: \.rawValue) { action in
            Button { choose(action) } label: {
              HStack(spacing: 11) {
                Glyph(action.icon, 16).foregroundStyle(action.tint)
                  .frame(width: 30, height: 30).background(action.tint.opacity(0.14), in: Circle())
                Text(ux("home.fab." + action.title)).font(.system(size: 15, weight: .semibold)).tracking(-0.15)
                  .lineLimit(1).minimumScaleFactor(0.8)
              }.padding(.leading, 10).padding(.trailing, 18).frame(height: action == .sync ? 44 : 48)
                .background(Color.card.opacity(scheme == .dark ? 0.56 : 0.83), in: Capsule())
                .contentShape(Capsule()).floatingGlass()
            }.buttonStyle(.plain).accessibilityIdentifier("home-add-action-" + action.rawValue)
              .padding(.bottom, action == .sync ? 6 : 1)
              .transition(.scale(scale: 0.68, anchor: rail ? .bottomLeading : .bottomTrailing).combined(with: .opacity)
                .animation(reduceMotion ? nil : .interpolatingSpring(mass: 0.72, stiffness: 300, damping: 20)
                  .delay(0.032 * Double(action.delay))))
          }
        }.padding(.bottom, shell.tabletTabs ? 94 : rail ? 142 : 74)
      }
    }.padding(.horizontal, inset).padding(.bottom, mini ? 7 : 0)
      .animation(reduceMotion ? nil : .interpolatingSpring(mass: 0.85, stiffness: 280, damping: 24), value: mini)
  }

  private var addButton: some View {
    Button {
          UIImpactFeedbackGenerator(style: .light).impactOccurred()
          shell.expanded.toggle()
        } label: {
          Glyph("plus", mini ? 21.5 : 25).rotationEffect(.degrees(shell.expanded ? 45 : 0))
        .animation(
          reduceMotion ? nil : .interpolatingSpring(mass: 0.72, stiffness: 260, damping: 18), value: shell.expanded
        )
            .foregroundStyle(ink).frame(width: rail ? 56 : size, height: rail ? 56 : size).contentShape(Circle())
        }.buttonStyle(.plain).floatingGlass().accessibilityIdentifier("home-add-menu")
          .accessibilityLabel(ux(shell.expanded ? "home.a11y.closeMenu" : "home.a11y.addContent"))
  }

  private var tabs: some View {
    ZStack(alignment: .leading) {
      if mini {
        Button { shell.minimized = false } label: {
          Glyph(shell.tab.icon + "-selected", 21).foregroundStyle(tint).frame(width: 48, height: 48)
        }.buttonStyle(.plain).accessibilityIdentifier("main-tab-expand").accessibilityLabel(shell.tab.title)
      } else {
        Capsule().fill(scheme == .dark ? Color(white: 0.075).opacity(0.56) : Color.black.opacity(0.075))
          .frame(width: slot, height: 54)
          .overlay(Capsule().stroke(Color.white.opacity(scheme == .dark ? 0.09 : 0.65), lineWidth: 0.5))
          .offset(x: 4 + (dragging ?? CGFloat(shell.tab.rawValue) * slot))
          .animation(
            reduceMotion || dragging != nil ? nil : .interpolatingSpring(mass: 0.82, stiffness: 320, damping: 24),
            value: shell.tab)
        HStack(spacing: 0) {
          ForEach(AppNavigation.Tab.allCases, id: \.rawValue) { tab in
            let active = (hover ?? shell.tab.rawValue) == tab.rawValue
            Button { shell.select(tab) } label: {
              Glyph(tab.icon + (active ? "-selected" : "")).foregroundStyle(active ? tint : ink)
                .frame(width: slot, height: 54).contentShape(Rectangle())
            }
            .buttonStyle(.plain).accessibilityLabel(tab.title)
            .accessibilityIdentifier("main-tab-" + tab.identifier)
            .accessibilityAddTraits(tab == shell.tab ? .isSelected : [])
          }
        }.padding(4)
        .simultaneousGesture(DragGesture(minimumDistance: 8).onChanged { drag in
          let position = min(2 * slot, max(0, drag.location.x - 4 - slot / 2))
          dragging = position
          let next = Int((position / slot).rounded())
          if hover != next { UISelectionFeedbackGenerator().selectionChanged(); hover = next }
        }.onEnded { _ in
          if let hover, let next = AppNavigation.Tab(rawValue: hover) { shell.select(next) }
          dragging = nil
          hover = nil
        })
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
    shell.select(.clipboard)
    Task { @MainActor in
      // Finish dismissing the action pills before presenting a system picker.
      if !reduceMotion { try? await Task.sleep(nanoseconds: 180_000_000) }
      guard state.active, !shell.expanded, shell.tab == .clipboard else { return }
      switch action {
      case .sync, .clipboard: state.readPasteboard(current: true)
      case .image, .camera: state.perform { try await state.host.pickImage(camera: action == .camera) }
      case .file: shell.importing = true
      }
    }
  }
}

private struct ClipboardPrompt: View {
  @EnvironmentObject private var state: AppState
  var body: some View {
    let auto = state.sync["automatic"] == true
    let image = state.hintKind == "clipboardChangedImage"
    let tint = Color.ink
    HStack(spacing: 10) {
      Button { state.readPasteboard() } label: {
        HStack(spacing: 10) {
          Glyph(image ? "image" : "clipboard", 17).foregroundStyle(Color(uiColor: .systemBackground)).frame(
            width: 36, height: 36
          )
            .background(tint, in: Circle())
          VStack(alignment: .leading, spacing: 1) {
            Text(ux("history.media." + state.hintKind)).font(.system(size: 13.5, weight: .semibold))
            Text(ux(auto ? "history.transfer.clipboardReadAndSendSub" : "history.transfer.clipboardReadLocalSub"))
              .font(.system(size: 11.5, weight: .medium)).foregroundStyle(.secondary)
          }.lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
        }.contentShape(Rectangle())
      }.accessibilityIdentifier("home-read-detected-clipboard")
      Button(ux(auto ? "history.transfer.readAndSendAction" : "history.transfer.readAction")) { state.readPasteboard() }
        .font(.system(size: 12.5, weight: .semibold)).lineLimit(1).padding(.horizontal, 13).frame(height: 32)
      .foregroundStyle(Color(uiColor: .systemBackground)).background(tint, in: Capsule()).accessibilityIdentifier(
        "home-read-detected-clipboard-cta")
      Divider().frame(height: 22)
      Button { state.hint = nil } label: { Glyph("x", 15).frame(width: 32, height: 32).contentShape(Circle()) }
        .accessibilityIdentifier("home-dismiss-detected-clipboard").accessibilityLabel("Close")
    }.buttonStyle(.plain).padding(.leading, 9).padding(.trailing, 8).frame(height: 54).floatingGlass()
      .padding(.horizontal, -5)
  }
}

struct TopActions: UIViewRepresentable {
  @Environment(\.colorScheme) private var scheme
  @Binding var layout: String
  var showLayout = true
  let search: () -> Void
  let select: () -> Void
  let received: () -> Void

  func makeUIView(context: Context) -> UnicNativeMenuView {
    let view = UnicNativeMenuView(frame: .zero)
    view.setSearchTestID("history-search-open")
    view.setMenuTestID("home-menu")
    return view
  }

  func updateUIView(_ view: UnicNativeMenuView, context: Context) {
    view.setIsDark(scheme == .dark)
    view.setSearchAccessibilityLabel(ux("common.action.search"))
    view.setMenuAccessibilityLabel(ux("home.a11y.more"))
    view.onPressSearch = search
    let choose = UIAction(title: ux("common.action.select"), image: UIImage(systemName: "checkmark.circle"),
                          identifier: UIAction.Identifier("select")) { _ in select() }
    choose.accessibilityIdentifier = "home-menu-select"
    let transfers = UIAction(
      title: ux("history.transfer.centerTitle"), image: UIImage(systemName: "arrow.up.arrow.down"),
                             identifier: UIAction.Identifier("receive-results")) { _ in received() }
    var items: [UIMenuElement] = [choose, transfers]
    if showLayout {
      let options = [("list", "list.bullet"), ("compact", "list.dash"), ("grid", "square.grid.2x2")].map { id, icon in
        let action = UIAction(title: ux("history.layout." + id), image: UIImage(systemName: icon),
          identifier: UIAction.Identifier(id), state: layout == id ? .on : .off
        ) { _ in layout = id }
        action.accessibilityIdentifier = "home-layout-" + id
        return action
      }
      let layouts = UIMenu(
        title: ux("history.layout.title"), options: [.displayInline, .singleSelection], children: options)
      layouts.accessibilityIdentifier = "home-menu-layout"
      items.append(layouts)
    }
    view.setMenu(UIMenu(children: items))
  }
}
