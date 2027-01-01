import SwiftUI
import UIKit

// Resource keys follow the mobile namespaces. Dynamic values are never lookup keys.
private let english = Bundle.main.path(forResource: "en", ofType: "lproj").flatMap(Bundle.init(path:))

private func pluralForm(_ count: Int, language: String) -> String {
  if language.hasPrefix("ru") {
    let last = count % 10, lastTwo = count % 100
    if last == 1 && lastTwo != 11 { return "one" }
    if (2...4).contains(last) && !(12...14).contains(lastTwo) { return "few" }
    return "many"
  }
  return count == 1 || (count == 0 && language.hasPrefix("pt")) ? "one" : "other"
}

var mobileLocalization: (bundle: Bundle, language: String) {
  let language = UserDefaults.standard.string(forKey: "unic.language") ?? ""
  let bundle = language.isEmpty ? Bundle.main :
    Bundle.main.path(forResource: language, ofType: "lproj").flatMap(Bundle.init(path:)) ?? Bundle.main

  return (bundle, language.isEmpty ? Bundle.main.preferredLocalizations.first ?? "en" : language)
}

func ux(_ key: String, _ values: [String: String] = [:]) -> String {
  func lookup(_ bundle: Bundle, _ language: String) -> String? {
    func translation(_ name: String) -> String? {
      let text = bundle.localizedString(forKey: name, value: nil, table: "Mobile")
      return text == name || text.isEmpty ? nil : text
    }
    guard let raw = values["count"], let count = Int(raw) else { return translation(key) }
    let form = pluralForm(count, language: language)
    if let selected = translation(key + "_" + form) ?? translation(key) { return selected }
    return form == "other" ? nil : translation(key + "_other")
  }

  let (bundle, locale) = mobileLocalization
  guard let text = lookup(bundle, locale) ?? english.flatMap({ lookup($0, "en") }) else {
    return bundle.localizedString(forKey: "home.outbound.unknown", value: "Unknown", table: "Mobile")
  }
  // Insert values once. A device name or a search term can contain braces.
  guard text.contains("{{") else { return text }
  var remainder = text[...]
  var result = ""
  while let open = remainder.range(of: "{{"), let close = remainder[open.upperBound...].range(of: "}}") {
    result += remainder[..<open.lowerBound]
    result += values[String(remainder[open.upperBound..<close.lowerBound])] ?? ""
    remainder = remainder[close.upperBound...]
  }
  return result + remainder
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
  @ViewBuilder func namedSpace(_ name: String) -> some View {
    if #available(iOS 17, *) {
      coordinateSpace(.named(name))
    } else {
      coordinateSpace(name: name)
    }
  }

  // Apply inside the label so transparent padding accepts taps without
  // extending into adjacent controls.
  func controlTarget() -> some View {
    frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
  }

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
  @Published var showingTransfers = false

  // A landscape phone can have the same window width as a small iPad.
  var tabletTabs: Bool { workspace.expanded && UIDevice.current.userInterfaceIdiom == .pad }

  func scrolled(_ offset: CGFloat, previous: CGFloat) {
    guard !tabletTabs, !expanded, !immersive else { return }
    if minimized {
      if offset <= 18 || offset - previous < -8 { minimized = false }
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
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  @StateObject private var shell = AppNavigation()
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.colorScheme) private var scheme

  var body: some View {
    GeometryReader { geometry in
      ZStack(alignment: .bottom) {
        VStack(spacing: 0) {
          if shell.tabletTabs && typeSize.isAccessibilitySize && !shell.immersive {
            TabletTabs().padding(.vertical, 4).opacity(shell.expanded ? 0 : 1)
          }
          TabView(selection: $shell.tab) {
            History().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.clipboard)
            Devices().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.devices)
            Preferences().toolbar(.hidden, for: .tabBar).tag(AppNavigation.Tab.settings)
          }
        }.allowsHitTesting(!shell.expanded).accessibilityHidden(shell.expanded)
        if !shell.immersive {
          if shell.tabletTabs {
            if !shell.expanded && !typeSize.isAccessibilitySize {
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
      .task(id: state.active) {
        if state.active { _ = try? await state.refreshCloud() }
      }
      .onValueChange(of: shell.tab) { state.host.smoothnessMonitor.setScreen($0.identifier) }
      .onDisappear { state.host.smoothnessMonitor.stop() }
      .onAppear { shell.workspace = WorkspaceLayout(width: geometry.size.width) }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .onAppear { Task { await PixelScenes.shared.run(state, shell) } }
#endif
      .onValueChange(of: geometry.size.width) { width in
        shell.workspace = WorkspaceLayout(width: width)
        shell.expanded = false
        shell.minimized = false
      }
      // The transfer center must outlive its dock when the last send ends.
      .sheet(isPresented: $shell.showingTransfers) {
        ReceivedSheet()
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.page, "transfers"))
#endif
      }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .pixelCommand("transfers") { shell.showingTransfers = $0 }
#endif
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .background(PixelAnchor(.page, "shell"))
#endif
      .fileImporter(isPresented: $shell.importing, allowedContentTypes: [.item]) { result in
        state.perform { try await state.host.importFile(result.get()) }
      }
    }
  }
}

struct RootTitle<Actions: View>: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var shell: AppNavigation
  let tab: AppNavigation.Tab
  var title: Text?
  @ViewBuilder let actions: () -> Actions
  var body: some View {
    HStack(spacing: 12) {
      if shell.tabletTabs {
        (title ?? Text(tab.title)).font(.title2.bold()).tracking(-0.35)
          .lineLimit(2)
          .frame(maxWidth: typeSize.isAccessibilitySize ? .infinity : TabletTabs.sideSpace - 28, alignment: .leading)
          .accessibilityAddTraits(.isHeader).accessibilityIdentifier("tablet-section-title")
      } else {
        Text(tab.title).font(.title2.bold()).tracking(-0.35)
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

struct TopActions: UIViewRepresentable {
  @Environment(\.colorScheme) private var scheme
  @Binding var layout: String
  var showLayout = true
  let covered: Bool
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
    view.accessibilityElementsHidden = covered
    view.isUserInteractionEnabled = !covered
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
