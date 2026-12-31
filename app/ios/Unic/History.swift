import SwiftUI

struct History: View {
  @AppStorage("unic.historyLayout") private var layout = "grid"
  @EnvironmentObject private var state: AppState
  @EnvironmentObject private var shell: AppNavigation
  @State private var searching = false
  @FocusState private var searchFocused: Bool
  @State private var filter = SearchFilter()
  @State private var selecting = false
  @State private var selection = Set<String>()
  @State private var tags = [String]()
  @State private var receiving = false
  @State private var opened: Clip?
  @State private var cursor: String?
  @State private var pageRevision = ""
  @State private var loading = true
  @State private var error = false
  @State private var deleting = [Clip]()
  @State private var sending: Clip?
  @State private var requestID = UUID()
  @State private var context: Clip?
  @State private var editor: Clip?
  @State private var picker: Clip?
  @State private var openRow: String?
  @State private var copiedID: String?
  @Environment(\.accessibilityReduceMotion) private var reduced
  private var key: HistoryKey {
    HistoryKey(query: state.query, revision: state.historyVersion, active: state.active, filter: filter)
  }
  private var showSuggestions: Bool {
    searching && state.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && filter.empty
  }
  private var selected: [Clip] { state.clips.filter { selection.contains($0.id) } }
  private var workspace: WorkspaceLayout { shell.workspace }
  private var immersive: Bool {
    searching || selecting || (opened != nil && !workspace.side) || context != nil || picker != nil
  }

