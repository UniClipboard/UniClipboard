import SwiftUI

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
  @Environment(\.dynamicTypeSize) private var typeSize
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
          Glyph("chevron-left", 22).controlTarget().floatingGlass()
        }.accessibilityLabel("Back").accessibilityIdentifier("word-picker-back")
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.action, "words-back"))
#endif
        Spacer()
        Text(ux("history.menu.selectText")).font(.headline)
        Spacer()
        Button(ux(selected.count == pieces.count ? "history.wordPicker.deselectAll" : "common.action.selectAll")) {
          update(selected.count == pieces.count ? [] : Set(pieces.indices))
        }.font(.callout.weight(.semibold)).padding(.horizontal, 16).frame(minHeight: 44).floatingGlass()
#if UNIC_UI_GATE && targetEnvironment(simulator)
          .background(PixelAnchor(.action, "words-all"))
#endif
      }
      Picker(ux("history.menu.selectText"), selection: $characters) {
        Text(ux("history.wordPicker.granularity.word")).tag(false)
        Text(ux("history.wordPicker.granularity.char")).tag(true)
      }.pickerStyle(.segmented).frame(width: typeSize.isAccessibilitySize ? nil : 168)
        .frame(maxWidth: .infinity, alignment: .leading)
        .onValueChange(of: characters) { _ in split() }
      ScrollView {
        Text(["tap", "swipe", "hold"].map { ux("history.wordPicker.hints." + $0) }.joined(separator: " · "))
          .font(.footnote).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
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
#if UNIC_UI_GATE && targetEnvironment(simulator)
              .background(PixelAnchor(.action, "word-\(index)"))
#endif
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
        .namedSpace("words")
        .onPreferenceChange(TokenFrames.self) { frames = $0 }
        .onValueChange(of: dragging) { if !$0 { start = nil; held = nil; vertical = false } }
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
      if typeSize.isAccessibilitySize {
        ScrollView { tray.padding(.bottom, 20) }
      } else {
        tray.animation(reduceMotion ? nil : .spring(response: 0.3, dampingFraction: 0.86), value: expanded)
      }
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
        Capsule().fill(.tertiary).frame(width: 36, height: 5).frame(maxWidth: .infinity, minHeight: 44)
          .contentShape(Rectangle())
      }.accessibilityIdentifier("word-picker-grip")
        .accessibilityLabel(ux(expanded ? "history.wordPicker.collapsePreview" : "history.wordPicker.expandPreview"))
        .simultaneousGesture(DragGesture(minimumDistance: 10).onEnded { value in
          if abs(value.translation.height) > 20 { expanded = value.translation.height < 0 }
        })
      if expanded {
        Picker(ux("history.wordPicker.joinLabel"), selection: $joinMode) {
          ForEach(["original", "space", "newline"], id: \.self) { Text(ux("history.wordPicker.join." + $0)).tag($0) }
        }.pickerStyle(.segmented).onValueChange(of: joinMode) { _ in update(selected) }
      }
      Text(
        ux(
          selected.isEmpty ? "history.wordPicker.noneSelected" : "history.wordPicker.summary.charsOnly",
          ["count": "\(preview.count)"])
      )
        .font(.subheadline.weight(.medium)).foregroundStyle(.secondary)
      TextField(ux("history.wordPicker.placeholder"), text: $preview, axis: .vertical)
        .lineLimit(expanded ? 3...6 : 1...1).padding(14).background(Color.card, in: RoundedRectangle(cornerRadius: 16))
      HStack(spacing: 10) {
        Button {
          var components = URLComponents(string: "https://www.google.com/search")
          components?.queryItems = [.init(name: "q", value: preview)]
          if let url = components?.url { UIApplication.shared.open(url) }
        } label: { Image(systemName: "globe").frame(width: 50, height: 50).contentShape(Rectangle()).floatingGlass() }
          .accessibilityLabel(ux("history.wordPicker.webSearch"))
        ShareLink(item: preview) {
          Glyph("share", 22).frame(width: 50, height: 50).contentShape(Rectangle()).floatingGlass()
        }.accessibilityLabel("Share")
        primary(ux("common.action.copy"), id: "word-picker-copy") {
          state.perform { try await state.host.copyLocalText(preview); dismiss() }
        }
      }.disabled(preview.isEmpty).opacity(preview.isEmpty ? 0.24 : 1)
    }.padding(16).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 34))
      .shadow(color: .black.opacity(0.08), radius: 16, y: -5).padding(.horizontal, -8).padding(.bottom, -20)
  }
}
