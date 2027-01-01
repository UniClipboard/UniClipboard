import SwiftUI

struct History: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @AppStorage("unic.historyLayout") private var layout = "grid"
  @EnvironmentObject private var state: AppState
  @EnvironmentObject private var shell: AppNavigation
  @Environment(\.calendar) private var calendar
  @Environment(\.locale) private var locale
  @StateObject private var items = HistoryItems()
  @State private var query = ""
  @State private var searching = false
  @FocusState private var searchFocused: Bool
  @State private var filter = SearchFilter()
  @State private var selecting = false
  @State private var selection = Set<String>()
  @State private var tags = [String]()
  @Namespace private var details
  @State private var taps = HistoryTaps()
  @State private var opened: Clip?
  @State private var cursor: String?
  @State private var pageRevision = ""
  @State private var loading = true
  @State private var decodingPhotos = Set<String>()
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
    HistoryKey(query: query, revision: state.historyVersion, active: state.active, filter: filter)
  }
  private var showSuggestions: Bool {
    searching && query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && filter.empty
  }
  private var selected: [Clip] { items.clips.filter { selection.contains($0.id) } }
  private var pendingPhotos: [UUID] {
    guard !searching, !selecting, filter.empty || filter.kind == "image" || filter.kind == "file" else { return [] }
    return state.pendingPhotos
  }
  private var showEmpty: Bool {
    pendingPhotos.isEmpty && items.clips.isEmpty && cursor == nil && !loading && !error
  }
  private var resultCount: Int? {
    items.clips.isEmpty && (cursor != nil || loading || error) ? nil : items.clips.count
  }
  private var workspace: WorkspaceLayout { shell.workspace }
  private var covered: Bool { shell.expanded || context != nil || (!workspace.expanded && opened != nil) }
  private var immersive: Bool {
    searching || selecting || (opened != nil && !workspace.side) || context != nil || picker != nil
  }

  var body: some View {
    NavigationStack {
      GeometryReader { geo in
        if workspace.expanded { tablet } else { compactHistory(geo) }
      }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .background(PixelAnchor(.list, "history"))
      .onReceive(PixelScenes.shared.command) { key, show in
        let text = show ? items.clips.first { $0.kind == "text" } : nil
        switch key {
        case "history-words": picker = text
        case "history-tags": editor = text
        case "history-send": sending = text
        case "incoming": state.incoming = text
        case "tablet-detail": opened = text
        case "phone-detail" where show: opened = text
        case "image-detail" where show: opened = items.clips.first { $0.kind != "text" }
        default: break
        }
      }
#endif
      .blur(radius: context == nil ? 0 : 16).accessibilityElement(children: .contain)
      .accessibilityHidden(covered)
      .overlay {
        if let context {
          HistoryContext(clip: context) { perform($0, on: context) }
            .accessibilityElement(children: .contain).accessibilityAddTraits(.isModal)
            .transition(reduced ? .opacity : .scale(scale: 0.94).combined(with: .opacity))
        }
      }
      .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.85), value: context?.id)
      .toolbar(.hidden, for: .navigationBar)
      .navigationDestination(isPresented: Binding(get: { picker != nil }, set: { if !$0 { picker = nil } })) {
        if let picker {
          WordPicker(clip: picker)
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, "history-words"))
#endif
        }
      }
      .sheet(item: $editor) {
        TagEditor(clip: $0)
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.page, "history-tags"))
#endif
      }
      .sheet(item: Binding(get: { workspace.expanded && !workspace.side ? opened : nil },
        set: { if shell.workspace.expanded && !shell.workspace.side { opened = $0 } })) { item in
        NavigationStack { Detail(clip: item, items: items) }.presentationDragIndicator(.visible)
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.page, "tablet-detail"))
#endif
      }
      .modifier(HistoryPresentation(opened: $opened, items: items, expanded: workspace.expanded, namespace: details))
      .simultaneousGesture(DragGesture(minimumDistance: 12).onChanged { _ in taps.cancel() })
      .onValueChange(of: shell.showingTransfers) { _ in taps.cancel() }
      .onValueChange(of: shell.tab) { _ in taps.cancel() }
      .onValueChange(of: shell.expanded) { _ in taps.cancel() }
      .onValueChange(of: key) { _ in taps.cancel() }
      .onValueChange(of: selecting) { _ in taps.cancel() }
      .onValueChange(of: searching) { _ in taps.cancel() }
      .onValueChange(of: openRow) { _ in taps.cancel() }
      .confirmationDialog(ux(deleting.count > 1 ? "home.deleteConfirm.batchTitle" : "home.deleteConfirm.singleTitle"),
        isPresented: Binding(get: { !deleting.isEmpty }, set: { if !$0 { deleting = [] } }),
        titleVisibility: .visible, presenting: deleting) { items in
        Button("Delete", role: .destructive) {
          leaveSelection()
          state.remove(items)
        }
      }
      .sheet(item: $sending) {
        SendSheet(clip: $0)
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.page, "history-send"))
#endif
      }
      .task(id: copiedID) {
        guard let id = copiedID else { return }
        try? await Task.sleep(nanoseconds: 1_200_000_000)
        if !Task.isCancelled && copiedID == id { copiedID = nil }
      }
    }
    .task(id: key) { if state.active && state.historyVersion > 0 { await load() } }
    .onValueChange(of: immersive) { hide in
      shell.immersive = hide
      shell.minimized = false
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
            if showEmpty {
              EmptyHistory(searching: searching, query: query)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .offset(y: searching ? 0 : 2.5 + geo.safeAreaInsets.bottom / 2)
                .allowsHitTesting(false)
            }
          }
          if searching && !selecting {
            SearchDock(query: $query, focus: $searchFocused, close: closeSearch)
              .frame(maxHeight: .infinity, alignment: .bottom)
              .transition(.move(edge: .bottom).combined(with: .opacity))
          } else if selecting {
            selectionActions.frame(maxHeight: .infinity, alignment: .bottom)
          }
        }
        .safeAreaInset(edge: .top, spacing: 0) {
          if selecting {
            selectionBar
          } else if searching {
            if !showSuggestions { Filters(filter: $filter, tags: tags, count: resultCount) }
          } else {
            RootTitle(tab: .clipboard) {
              TopActions(layout: $layout, covered: covered, search: { searching = true; searchFocused = true },
                select: { selecting = true }, received: { shell.showingTransfers = true })
                .frame(width: 98, height: 44)
#if UNIC_UI_GATE && targetEnvironment(simulator)
                .background(PixelAnchor(.action, "history-actions"))
#endif
            }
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
        WideSearch(query: $query, focus: $searchFocused, count: resultCount,
          reset: { query = ""; filter = SearchFilter() }, close: closeSearch)
      } else {
        RootTitle(
          tab: .clipboard, title: filter.kind == "all" ? Text("All items") : Text(ux("history.kind." + filter.kind))
        ) {
          TopActions(layout: $layout, showLayout: false, covered: covered,
            search: {
              searching = true; searchFocused = true
            }, select: { selecting = true }, received: { shell.showingTransfers = true }
          )
            .frame(width: 98, height: 44)
        }
      }
      HStack(spacing: 12) {
        FilterRail(filter: $filter)
        ZStack {
          Color.card
          collection(width: workspace.grid)
          if showEmpty {
            EmptyHistory(searching: searching, query: query).allowsHitTesting(false)
          }
          if selecting { selectionActions.frame(maxHeight: .infinity, alignment: .bottom).padding(.bottom, 12) }
        }.frame(width: workspace.grid).clipShape(RoundedRectangle(cornerRadius: 22))
        if workspace.side {
          TabletDetail(item: opened.flatMap { items[$0.id] },
            showWords: { picker = $0 }, send: { sending = $0 }, edit: { editor = $0 }, delete: { deleting = [$0] })
            .frame(width: workspace.detail)
        }
      }.padding(12)
    }.background(Color.page.ignoresSafeArea())
  }

  private func collection(width: CGFloat) -> some View {
    ScrollViewReader { reader in
      historyContent(width: width)
        .onValueChange(of: state.pendingPhotos.first) { id in
          if let id, pendingPhotos.contains(id) { reader.scrollTo(id, anchor: .top) }
        }
    }
  }

  @ViewBuilder private func historyContent(width: CGFloat) -> some View {
    if workspace.expanded || layout == "grid" {
      let columns = typeSize.isAccessibilitySize ? max(1, Int(width / 300)) : WorkspaceLayout.columns(for: width)
      ScrollView {
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: columns), spacing: 12) {
          ForEach(pendingPhotos, id: \.self) { _ in
            PhotoSkeleton(row: false, compact: false, recessed: workspace.expanded)
          }
          ForEach(items.clips) { clip in
            link(clip) {
              HistoryCard(clip: clip, latest: items.clips.first?.id == clip.id, selecting: selecting,
                selected: selecting ? selection.contains(clip.id) : workspace.expanded && opened?.id == clip.id,
                copied: copiedID == clip.id, recessed: workspace.expanded,
                covered: !workspace.expanded && opened != nil, previewFinished: previewCompletion(clip))
            }
          }
        }.padding(.horizontal, 16).padding(.top, 14)
        footer.padding(.bottom, 116)
      }.accessibilityHidden(covered).trackDock(shell).refreshable { await load() }
    } else {
      let today = calendar.startOfDay(for: .now)
      List {
        ForEach(dayGroups(today: today)) { group in
          Section(group.title) {
            if group.id == today {
              ForEach(pendingPhotos, id: \.self) { _ in
                PhotoSkeleton(row: true, compact: layout == "compact", recessed: false)
                  .historyRowFrame(compact: layout == "compact")
                  .historyRowSeparator(compact: layout == "compact")
                  .listRowInsets(EdgeInsets()).listRowSeparator(.hidden)
              }
            }
            ForEach(group.items) { clip in
              SwipeRow(id: clip.id, open: $openRow, enabled: !selecting, compact: layout == "compact",
                       copy: HistoryPreview.canCopy(clip, state: state) ? { copy(clip) } : nil, more: { context = clip },
                       delete: { state.remove([clip]) }, content: {
                link(clip) {
                    HistoryRow(
                      clip: clip, compact: layout == "compact", selecting: selecting,
                      selected: selection.contains(clip.id), previewFinished: previewCompletion(clip))
                }
              }).listRowInsets(EdgeInsets()).listRowSeparator(.hidden)
            }
          }
        }
        footer.padding(.bottom, 100).listRowBackground(Color.clear)
      }.accessibilityHidden(covered).trackDock(shell).refreshable { await load() }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.significantTimeChangeNotification)) { _ in
          items.refreshDays()
        }
    }
  }
}

