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
    guard let text = fields["text"] as? String, let truncated = fields["truncated"] as? Bool else {
      throw NativeFailure.malformed
    }
    return (text, truncated)
  }

  func remove(_ clips: [Clip]) {
    perform {
      try await self.host.withEngine { engine in
        for item in clips { try engine.deleteHistoryItem(item.id, expectedRevision: item.revision) }
      }
    }
  }
}

struct DetailText: Sendable {
  let id: String
  let sections: [String]
  let truncated: Bool
  let characters: Int
  let lines: Int

  func displayedSection(_ index: Int) -> String {
    let section = sections[index]
    // The next Text already starts on a new line. Keep any earlier breaks
    // and preserve the final newline at the end of the preview.
    if index + 1 < sections.count, section.last?.isNewline == true {
      return String(section.dropLast())
    }
    return section
  }

  // Count once away from the UI actor. A CRLF pair is one Swift Character.
  static func measure(_ value: String, id: String, truncated: Bool) async -> DetailText {
    var characters = 0
    var lines = 1
    var sections: [String] = []
    var start = value.startIndex
    var length = 0
    for index in value.indices {
      characters += 1
      length += 1
      let newline = value[index].isNewline
      if newline { lines += 1 }
      // Prefer paragraph boundaries, but bound layout for a single long line too.
      if length == 4096 || (length >= 2048 && newline) {
        let end = value.index(after: index)
        sections.append(String(value[start..<end]))
        start = end
        length = 0
      }
    }
    if start < value.endIndex || sections.isEmpty { sections.append(String(value[start...])) }
    return DetailText(id: id, sections: sections, truncated: truncated, characters: characters, lines: lines)
  }
}

// A single Text can block the first frame for minutes on a multi-MiB line.
struct DetailTextBody: View {
  let preview: DetailText?
  let clip: Clip
  @EnvironmentObject private var state: AppState

  var body: some View {
    if let preview, preview.sections.count > 1 || preview.truncated {
      LazyVStack(alignment: .leading, spacing: 0) {
        ForEach(preview.sections.indices, id: \.self) { index in
          // Native selection copies only this Text. Copy the complete record instead.
          Text(verbatim: preview.displayedSection(index))
            .contextMenu {
              if clip.canCopy {
                Button {
                  state.perform { try await state.host.copyHistory(clip.id) }
                } label: {
                  Label(ux("common.action.copy"), systemImage: "doc.on.doc")
                }
              }
            } preview: {
              Text(verbatim: String(preview.sections[index].prefix(180)))
                .lineLimit(5)
                .frame(width: 240, alignment: .leading)
                .padding()
            }
        }
      }
    } else if let preview {
      Text(verbatim: preview.sections[0]).textSelection(.enabled)
    } else {
      Text(verbatim: clip.title)
    }
  }
}

struct DetailTextStats: View {
  let bodyText: DetailText

  var body: some View {
    VStack(alignment: .leading, spacing: 4) {
      if bodyText.truncated {
        Label("Preview truncated", systemImage: "info.circle").fontWeight(.semibold)
      }
      Text(ux("home.detail.stats.chars", ["count": String(bodyText.characters)]) + " · " +
           ux("home.detail.stats.lines", ["count": String(bodyText.lines)]))
        .foregroundStyle(.secondary)
    }
    .font(.footnote)
    .accessibilityElement(children: .combine)
  }
}

