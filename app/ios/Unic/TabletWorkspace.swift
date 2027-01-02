import SwiftUI

/// Window geometry in points. The narrow tablet keeps the rail and opens a sheet.
struct WorkspaceLayout: Equatable {
  let width: CGFloat
  var expanded: Bool { width >= 600 }
  var detail: CGFloat { min(380, max(300, (width * 0.3).rounded())) }
  var side: Bool { expanded && width >= 12 * 4 + 72 + detail + 2 * 160 + 32 + 12 }
  var grid: CGFloat { expanded ? width - 108 - (side ? detail + 12 : 0) : width }

  static func columns(for width: CGFloat) -> Int {
    let available = width - 32 + 12
    var count = max(2, Int(ceil(available / 222)))
    while count > 2 && available / CGFloat(count) - 12 < 160 { count -= 1 }
    return count
  }
}

struct FilterRail: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @Binding var filter: SearchFilter
  private let symbols = ["square.grid.2x2", "doc.text", "link", "photo", "doc", "folder"]

  var body: some View {
    ScrollView {
      VStack(spacing: 2) {
        Text(ux("home.rail.filters")).font(.caption2.weight(.semibold))
          .tracking(0.4).foregroundStyle(.tertiary).frame(minHeight: 22)
        ForEach(Array((["all"] + HistoryKind.allCases.map(\.rawValue)).enumerated()), id: \.element) { index, key in
          let active = filter.kind == key
          let label = ux(key == "all" ? "home.rail.all" : "history.kind." + key)
          Button {
            if key == "all" { filter = SearchFilter() } else { filter.kind = active ? "all" : key }
          } label: {
            VStack(spacing: 4) {
              Image(systemName: symbols[index]).symbolVariant(active ? .fill : .none).font(.system(size: 18))
                .frame(width: 46, height: 32).background(active ? Color.secondary.opacity(0.15) : .clear, in: Capsule())
              Text(label).font(.caption2.weight(.medium)).multilineTextAlignment(.center)
                .lineLimit(typeSize.isAccessibilitySize ? 3 : 2)
            }.foregroundStyle(active ? Color.ink : .secondary)
              .frame(width: 60).frame(minHeight: 62).contentShape(Rectangle())
          }.buttonStyle(.plain).accessibilityLabel(label).accessibilityAddTraits(active ? .isSelected : [])
            .accessibilityIdentifier("rail-" + key)
        }
      }.padding(.horizontal, 6).padding(.top, 10).padding(.bottom, 156)
    }.scrollIndicators(.hidden, axes: .vertical)
      .frame(width: 72).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
  }
}

struct WideSearch: View {
  @Binding var query: String
  var focus: FocusState<Bool>.Binding
  let count: Int?
  let reset: () -> Void
  let close: () -> Void
  var body: some View {
    VStack(spacing: 8) {
      HStack(spacing: 10) {
        HStack(spacing: 8) {
          Glyph("search", 19).foregroundStyle(.secondary)
          TextField(ux("home.topBar.searchPlaceholder"), text: $query)
            .focused(focus).autocorrectionDisabled().textInputAutocapitalization(.never)
            .submitLabel(.search).accessibilityIdentifier("history-search-input")
          if !query.isEmpty {
            Button { query = "" } label: { Glyph("circle-x", 19).controlTarget() }
              .accessibilityLabel(ux("home.a11y.clearSearch"))
          }
        }.padding(.horizontal, 12).frame(minHeight: 44).background(
          Color(uiColor: .tertiarySystemFill), in: RoundedRectangle(cornerRadius: 12))
        Button(action: close) { Glyph("x", 20).controlTarget() }
          .accessibilityIdentifier("history-search-close").accessibilityLabel("Cancel")
      }
      HStack {
        if let count {
          Text(ux("home.search.resultCount", ["count": String(count)])).font(.subheadline)
            .accessibilityIdentifier("history-search-result-count")
        }
        Spacer()
        if !query.isEmpty { Button(ux("home.search.reset"), action: reset) }
      }.foregroundStyle(.secondary).frame(minHeight: 36)
    }.buttonStyle(.plain).padding(.horizontal, 16).padding(.vertical, 9)
  }
}