extension History {
  private func dayGroups(today: Date) -> [HistoryItems.DayGroup] {
    var groups = items.groups(calendar: calendar, locale: locale)
    if !pendingPhotos.isEmpty && !groups.contains(where: { $0.id == today }) {
      let index = groups.first?.id == .distantFuture ? 1 : 0
      groups.insert(.init(id: today, title: ux("history.filter.date.today"), items: []), at: index)
    }
    return groups
  }

  private func previewCompletion(_ clip: Clip) -> (() -> Void)? {
    guard decodingPhotos.contains(clip.id) else { return nil }
    return { decodingPhotos.remove(clip.id) }
  }

  private func closeSearch() {
    searchFocused = false
    query = ""
    filter = SearchFilter()
    searching = false
  }
  private func leaveSelection() { selecting = false; selection.removeAll() }

  private func copy(_ clip: Clip) {
    guard HistoryPreview.canCopy(clip, state: state) else { return }
    historyEvent("copy")
    state.perform {
      try await state.host.copyHistory(clip.id)
      historyEvent("copied")
      copiedID = clip.id
      UINotificationFeedbackGenerator().notificationOccurred(.success)
    }
  }

  private var selectionBar: some View {
    HistorySelectionBar(items: items, selection: $selection, leaveSelection: leaveSelection)
  }

