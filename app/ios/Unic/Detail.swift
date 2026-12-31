import SwiftUI

extension AppState {
  func toggleTag(_ item: Clip, _ tag: String) {
    perform {
      var tags = (item.tags ?? []).filter { $0 != tag }
      if item.tags?.contains(tag) != true { tags.append(tag) }
      let payload = try request(["id": item.id, "expected_revision": item.revision, "tags": tags])
      try await self.host.withEngine { engine in
        _ = try callGoString { engine.updateHistoryItem(payload, error: $0) }
      }
    }
  }

  func pin(_ clip: Clip) { toggleTag(clip, "pinned") }

  func fullText(_ id: String) async throws -> (String, Bool) {
    let fields = try await host.withEngine { engine in
      try object(callGoString { engine.readHistoryFullText(id, maxBytes: 2_097_152, error: $0) })
    }
    return (fields["text"] as? String ?? "", fields["truncated"] as? Bool == true)
  }

  func remove(_ clips: [Clip]) {
    perform {
      try await self.host.withEngine { engine in
        for item in clips { try engine.deleteHistoryItem(item.id, expectedRevision: item.revision) }
      }
    }
  }
}

struct Detail: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let clip: Clip
  @State private var text = ""
  @State private var imagePath: String?
  @State private var sending = false
  @State private var copied = false
  @State private var truncated = false
  @State private var selectingText = false
  @State private var delete = false
  @State private var tagging = false
  private var current: Clip { state.clips.first { $0.id == clip.id } ?? clip }
  private var starred: Bool { current.tags?.contains("starred") == true }
  private var kind: HistoryKind { clip.displayKind }
  private var source: String {
    let peer = state.devices.first { $0.id == clip.origin?.deviceId }
    if let name = peer?.title ?? clip.sourceApplication?.name, !name.isEmpty {
      return ux("home.detail.fromDevice", ["device": name])
    }
    return ux("home.detail.unknownDevice")
  }
  var body: some View {
    ZStack {
      Color.page.ignoresSafeArea()
      VStack(spacing: 0) {
        title
        ScrollView {
          VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 12) {
              Glyph(clip.origin?.deviceId == nil ? "smartphone" : "laptop", 22)
                .frame(width: 40, height: 40).background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
              VStack(alignment: .leading, spacing: 3) {
                Text(source).font(.system(size: 14, weight: .semibold)).lineLimit(1)
                Text(clip.age + " · " + clip.bytes).font(.system(size: 12)).foregroundStyle(.secondary)
              }
              Spacer(minLength: 0)
              HStack(spacing: 5) {
                Glyph(kind.icon, 14).foregroundStyle(kind.tint)
                Text(kind.title).font(.system(size: 12, weight: .medium))
              }.padding(.horizontal, 10).frame(height: 28).background(.quaternary, in: Capsule())
            }.padding(.horizontal, 4)
            if let imagePath {
              ImageDetail(path: imagePath)
            } else if clip.kind.hasPrefix("directory") {
              FolderListing(clip: clip)
            } else {
              Text(text.isEmpty ? clip.title : text).lineSpacing(6).textSelection(.enabled)
                .font(.system(size: 17)).frame(maxWidth: .infinity, minHeight: 26, alignment: .leading)
                .padding(18).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
            }
            if kind == .text || kind == .url {
              HStack(spacing: 14) {
                Text(ux("home.detail.stats.chars", ["count": "\(text.utf16.count)"]))
                Text(ux("home.detail.stats.lines", ["count": "\(text.components(separatedBy: .newlines).count)"]))
              }.font(.system(size: 13)).foregroundStyle(.secondary).padding(.horizontal, 6)
            }
            if truncated { Text("Preview truncated").font(.footnote).foregroundStyle(.secondary) }
          }.padding(.horizontal, 16).padding(.vertical, 12)
        }
        bar
      }
    }
    .toolbar(.hidden, for: .navigationBar)
    .sheet(isPresented: $sending) { SendSheet(clip: current) }
    .sheet(isPresented: $tagging) { TagEditor(clip: current) }
    .navigationDestination(isPresented: $selectingText) { WordPicker(clip: current) }
    .confirmationDialog(ux("home.deleteConfirm.singleTitle"), isPresented: $delete, titleVisibility: .visible) {
      Button("Delete", role: .destructive) { state.remove([current]); dismiss() }
    }
    .task(id: clip.id) {
      do {
        if kind == .image {
          let path = try object(await state.host.imagePreview(clip.id))["path"] as? String
          if !Task.isCancelled { imagePath = path }
        } else if kind == .text || kind == .url {
          let result = try await state.fullText(clip.id)
          if !Task.isCancelled { (text, truncated) = result }
        }
      } catch { if !Task.isCancelled { state.report(error) } }
    }
  }

  private var title: some View {
    HStack(spacing: 10) {
      Button { dismiss() } label: { Glyph("chevron-left", 22).frame(width: 44, height: 44) }
        .accessibilityIdentifier("detail-back").accessibilityLabel("Back")
        .background(Color.card.opacity(0.68), in: Circle())
      Text(kind.title).font(.system(size: 17, weight: .semibold)).frame(maxWidth: .infinity)
      HStack(spacing: 0) {
        Button { state.toggleTag(current, "starred") } label: {
          Group {
            if starred { Image(systemName: "star.fill").foregroundStyle(.orange) } else { Glyph("star", 20) }
          }.frame(width: 40, height: 40)
        }.accessibilityIdentifier("detail-star").accessibilityLabel(ux("home.detail.star"))
        Menu {
          Button { state.pin(current) } label: { Label(current.pinned ? "Unpin" : "Pin", systemImage: "pin") }
          Button { tagging = true } label: { Label(ux("history.tags.filter"), systemImage: "tag") }
          Button(role: .destructive) { delete = true } label: { Label("Delete", systemImage: "trash") }
        } label: { Glyph("ellipsis", 20).frame(width: 40, height: 40) }
          .accessibilityIdentifier("detail-overflow").accessibilityLabel(ux("home.a11y.more"))
      }.padding(2).background(Color.card.opacity(0.68), in: Capsule())
    }.buttonStyle(.plain).padding(.horizontal, 16).frame(height: 44)
  }

  private var bar: some View {
    HStack(spacing: 10) {
      HStack(spacing: 2) {
        if kind == .url, let url = clip.link {
          Link(destination: url) { Glyph("link", 21).frame(width: 44, height: 44) }
            .foregroundStyle(.primary).accessibilityIdentifier("detail-open-browser")
            .accessibilityLabel(ux("history.menu.openBrowser"))
        } else if kind == .text {
          Button { selectingText = true } label: { Glyph("text-cursor", 21).frame(width: 44, height: 44) }
            .accessibilityIdentifier("detail-quick-selectText").accessibilityLabel(ux("history.menu.selectText"))
        }
        if [.file, .group, .image].contains(kind) { SaveAction(clip: current) }
        Button { sending = true } label: { Glyph("send", 21).frame(width: 44, height: 44) }
          .accessibilityIdentifier("detail-quick-sendTo").accessibilityLabel("Send to")
        Button {
          state.perform { try await state.shareClips([current]) }
        } label: {
          Glyph("share", 21).frame(width: 44, height: 44)
        }
          .accessibilityIdentifier("detail-quick-share").accessibilityLabel("Share")
      }.padding(4).background(Color.card.opacity(0.72), in: Capsule())
      Button {
        state.perform {
          try await state.host.copyHistory(clip.id)
          copied = true
          try await Task.sleep(nanoseconds: 1_300_000_000)
          copied = false
        }
      } label: {
        HStack(spacing: 8) {
          Glyph(copied ? "check" : "copy", 20)
          Text(copied ? ux("home.card.copied") : ux("common.action.copy")).font(
            .system(size: 16, weight: .semibold)
          ).lineLimit(1)
        }.foregroundStyle(Color(uiColor: .systemBackground)).frame(minWidth: 106, minHeight: 52)
          .background(Color.ink, in: Capsule()).shadow(color: .black.opacity(0.17), radius: 10, y: 4)
      }.accessibilityIdentifier("detail-copy")
    }.buttonStyle(.plain).padding(.horizontal, 12)
  }
}