  var body: some View {
    NavigationStack {
      GeometryReader { geo in
        if workspace.expanded { tablet } else { compactHistory(geo) }
      }
      .blur(radius: context == nil ? 0 : 16)
      .accessibilityHidden(context != nil || (!workspace.expanded && opened != nil))
      .overlay {
        if let context {
          HistoryContext(clip: context) { perform($0, on: context) }
            .transition(.scale(scale: 0.94).combined(with: .opacity))
        }
      }
      .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.85), value: context?.id)
      .toolbar(.hidden, for: .navigationBar)
      .navigationDestination(isPresented: Binding(get: { picker != nil }, set: { if !$0 { picker = nil } })) {
        if let picker { WordPicker(clip: picker) }
      }
      .sheet(item: $editor) { TagEditor(clip: $0) }
      .sheet(item: Binding(get: { workspace.expanded && !workspace.side ? opened : nil },
        set: { if shell.workspace.expanded && !shell.workspace.side { opened = $0 } })) { item in
        NavigationStack { Detail(clip: item) }.presentationDragIndicator(.visible)
      }
      .allowsHitTesting(workspace.expanded || opened == nil)
      .overlay {
        if !workspace.expanded, let opened {
          Detail(clip: opened, onClose: { present(nil) }).id(opened.id)
            .transition(reduced ? .opacity : .move(edge: .trailing))
        }
      }
      .onChange(of: immersive) { hide in
        shell.immersive = hide
        shell.minimized = false
      }
      .confirmationDialog(ux(deleting.count > 1 ? "home.deleteConfirm.batchTitle" : "home.deleteConfirm.singleTitle"),
        isPresented: Binding(get: { !deleting.isEmpty }, set: { if !$0 { deleting = [] } }),
        titleVisibility: .visible, presenting: deleting) { items in
        Button("Delete", role: .destructive) {
          leaveSelection()
          state.remove(items)
        }
      }
      .sheet(item: $sending) { SendSheet(clip: $0) }
      .sheet(isPresented: $receiving) { ReceivedSheet() }
      .task(id: key) { if state.active && state.historyVersion > 0 { await load() } }
      .task(id: copiedID) {
        guard let id = copiedID else { return }
        try? await Task.sleep(nanoseconds: 1_200_000_000)
        if !Task.isCancelled && copiedID == id { copiedID = nil }
      }
    }
  }

  private func compactHistory(_ geo: GeometryProxy) -> some View {
        ZStack(alignment: .top) {
          Color.page.ignoresSafeArea()
          if showSuggestions {
            ScrollView {
              Suggestions(filter: $filter).padding(.top, geo.safeAreaInsets.top + 52).padding(.bottom, 130)
            }.accessibilityIdentifier("history-search-shortcuts")
          } else {
            collection(width: geo.size.width)
            if state.clips.isEmpty && !loading && !error {
              EmptyHistory(searching: searching, query: state.query)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .offset(y: searching ? 0 : 2.5 + geo.safeAreaInsets.bottom / 2)
                .allowsHitTesting(false)
            }
          }
          if selecting {
            selectionBar
          } else if searching {
            if !showSuggestions { Filters(filter: $filter, tags: tags, count: state.clips.count) }
          } else {
            RootTitle(tab: .clipboard) {
              TopActions(layout: $layout,
            search: {
              searching = true; searchFocused = true
            }, select: { selecting = true }, received: { receiving = true }
          )
                .frame(width: 98, height: 44)
            }
          }
          if searching && !selecting {
            SearchDock(query: $state.query, focus: $searchFocused, close: closeSearch)
              .frame(maxHeight: .infinity, alignment: .bottom)
              .transition(.move(edge: .bottom).combined(with: .opacity))
          } else if selecting {
            selectionActions.frame(maxHeight: .infinity, alignment: .bottom)
          }
        }
        .animation(reduced ? nil : .easeInOut(duration: 0.22), value: searching)
        .simultaneousGesture(DragGesture(minimumDistance: 30).onEnded { pan in
          if searching && pan.startLocation.y < 115 && pan.translation.height > 75 { closeSearch() }
        })
  }

  private var tablet: some View {
    VStack(spacing: 0) {
      if selecting { selectionBar.padding(.top, 4) } else if searching {
        WideSearch(query: $state.query, focus: $searchFocused, count: state.clips.count,
          reset: { state.query = ""; filter = SearchFilter() }, close: closeSearch)
      } else {
        RootTitle(
          tab: .clipboard, title: filter.kind == "all" ? Text("All items") : Text(ux("history.kind." + filter.kind))
        ) {
          TopActions(layout: $layout, showLayout: false,
            search: {
              searching = true; searchFocused = true
            }, select: { selecting = true }, received: { receiving = true }
          )
            .frame(width: 98, height: 44)
        }
      }
      HStack(spacing: 12) {
        FilterRail(filter: $filter)
        ZStack {
          Color.card
          collection(width: workspace.grid)
          if state.clips.isEmpty && !loading && !error {
            EmptyHistory(searching: searching, query: state.query).allowsHitTesting(false)
          }
          if selecting { selectionActions.frame(maxHeight: .infinity, alignment: .bottom).padding(.bottom, 12) }
        }.frame(width: workspace.grid).clipShape(RoundedRectangle(cornerRadius: 22))
        if workspace.side {
          TabletDetail(item: opened.flatMap { item in state.clips.first { $0.id == item.id } },
            showWords: { picker = $0 }, send: { sending = $0 }, edit: { editor = $0 }, delete: { deleting = [$0] })
            .frame(width: workspace.detail)
        }
      }.padding(12)
    }.background(Color.page.ignoresSafeArea())
  }

  @ViewBuilder private func collection(width: CGFloat) -> some View {
    let top: CGFloat = workspace.expanded ? 14 : selecting ? 58 : searching ? 90 : 62
    if workspace.expanded || layout == "grid" {
      let columns = WorkspaceLayout.columns(for: width)
      ScrollView {
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: columns), spacing: 12) {
          ForEach(state.clips) { clip in
            link(clip) {
              HistoryCard(clip: clip, latest: state.clips.first?.id == clip.id, selecting: selecting,
                selected: selecting ? selection.contains(clip.id) : workspace.expanded && opened?.id == clip.id,
                          copied: copiedID == clip.id, recessed: workspace.expanded)
            }
          }
        }.padding(.horizontal, 16).padding(.top, top)
        footer.padding(.bottom, 116)
      }.trackDock(shell).refreshable { await load() }
    } else {
      List {
        ForEach(groups, id: \.title) { group in
          Section(group.title) {
            ForEach(group.items) { clip in
              SwipeRow(id: clip.id, open: $openRow, enabled: !selecting, compact: layout == "compact",
                       copy: { copy(clip) }, more: { context = clip }, delete: { state.remove([clip]) }, content: {
                link(clip) {
                    HistoryRow(
                      clip: clip, compact: layout == "compact", selecting: selecting,
                      selected: selection.contains(clip.id))
                }
              }).listRowInsets(EdgeInsets()).listRowSeparator(.hidden)
            }
          }
        }
        footer.padding(.bottom, 100).listRowBackground(Color.clear)
      }.safeAreaInset(edge: .top, spacing: 0) { Color.clear.frame(height: top - 12) }
        .trackDock(shell).refreshable { await load() }
    }
  }
}