  private var selectionActions: some View {
    let single = selection.count == 1 ? selection.first.flatMap { items[$0] } : nil
    let copyEnabled = single.map { HistoryPreview.canCopy($0, state: state) } ?? false
    return VStack(spacing: 8) {
      if selection.count > 1 {
        Text("Select one item to copy or send.").font(.footnote).multilineTextAlignment(.center)
          .padding(.horizontal, 12).padding(.vertical, 6).floatingGlass()
          .accessibilityIdentifier("history-single-only")
      }
      HStack(spacing: 20) {
        batchButton("copy", "copy", ux("common.action.copy")) {
          guard let single, HistoryPreview.canCopy(single, state: state) else { return }
          copy(single)
          leaveSelection()
        }.disabled(!copyEnabled).opacity(copyEnabled ? 1 : 0.48)
        batchButton("share", "share", ux("common.action.share")) {
          let batch = selected
          state.perform { try await state.shareClips(batch) }
        }
        batchButton("send", "send", ux("home.detail.sendTo")) {
          sending = single
        }.disabled(single == nil).opacity(single == nil ? 0.48 : 1)
        batchButton("delete", "trash-2", ux("common.action.delete")) { deleting = selected }
      }.disabled(selection.isEmpty).padding(.bottom, 2)
    }
  }

  private func batchButton(_ id: String, _ icon: String, _ title: String, action: @escaping () -> Void) -> some View {
    Button(action: action) {
      Glyph(icon, 22).foregroundStyle(id == "delete" ? Color.red : .primary)
        .frame(width: 52, height: 52).contentShape(Rectangle())
    }.buttonStyle(.plain).floatingGlass().accessibilityIdentifier("history-batch-" + id).accessibilityLabel(title)
  }