struct TagEditor: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let clip: Clip
  @State private var entry = ""
  @State private var tags = [String]()
  @State private var busy = false
  @State private var failed = false

  var body: some View {
    NavigationStack {
      Form {
        HStack {
          TextField(ux("history.tags.name"), text: $entry).onSubmit { add() }
          Button(ux("common.action.add")) { add() }
        }
        ForEach(tags.filter { !["pinned", "starred"].contains($0) }, id: \.self) { value in
          HStack {
            Text(value)
            Spacer()
            Button {
              tags.removeAll { $0 == value }
            } label: {
              Image(systemName: "minus.circle.fill").foregroundStyle(.red)
            }
              .accessibilityLabel(ux("history.tags.remove", ["tag": value]))
          }
        }
        if failed { Text("Couldn’t save. Try again.").foregroundStyle(.red) }
      }.navigationTitle(ux("history.tags.edit")).navigationBarTitleDisplayMode(.inline)
        .toolbar {
          ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
          ToolbarItem(placement: .confirmationAction) {
            Button("Save") {
              add()
              busy = true
              Task {
                defer { busy = false }
                do {
                  let json = try request(["id": clip.id, "expected_revision": clip.revision, "tags": tags])
                  try await state.host.withEngine { engine in
                    _ = try callGoString { engine.updateHistoryItem(json, error: $0) }
                  }
                  state.scheduleRefresh()
                  dismiss()
                } catch { failed = true }
              }
            }
          }
        }.disabled(busy).interactiveDismissDisabled(busy)
        .onAppear { tags = clip.tags ?? [] }
    }
  }

  private func add() {
    let value = entry.trimmingCharacters(in: .whitespacesAndNewlines)
    if !value.isEmpty && !tags.contains(value) { tags.append(value) }
    entry = ""
  }
}