extension History {
  private func present(_ item: Clip?) {
    guard !workspace.expanded else { opened = item; return }
    withAnimation(reduced ? nil : .easeOut(duration: 0.26)) { opened = item }
  }

  private func closeSearch() {
    searchFocused = false
    state.query = ""
    filter = SearchFilter()
    searching = false
  }
  private func leaveSelection() { selecting = false; selection.removeAll() }

  private func copy(_ clip: Clip) {
    state.perform {
      try await state.host.copyHistory(clip.id)
      copiedID = clip.id
      UINotificationFeedbackGenerator().notificationOccurred(.success)
    }
  }

  private var selectionBar: some View {
    let all = !state.clips.isEmpty && selected.count == state.clips.count
    return HStack(spacing: 8) {
      Button { selection = all ? [] : Set(state.clips.map(\.id)) } label: {
        Text(ux(all ? "home.topBar.deselectAll" : "common.action.selectAll"))
          .font(.system(size: 16, weight: .semibold)).padding(.horizontal, 16).frame(height: 44)
      }.floatingGlass().accessibilityIdentifier("history-select-all")
      Text(ux("home.topBar.selectedCount", ["n": "\(selected.count)"])).font(.system(size: 17, weight: .semibold))
        .lineLimit(1).frame(maxWidth: .infinity)
      Button(action: leaveSelection) {
        Glyph("check", 22).foregroundStyle(Color(uiColor: .systemBackground)).frame(width: 44, height: 44)
          .background(Color.ink, in: Circle())
      }.accessibilityIdentifier("history-select-done").accessibilityLabel(ux("common.action.done"))
    }.padding(.horizontal, 16).buttonStyle(.plain)
  }

  private var selectionActions: some View {
    HStack(spacing: 20) {
      batchButton("copy", "copy", ux("common.action.copy")) {
        if let first = selected.first { copy(first); leaveSelection() }
      }
      batchButton("share", "share", ux("common.action.share")) {
        let items = selected
        state.perform { try await state.shareClips(items) }
      }
      batchButton("send", "send", ux("home.detail.sendTo")) { sending = selected.first }
      batchButton("delete", "trash-2", ux("common.action.delete")) { deleting = selected }
    }.disabled(selected.isEmpty).opacity(selected.isEmpty ? 0.48 : 1)
      .padding(.bottom, 2)
  }

  private func batchButton(_ id: String, _ icon: String, _ title: String, action: @escaping () -> Void) -> some View {
    Button(action: action) {
      Glyph(icon, 22).foregroundStyle(id == "delete" ? Color.red : .primary).frame(width: 52, height: 52)
    }.buttonStyle(.plain).floatingGlass().accessibilityIdentifier("history-batch-" + id).accessibilityLabel(title)
  }

  @ViewBuilder private var footer: some View {
    if error { Button("Couldn’t load history. Try again.") { Task { await load() } } }
    if let cursor, !loading { Button("Load more") { Task { await load(after: cursor) } } }
    if loading { ProgressView().frame(maxWidth: .infinity) }
  }

  private struct DayGroup {
    let title: String
    var items: [Clip]
  }