  @ViewBuilder private var footer: some View {
    if error { Button("Couldn’t load history. Try again.") { Task { await load() } } }
    if let cursor, !loading {
      Button("Load more") { Task { await load(after: cursor) } }.accessibilityIdentifier("history-load-more")
    }
    if loading && pendingPhotos.isEmpty { ProgressView().frame(maxWidth: .infinity) }
  }

  private func link<Content: View>(_ clip: Clip, @ViewBuilder content: () -> Content) -> some View {
    let tap = {
      if openRow != nil { openRow = nil; return }
      if selecting {
        if !selection.insert(clip.id).inserted { selection.remove(clip.id) }
      } else {
        historyEvent("open")
        searchFocused = false
        opened = clip
      }
    }
    return content().opacity(decodingPhotos.contains(clip.id) ? 0 : 1)
      .overlay {
        if decodingPhotos.contains(clip.id) {
          PhotoSkeleton(row: !workspace.expanded && layout != "grid", compact: layout == "compact",
                        recessed: workspace.expanded)
        }
      }
      .contentShape(Rectangle())
      .accessibilityElement(children: .combine).accessibilityAddTraits(.isButton)
      .accessibilityIdentifier((workspace.expanded || layout == "grid" ? "history-card-" : "history-row-") + clip.id)
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .background(PixelAnchor(.card, "item-" + clip.kind))
#endif
      .accessibilityAddTraits(selecting && selection.contains(clip.id) ? .isSelected : [])
      .accessibilityHidden(covered).accessibilityAction { taps.cancel(); tap() }
      .modifier(HistoryPress(id: clip.id, taps: taps, immediate: selecting || openRow != nil, prepare: {
        if searching && !workspace.expanded { searchFocused = false }
      }, tap: tap, doubleTap: {
        copy(clip)
      }, hold: {
        guard !selecting else { return }
        historyEvent("hold")
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        context = clip
      }))
      .modifier(HistorySource(id: clip.id, namespace: details))
      .modifier(HistoryAccessibilityActions(clip: clip, selecting: selecting,
        copy: { copy(clip) }, more: { taps.cancel(); context = clip }))
  }

  private func perform(_ action: HistoryContext.Action, on clip: Clip) {
    context = nil
    switch action {
    case .close: return
    case .details: opened = clip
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
      guard clip.canCopyPlain else { return }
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
      let result = try await state.host.withEngine { engine in
        try expected.fetch(engine, after: after)
      }
      let page = result.page
      guard requestID == id, !Task.isCancelled, expected == key else { return }
      if after != nil && page.historyRevision != pageRevision { await load(); return }
      let matching = try await result.matching(expected.filter.kind, state: state)
      guard requestID == id, !Task.isCancelled, expected == key else { return }
      apply(result, matching: matching, firstPage: after == nil)
      if after == nil {
        let imported = state.historyPageFinished()
        if !imported.isEmpty || !decodingPhotos.isEmpty {
          decodingPhotos = decodingPhotos.union(imported).intersection(
            matching.lazy.filter { $0.displayKind == .file || $0.displayKind == .image }.map(\.id))
        }
      }
      if after == nil && expected.query.isEmpty && expected.filter.empty {
        await Task.yield()
        if requestID == id && expected == key { UnicStartup.finish("") }
      }
    } catch {
      guard !Task.isCancelled, requestID == id, expected == key else { return }
      if after == nil {
        _ = state.historyPageFinished()
        decodingPhotos.removeAll()
        items.apply([], first: true, pinsFirst: false)
        selection.removeAll()
        cursor = nil
      }
      self.error = true
    }
  }

  private func apply(_ result: HistoryResults, matching: [Clip], firstPage: Bool) {
    let page = result.page
    tags = result.tags
    items.apply(matching, first: firstPage, pinsFirst: key.query.isEmpty && key.filter.empty)
    if selecting && firstPage { selection = selection.filter { items[$0] != nil } }
    pageRevision = page.historyRevision
    cursor = page.nextCursor?.isEmpty == false ? page.nextCursor : nil
  }
}

// A decoded file changes the actions of this row without refreshing the whole history.
private struct HistoryAccessibilityActions: ViewModifier {
  @EnvironmentObject private var state: AppState
  @State private var previewID: String?
  let clip: Clip
  let selecting: Bool
  let copy, more: () -> Void

  func body(content: Content) -> some View {
    content
      .onPreferenceChange(PreviewedImageID.self) { previewID = $0 }
      .accessibilityActions {
        if !selecting {
          if clip.canCopy || previewID == clip.id && HistoryPreview.canCopy(clip, state: state) {
            Button(ux("common.action.copy"), action: copy)
          }
          Button(ux("common.action.more"), action: more)
        }
      }
  }
}