private struct TokenFlow: Layout {
  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    arrange(subviews, width: proposal.width ?? 320, origin: nil)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    _ = arrange(subviews, width: bounds.width, origin: bounds.origin)
  }

  private func arrange(_ items: Subviews, width: CGFloat, origin: CGPoint?) -> CGSize {
    var left: CGFloat = 0, top: CGFloat = 0, height: CGFloat = 0
    for item in items {
      let size = item.sizeThatFits(ProposedViewSize(width: width, height: nil))
      if left > 0 && left + size.width > width { left = 0; top += height + 7; height = 0 }
      if let origin {
        item.place(at: CGPoint(x: origin.x+left, y: origin.y+top), proposal: ProposedViewSize(size))
      }
      left += size.width + 6
      height = max(height, size.height)
    }
    return CGSize(width: width, height: top+height)
  }
}

private struct TokenFrames: PreferenceKey {
  static var defaultValue: [Int: CGRect] = [:]
  static func reduce(value: inout [Int: CGRect], nextValue: () -> [Int: CGRect]) {
    value.merge(nextValue()) { _, new in new }
  }
}

struct WordPicker: View {
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let clip: Clip
  @State private var original = ""
  @State private var truncated = false
  @State private var characters = false
  @State private var pieces = [Range<String.Index>]()
  @State private var selected = Set<Int>()
  @State private var preview = ""
  @State private var expanded = false
  @State private var frames = [Int: CGRect]()
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var joinMode = "original"
  @GestureState private var dragging = false
  @State private var held: Int?
  @State private var vertical = false
  @State private var start: Int?
  @State private var previous = Set<Int>()