struct TabletDetail: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  let item: Clip?
  let showWords: (Clip) -> Void
  let send: (Clip) -> Void
  let edit: (Clip) -> Void
  let delete: (Clip) -> Void
  @State private var detailText: DetailText?
  @State private var imageID: String?
  @State private var copied = false

  var body: some View {
    Group {
      if let item {
        VStack(spacing: 0) {
          HStack(spacing: 12) {
            let kind = imageID == item.id ? HistoryKind.image : item.displayKind
            Glyph(kind == .text ? "file-text" : kind.icon, 20)
              .frame(width: 40, height: 40).background(Color.page, in: RoundedRectangle(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 4) {
              Text(source(item)).font(.body.weight(.semibold)).lineLimit(1)
              Text(item.age + " · " + item.bytes).font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer()
          }.padding(.horizontal, 20).padding(.top, 20).padding(.bottom, 12)
          ScrollView {
            Group {
              if item.kind.hasPrefix("directory") {
                FolderListing(clip: item)
              } else if [.image, .file, .group].contains(item.displayKind) {
                ImageDetail(clip: item).id("\(item.id)-\(item.revision)")
              } else {
                VStack(alignment: .leading, spacing: 10) {
                  let preview = detailText.flatMap { $0.id == item.id ? $0 : nil }
                  if let preview { DetailTextStats(bodyText: preview) }
                  DetailTextBody(preview: preview, fallback: item.title).font(.subheadline).lineSpacing(4)
                    .frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
                    .accessibilityIdentifier("workspace-preview")
                }
              }
            }.padding(16).background(Color.page, in: RoundedRectangle(cornerRadius: 16))
              .padding(.horizontal, 20).padding(.top, 4).padding(.bottom, 20)
          }
          Divider()
          let actions = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 6))
            : AnyLayout(HStackLayout(spacing: 8))
          actions {
            if item.canCopy || imageID == item.id && HistoryPreview.canCopy(item, state: state) {
              Button {
                state.perform { try await state.host.copyHistory(item.id); copied = true }
              } label: {
                Label(
                  ux(copied ? "home.card.copied" : "common.action.copy"),
                  systemImage: copied ? "checkmark" : "doc.on.doc"
                )
                  .font(.callout.weight(.semibold)).multilineTextAlignment(.center)
                  .frame(maxWidth: .infinity, minHeight: 50)
                  .foregroundStyle(Color.card).background(Color.ink, in: RoundedRectangle(cornerRadius: 14))
              }.accessibilityIdentifier("workspace-copy")
            }
            HStack(spacing: 8) {
              if item.displayKind == .text || item.displayKind == .url {
                Button { showWords(item) } label: {
                  Glyph("text-cursor", 21).frame(width: 50, height: 50).controlTarget()
                }.accessibilityLabel(ux("history.menu.selectText"))
              }
              if [.file, .image, .group].contains(item.displayKind) { SaveAction(clip: item).id(item.id) }
              Button {
                state.perform { try await state.shareClips([item]) }
              } label: {
                Glyph("share", 21).frame(width: 50, height: 50).controlTarget()
              }
                .accessibilityLabel("Share")
              Menu {
                Button("Send to") { send(item) }
                Button(item.pinned ? "Unpin" : "Pin") { state.pin(item) }
                Button(ux("history.tags.edit")) { edit(item) }
                Button("Delete", role: .destructive) { delete(item) }
              } label: { Glyph("ellipsis", 21).frame(width: 50, height: 50).controlTarget() }
                .accessibilityLabel(ux("common.action.more"))
            }
          }.buttonStyle(.plain).padding(.horizontal, 16).padding(.vertical, 10)
        }.onPreferenceChange(PreviewedImageID.self) { imageID = $0 }
        .task(id: item.id) {
          detailText = nil
          copied = false
          do {
            if item.displayKind == .text || item.displayKind == .url {
              let value = try await state.fullText(item.id)
              guard !Task.isCancelled else { return }
              let preview = await DetailText.measure(value.0, id: item.id, truncated: value.1)
              if !Task.isCancelled { detailText = preview }
            }
          } catch { if !Task.isCancelled { state.report(error) } }
        }
      } else {
        VStack(spacing: 10) {
          Glyph("clipboard", 44).foregroundStyle(.tertiary)
          Text(ux("home.detail.placeholderTitle")).font(.body.weight(.semibold))
            .accessibilityIdentifier("workspace-placeholder")
          Text(ux("home.detail.placeholderDesc")).font(.subheadline).foregroundStyle(.secondary).lineSpacing(3)
        }.multilineTextAlignment(.center).padding(.horizontal, 40)
          .frame(maxWidth: .infinity, maxHeight: .infinity)
      }
    }.background(Color.card).clipShape(RoundedRectangle(cornerRadius: 22))
  }

  private func source(_ item: Clip) -> String {
    if let name = state.devices.first(where: { $0.id == item.origin?.deviceId })?.title
      ?? item.sourceApplication?.name {
      return ux("home.detail.fromDevice", ["device": name])
    }
    return ux("home.detail.unknownDevice")
  }
}