struct Detail: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @EnvironmentObject private var state: AppState
  @Environment(\.dismiss) private var dismiss
  let clip: Clip
  @ObservedObject var items: HistoryItems
  var onClose: (() -> Void)?
  private func close() {
    if let onClose { onClose() } else { dismiss() }
  }
  @State private var detailText: DetailText?
  @State private var sending = false
  @State private var copied = false
  @State private var destination: (id: String, url: URL)?
  @State private var selectingText = false
  @State private var delete = false
  @Environment(\.accessibilityReduceMotion) private var reduced
  @GestureState(resetTransaction: Transaction(animation: .easeOut(duration: 0.2))) private var slide: CGFloat = 0
  @State private var exitOffset: CGFloat?
  @State private var imageID: String?
  @State private var tagging = false
  private var current: Clip { items[clip.id] ?? clip }
  private var starred: Bool { current.tags?.contains("starred") == true }
  private var kind: HistoryKind { imageID == clip.id ? .image : clip.displayKind }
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
            let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
              : AnyLayout(HStackLayout(spacing: 12))
            row {
              Glyph(clip.origin?.deviceId == nil ? "smartphone" : "laptop", 22)
                .frame(width: 40, height: 40).background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
              VStack(alignment: .leading, spacing: 3) {
                Text(source).font(.subheadline.weight(.semibold)).lineLimit(1)
                Text(clip.age + " · " + clip.bytes).font(.caption).foregroundStyle(.secondary)
              }
              Spacer(minLength: 0)
              HStack(spacing: 5) {
                Glyph(kind.icon, 14).foregroundStyle(kind.tint)
                Text(kind.title).font(.caption.weight(.medium))
              }.padding(.horizontal, 10).frame(minHeight: 28).background(.quaternary, in: Capsule())
            }.padding(.horizontal, 4)
            if clip.kind.hasPrefix("directory") {
              FolderListing(clip: clip)
            } else if [.image, .file, .group].contains(clip.displayKind) {
              ImageDetail(clip: current).id("\(clip.id)-\(current.revision)")
            } else {
              let preview = detailText.flatMap { $0.id == clip.id ? $0 : nil }
              if let preview { DetailTextStats(bodyText: preview) }
              DetailTextBody(preview: preview, clip: current).lineSpacing(6)
                .font(.body).frame(maxWidth: .infinity, minHeight: 26, alignment: .leading)
                .padding(18).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
            }
          }.padding(.horizontal, 16).padding(.vertical, 12)
        }.overlay { if onClose != nil { edgeSwipe } }
        bar
      }
    }
    .onPreferenceChange(PreviewedImageID.self) { imageID = $0 }
    .offset(x: reduced || onClose == nil ? 0 : exitOffset ?? slide)
    .accessibilityElement(children: .contain).accessibilityAddTraits(.isModal)
    .accessibilityAction(.escape, close)
    .onAppear { historyEvent("detail") }
    .toolbar(.hidden, for: .navigationBar)
    .sheet(isPresented: $sending) {
      SendSheet(clip: current)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "detail-send"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand(clip.kind == "text" ? "phone-detail" : "image-detail") { show in
      if !show { close() }
    }
    .pixelCommand("detail-send") { sending = $0 }
#endif
    .sheet(isPresented: $tagging) {
      TagEditor(clip: current)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "detail-tags"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("detail-tags") { tagging = $0 }
#endif
    .navigationDestination(isPresented: $selectingText) {
      WordPicker(clip: current)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "detail-words"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("detail-words") { selectingText = $0 }
#endif
    .confirmationDialog(ux("home.deleteConfirm.singleTitle"), isPresented: $delete, titleVisibility: .visible) {
      Button("Delete", role: .destructive) { state.remove([current]); close() }
    }
    .task(id: clip.id) {
      detailText = nil
      destination = nil
      guard kind == .text || kind == .url else { return }
      do {
        let (body, clipped) = try await state.fullText(clip.id)
        guard !Task.isCancelled, !body.isEmpty else { return }
        let preview = await DetailText.measure(body, id: clip.id, truncated: clipped)
        guard !Task.isCancelled else { return }
        detailText = preview
        if !clipped, let url = Clip.webLink(body) { destination = (clip.id, url) }
      } catch { if !Task.isCancelled { state.report(error) } }
    }
  }

  private var edgeSwipe: some View {
    GeometryReader { bounds in
      Color.clear.frame(width: 28).contentShape(Rectangle())
        .gesture(DragGesture(minimumDistance: 8, coordinateSpace: .global)
          .updating($slide) { drag, offset, _ in
            if offset > 0 || abs(drag.translation.height) < 20 {
              offset = max(0, drag.translation.width)
            }
          }
          .onEnded { drag in
            let distance = drag.translation.width
            guard distance >= 8, distance > abs(drag.translation.height) else { return }
            if distance > bounds.size.width * 0.35 || drag.velocity.width > 800 {
              exitOffset = distance
              close()
            }
          })
    }.accessibilityHidden(true)
  }

  private var title: some View {
    HStack(spacing: 10) {
      Button { close() } label: { Glyph("chevron-left", 22).controlTarget() }
        .accessibilityIdentifier("detail-back").accessibilityLabel("Back")
        .background(Color.card.opacity(0.68), in: Circle())
      Text(kind.title).font(.body.weight(.semibold)).frame(maxWidth: .infinity)
      HStack(spacing: 0) {
        Button { state.toggleTag(current, "starred") } label: {
          Group {
            if starred { Image(systemName: "star.fill").foregroundStyle(.orange) } else { Glyph("star", 20) }
          }.controlTarget()
        }.accessibilityAddTraits(starred ? .isSelected : [])
          .accessibilityIdentifier("detail-star").accessibilityLabel(ux("home.detail.star"))
        Menu {
          Button { state.pin(current) } label: { Label(current.pinned ? "Unpin" : "Pin", systemImage: "pin") }
          Button { tagging = true } label: { Label(ux("history.tags.filter"), systemImage: "tag") }
          Button(role: .destructive) { delete = true } label: { Label("Delete", systemImage: "trash") }
        } label: { Glyph("ellipsis", 20).controlTarget() }
          .accessibilityIdentifier("detail-overflow").accessibilityLabel(ux("home.a11y.more"))
      }.background(Color.card.opacity(0.68), in: Capsule())
    }.buttonStyle(.plain).padding(.horizontal, 16).frame(minHeight: 44)
  }

  private var bar: some View {
    let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 10))
      : AnyLayout(HStackLayout(spacing: 10))
    return layout {
      HStack(spacing: 2) {
        if let destination, destination.id == clip.id, state.active {
          Link(destination: destination.url) { Glyph("link", 21).controlTarget() }
            .foregroundStyle(.primary).accessibilityIdentifier("detail-open-browser")
            .accessibilityLabel(ux("history.menu.openBrowser"))
        } else if kind == .text {
          Button { selectingText = true } label: { Glyph("text-cursor", 21).controlTarget() }
            .accessibilityIdentifier("detail-quick-selectText").accessibilityLabel(ux("history.menu.selectText"))
        }
        if [.file, .group, .image].contains(kind) { SaveAction(clip: current) }
        Button { sending = true } label: { Glyph("send", 21).controlTarget() }
          .accessibilityIdentifier("detail-quick-sendTo").accessibilityLabel("Send to")
        Button {
          state.perform { try await state.shareClips([current]) }
        } label: {
          Glyph("share", 21).controlTarget()
        }
          .accessibilityIdentifier("detail-quick-share").accessibilityLabel("Share")
      }.padding(4).background(Color.card.opacity(0.72), in: Capsule())
      if current.canCopy || imageID == current.id && HistoryPreview.canCopy(current, state: state) {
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
              .callout.weight(.semibold)
            ).multilineTextAlignment(.center)
          }.foregroundStyle(Color(uiColor: .systemBackground)).frame(minWidth: 106, minHeight: 52)
            .background(Color.ink, in: Capsule()).shadow(color: .black.opacity(0.17), radius: 10, y: 4)
        }.accessibilityIdentifier("detail-copy")
      }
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