  private func split() {
    var parts = [Range<String.Index>]()
    func add(_ range: Range<String.Index>) {
      var lower = range.lowerBound
      while lower < range.upperBound {
        let upper = original.index(after: lower)
        if !original[lower].isWhitespace { parts.append(lower..<upper) }
        lower = upper
      }
    }
    if characters { add(original.startIndex..<original.endIndex) } else {
      var end = original.startIndex
      original.enumerateSubstrings(
        in: original.startIndex..., options: [.byWords, .substringNotRequired]
      ) { _, range, _, _ in
        add(end..<range.lowerBound)
        parts.append(range)
        end = range.upperBound
      }
      add(end..<original.endIndex)
    }
    pieces = parts
    selected = []
    preview = ""
  }

  private func update(_ indexes: Set<Int>) {
    selected = indexes
    var previous: Int?
    var result = ""
    for id in selected.sorted() where pieces.indices.contains(id) {
      if let previous {
        let gap = original[pieces[previous].upperBound..<pieces[id].lowerBound]
        if previous + 1 == id {
          result += gap
        } else if joinMode == "space" {
          result += " "
        } else if joinMode == "newline" {
          result += "\n"
        } else {
          let lines = gap.filter { $0 == "\n" }.count
          if lines > 0 {
            result += String(repeating: "\n", count: min(2, lines))
          } else if gap.contains(where: \.isWhitespace) {
            result += " "
          }
        }
      }
      result += original[pieces[id]]
      previous = id
    }
    preview = result
  }