  private var groups: [DayGroup] {
    let calendar = Calendar.current
    let grouped = Dictionary(grouping: state.clips) { item in
      item.pinned ? Date.distantFuture : calendar.startOfDay(for: item.date)
    }
    return grouped.keys.sorted(by: >).map { day in
      let title: String
      if day == .distantFuture {
        title = ux("history.tags.pin")
      } else if calendar.isDateInToday(day) {
        title = ux("history.filter.date.today")
      } else if calendar.isDateInYesterday(day) {
        title = ux("history.filter.date.yesterday")
      } else {
        title = day.formatted(date: .abbreviated, time: .omitted)
      }
      return DayGroup(title: title, items: grouped[day] ?? [])
    }
  }

  private func link<Content: View>(_ clip: Clip, @ViewBuilder content: () -> Content) -> some View {
    let tap = {
      if openRow != nil { openRow = nil; return }
      if selecting {
        if !selection.insert(clip.id).inserted { selection.remove(clip.id) }
      } else { searchFocused = false; present(clip) }
    }
    return content().contentShape(Rectangle())
      .accessibilityElement(children: .combine).accessibilityAddTraits(.isButton)
      .accessibilityIdentifier((workspace.expanded || layout == "grid" ? "history-card-" : "history-row-") + clip.id)
      .accessibilityAction { tap() }
      .modifier(HistoryPress(tap: tap, doubleTap: {
        guard !selecting else { return }
        if !workspace.side { opened = nil }
        copy(clip)
      }, hold: {
        guard !selecting else { return }
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        context = clip
      }))
      .accessibilityAction(named: Text(ux("common.action.more"))) { context = clip }
  }

  private func perform(_ action: HistoryContext.Action, on clip: Clip) {
    context = nil
    switch action {
    case .close: return
    case .details: present(clip)
    case .copy: copy(clip)
    case .send: sending = clip
    case .select: selection = [clip.id]; selecting = true
    case .words: picker = clip
    case .tags: editor = clip
    case .pin, .share, .star, .delete, .plain: changeItem(action, clip: clip)
    }
  }

  private func changeItem(_ action: HistoryContext.Action, clip: Clip) {
    switch action {
    case .pin: state.pin(clip)
    case .share: state.perform { try await state.shareClips([clip]) }
    case .star: state.toggleTag(clip, "starred")
    case .delete: state.remove([clip])
    case .plain:
      state.perform {
        let (text, truncated) = try await state.fullText(clip.id)
        guard !truncated && !text.isEmpty else { throw NativeFailure.clipboard }
        try await state.host.copyLocalText(text)
      }
    default: return
    }
  }

  private func load(after: String? = nil) async {
    let expected = key
    let id = UUID()
    requestID = id
    loading = true
    error = false
    defer { if id == requestID { loading = false } }
    do {
      if !expected.query.isEmpty { try await Task.sleep(nanoseconds: 180_000_000) }
      let peerIDs = state.devices.map(\.id)
      let result = try await state.host.withEngine { engine in
        try expected.fetch(engine, after: after, peers: peerIDs)
      }
      let page = result.page
      guard requestID == id, !Task.isCancelled, expected == key else { return }
      if after != nil && page.historyRevision != pageRevision { await load(); return }
      apply(result, expecting: expected, firstPage: after == nil)
      if after == nil && expected.query.isEmpty && expected.filter.empty {
        await Task.yield()
        if requestID == id && expected == key { UnicStartup.finish("") }
      }
    } catch {
      guard !Task.isCancelled, requestID == id, expected == key else { return }
      if after == nil { state.clips = []; cursor = nil }
      self.error = true
    }
  }

  private func apply(_ result: HistoryResults, expecting expected: HistoryKey, firstPage: Bool) {
    let clips = result.clips
    let page = result.page
    tags = result.tags
    let matching = clips.filter { expected.filter.kind == "all" || $0.displayKind.rawValue == expected.filter.kind }
    state.clips = firstPage ? matching : state.clips + matching
    if selecting { selection.formIntersection(state.clips.map(\.id)) }
    if expected.query.isEmpty && expected.filter.empty {
      state.clips = state.clips.filter(\.pinned) + state.clips.filter { !$0.pinned }
    }
    pageRevision = page.historyRevision
    cursor = page.nextCursor?.isEmpty == false ? page.nextCursor : nil
  }
}