/// Keep root navigation centered independently of the current title and actions.
struct TabletTabs: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  // 16 pt outer margin, 116 pt for localized titles, 12 pt gap on both sides.
  static let sideSpace: CGFloat = 144

  @EnvironmentObject private var shell: AppNavigation
  @Environment(\.accessibilityReduceMotion) private var reduced
  @Environment(\.colorScheme) private var scheme
  @Namespace private var selection
  @GestureState private var dragLocation: CGFloat?
  @State private var bounds = [AppNavigation.Tab: CGRect]()

  private func tab(at position: CGFloat) -> AppNavigation.Tab {
    bounds.min { abs($0.value.midX - position) < abs($1.value.midX - position) }?.key ?? shell.tab
  }

  var body: some View {
    let selected = dragLocation.map(tab(at:)) ?? shell.tab
    HStack(spacing: 0) {
      ForEach(AppNavigation.Tab.allCases, id: \.self) { tab in
        Button { shell.select(tab) } label: {
          Text(tab.title)
            .font(.callout.weight(.semibold))
            .foregroundStyle(tab == selected ? Color.blue : Color.ink)
            .lineLimit(typeSize.isAccessibilitySize ? 3 : 1).multilineTextAlignment(.center)
            .padding(.horizontal, typeSize.isAccessibilitySize ? 8 : 18).frame(minWidth: 72, minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("main-tab-" + tab.identifier)
        .accessibilityAddTraits(tab == shell.tab ? .isSelected : [])
        .background {
          if selected == tab {
            Capsule().fill(scheme == .dark ? Color.white.opacity(0.16) : Color.black.opacity(0.075))
              .padding(.vertical, 4)
              .matchedGeometryEffect(id: "selection", in: selection)
          }
        }
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named("tablet-tabs")) } action: { rect in
          bounds[tab] = rect
        }
      }
    }
    .padding(.horizontal, 4)
    .namedSpace("tablet-tabs")
    .animation(reduced ? nil : .interpolatingSpring(mass: 0.82, stiffness: 320, damping: 24), value: selected)
    .floatingGlass()
    .simultaneousGesture(DragGesture(minimumDistance: 8, coordinateSpace: .named("tablet-tabs"))
      .updating($dragLocation) { drag, location, _ in location = drag.location.x }
      .onEnded { shell.select(tab(at: $0.location.x)) })
    .padding(.horizontal, typeSize.isAccessibilitySize ? 12 : Self.sideSpace)
  }
}