  var body: some View {
    VStack(spacing: 12) {
      HStack {
        Button {
          dismiss()
        } label: {
          Glyph("chevron-left", 22).frame(width: 44, height: 44).floatingGlass()
        }.accessibilityLabel("Back")
        Spacer()
        Text(ux("history.menu.selectText")).font(.headline)
        Spacer()
        Button(ux(selected.count == pieces.count ? "history.wordPicker.deselectAll" : "common.action.selectAll")) {
          update(selected.count == pieces.count ? [] : Set(pieces.indices))
        }.font(.system(size: 16, weight: .semibold)).padding(.horizontal, 16).frame(height: 44).floatingGlass()
      }
      Picker("", selection: $characters) {
        Text(ux("history.wordPicker.granularity.word")).tag(false)
        Text(ux("history.wordPicker.granularity.char")).tag(true)
      }.pickerStyle(.segmented).frame(width: 168).frame(maxWidth: .infinity, alignment: .leading)
        .onChange(of: characters) { _ in split() }
      Text(["tap", "swipe", "hold"].map { ux("history.wordPicker.hints." + $0) }.joined(separator: " · "))
        .font(.system(size: 13)).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
      ScrollView {
        if truncated {
          Text(ux("history.wordPicker.truncated", ["count": "2000"])).font(.footnote).foregroundStyle(.secondary)
        }
        TokenFlow {
          ForEach(pieces.indices, id: \.self) { index in
            let chosen = selected.contains(index)
            Button { if held == nil { update(selected.symmetricDifference([index])) } } label: {
              Text(String(original[pieces[index]])).padding(.horizontal, 9).padding(.vertical, 9)
                .foregroundStyle(chosen ? Color(uiColor: .systemBackground) : .primary)
                .background(chosen ? Color.ink : Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
            }.accessibilityAddTraits(chosen ? .isSelected : [])
              .accessibilityIdentifier("word-picker-token-\(index)")
              .simultaneousGesture(LongPressGesture(minimumDuration: 0.25, maximumDistance: 10).onEnded { _ in
                guard start == nil else { return }
                held = index
                previous = selected
                start = index
                UISelectionFeedbackGenerator().selectionChanged()
                update(selected.symmetricDifference([index]))
              })
              .background(GeometryReader { geo in Color.clear.preference(key: TokenFrames.self,
                value: [index: geo.frame(in: .named("words"))]) })
          }
        }
        .coordinateSpace(name: "words")
        .onPreferenceChange(TokenFrames.self) { frames = $0 }
        .onChange(of: dragging) { if !$0 { start = nil; held = nil; vertical = false } }
        .simultaneousGesture(DragGesture(minimumDistance: 0, coordinateSpace: .named("words"))
          .updating($dragging) { _, value, _ in value = true }
          .onChanged { drag in
            guard !vertical else { return }
            if start == nil {
              if abs(drag.translation.height) > 12 { vertical = true; return }
              guard abs(drag.translation.width) > 10 else { return }
            }
            guard let first = frames.first(where: { $0.value.contains(drag.startLocation) })?.key,
                  let last = frames.first(where: { $0.value.contains(drag.location) })?.key else { return }
            if start == nil { start = first; previous = selected }
            let anchor = start ?? first
            let range = Set(min(anchor, last)...max(anchor, last))
            let base = held == nil ? selected : previous
            update(previous.contains(anchor) ? base.subtracting(range) : base.union(range))
          }.onEnded { _ in start = nil })
        .padding(.top, 10)
      }
      tray.animation(reduceMotion ? nil : .spring(response: 0.3, dampingFraction: 0.86), value: expanded)
    }
    .padding(.horizontal, 16).buttonStyle(.plain).background(Color.page.ignoresSafeArea())
    .toolbar(.hidden, for: .navigationBar)
    .task {
      do {
        let value = try await state.fullText(clip.id)
        if !Task.isCancelled {
          truncated = value.1 || value.0.count > 2000; original = String(value.0.prefix(2000)); split()
        }
      } catch { state.report(error) }
    }
  }

  private var tray: some View {
    VStack(alignment: .leading, spacing: 14) {
      Button { expanded.toggle() } label: {
        Capsule().fill(.tertiary).frame(width: 36, height: 5).frame(maxWidth: .infinity, minHeight: 22)
          .contentShape(Rectangle())
      }.accessibilityIdentifier("word-picker-grip")
        .accessibilityLabel(ux(expanded ? "history.wordPicker.collapsePreview" : "history.wordPicker.expandPreview"))
        .simultaneousGesture(DragGesture(minimumDistance: 10).onEnded { value in
          if abs(value.translation.height) > 20 { expanded = value.translation.height < 0 }
        })
      if expanded {
        Picker(ux("history.wordPicker.joinLabel"), selection: $joinMode) {
          ForEach(["original", "space", "newline"], id: \.self) { Text(ux("history.wordPicker.join." + $0)).tag($0) }
        }.pickerStyle(.segmented).onChange(of: joinMode) { _ in update(selected) }
      }
      Text(
        ux(
          selected.isEmpty ? "history.wordPicker.noneSelected" : "history.wordPicker.summary.charsOnly",
          ["count": "\(preview.count)"])
      )
        .font(.system(size: 14, weight: .medium)).foregroundStyle(.secondary)
      TextField(ux("history.wordPicker.placeholder"), text: $preview, axis: .vertical)
        .lineLimit(expanded ? 3...6 : 1...1).padding(14).background(Color.card, in: RoundedRectangle(cornerRadius: 16))
      HStack(spacing: 10) {
        Button {
          var components = URLComponents(string: "https://www.google.com/search")
          components?.queryItems = [.init(name: "q", value: preview)]
          if let url = components?.url { UIApplication.shared.open(url) }
        } label: { Image(systemName: "globe").frame(width: 50, height: 50).floatingGlass() }
          .accessibilityLabel(ux("history.wordPicker.webSearch"))
        ShareLink(item: preview) { Glyph("share", 22).frame(width: 50, height: 50).floatingGlass() }
          .accessibilityLabel("Share")
        primary(ux("common.action.copy"), id: "word-picker-copy") {
          state.perform { try await state.host.copyLocalText(preview); dismiss() }
        }
      }.disabled(preview.isEmpty).opacity(preview.isEmpty ? 0.24 : 1)
    }.padding(16).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 34))
      .shadow(color: .black.opacity(0.08), radius: 16, y: -5).padding(.horizontal, -8).padding(.bottom, -20)
  }
}
