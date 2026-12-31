import SwiftUI

extension Clip {
  var displayKind: HistoryKind {
    switch kind {
    case "image": return .image
    case "directory", "directory_reference": return .group
    case "files", "file": return (parts ?? []).filter { $0.kind == "file" }.count > 1 ? .group : .file
    default:
      if let url = link, url.host != nil { return .url }
      return .text
    }
  }

  var link: URL? {
    let value = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !value.contains(where: \.isWhitespace), let url = URL(string: value),
      url.user == nil, url.password == nil, ["https", "http"].contains(url.scheme?.lowercased() ?? "")
    else { return nil }
    return url
  }

  var age: String {
    let seconds = max(0, Int(-date.timeIntervalSinceNow))
    let intervals = [(86400, "daysAgo"), (3600, "hoursAgo"), (60, "minutesAgo"), (1, "secondsAgo")]
    guard seconds >= 5, let (unit, key) = intervals.first(where: { seconds >= $0.0 })
    else { return ux("history.time.justNow") }
    return ux("history.time." + key, ["n": "\(seconds / unit)"])
  }

  var bytes: String {
    var value = Double(totalBytes)
    for suffix in ["B", "KB", "MB", "GB"] {
      if value < 1024 || suffix == "GB" { return String(format: "%.1f %@", value, suffix) }
      value /= 1024
    }
    return ""
  }
}

extension AppState {
  func shareClips(_ clips: [Clip]) async throws {
    let fileIDs = clips.filter { !["text", "html", "mixed"].contains($0.kind) }.map(\.id)
    let text = try await host.withEngine { engine in
      try clips.filter { !fileIDs.contains($0.id) }.map { clip in
        let body = try object(callGoString { engine.readHistoryFullText(clip.id, maxBytes: 2_097_152, error: $0) })
        guard body["truncated"] as? Bool != true, let value = body["text"] as? String else {
          throw NativeFailure.malformed
        }
        return value
      }.joined(separator: "\n\n")
    }
    try await host.share(fileIDs, text: text)
  }
}

struct EmptyHistory: View {
  let searching: Bool
  let query: String
  var body: some View {
    VStack(spacing: 0) {
      Glyph("search", 31).foregroundStyle(Color.secondary).frame(width: 64, height: 64)
        .background(Color.card, in: Circle()).padding(.bottom, 13)
      Text(searching ? ux(query.isEmpty ? "home.search.emptyTitle" : "home.search.emptyTitleQuery", ["query": query])
           : ux("home.empty.online.title"))
        .font(.system(size: 18, weight: .semibold)).lineLimit(2)
      Text(ux(searching ? "home.search.emptyDescription" : "home.empty.online.description"))
        .font(.system(size: 14)).foregroundStyle(.secondary).padding(.top, 10)
    }.multilineTextAlignment(.center).padding(.horizontal, 24)
  }
}

struct HistoryCard: View {
  @EnvironmentObject private var shell: AppNavigation
  @EnvironmentObject private var state: AppState
  @Environment(\.displayScale) private var scale
  let clip: Clip
  let latest, selecting, selected, copied: Bool
  let recessed, covered: Bool
  @State private var renderedKey: String?
  @State private var preview: UIImage?
  private var kind: HistoryKind { preview == nil ? clip.displayKind : .image }
  private var dark: Bool { kind == .url || kind == .image && preview != nil }

  var body: some View {
    (recessed ? Color(uiColor: .tertiarySystemGroupedBackground) : Color.card).aspectRatio(1, contentMode: .fit)
      .overlay {
        if clip.displayKind == .image || clip.displayKind == .file {
          GeometryReader { geo in
            let pixels = Int(ceil(geo.size.width * scale))
            let key = "\(clip.revision)-\(pixels)"
            Color.clear.overlay {
              if let preview {
                Image(uiImage: preview).resizable().scaledToFill().frame(width: geo.size.width, height: geo.size.height)
                .overlay(
                  LinearGradient(
                    colors: [.black.opacity(0.38), .clear, .clear], startPoint: .top, endPoint: .bottom))
              }
            }
            .task(id: key) {
              guard pixels > 0, renderedKey != key,
                    let source = try? await HistoryPreview.load(clip, host: state.host) else { return }
              let image = await source.thumbnail(width: pixels, target: .card)
              if !Task.isCancelled { preview = image; renderedKey = image == nil ? nil : key }
            }
            .onDisappear {
              // Tab switches and detail navigation hide the grid without scrolling it.
              guard shell.tab == .clipboard, !covered else { return }
              preview = nil
              renderedKey = nil
            }
          }
        } else if kind == .url {
          LinearGradient(colors: [Color(red: 0.28, green: 0.49, blue: 0.33), .black.opacity(0.93)],
                         startPoint: .topLeading, endPoint: .bottomTrailing)
        }
      }
      .overlay(alignment: .topLeading) {
        VStack(alignment: .leading, spacing: 8) {
          HStack(spacing: 4) {
            if clip.pinned { Image(systemName: "pin.fill").font(.system(size: 10)).foregroundStyle(.orange) }
            Text(kind.title).lineLimit(1)
            Spacer(minLength: 2)
            Text(clip.age).lineLimit(1).opacity(0.65)
          }.font(.system(size: 11, weight: .medium)).foregroundStyle(dark ? Color.white : .secondary)
          if kind == .text {
            let quote = clip.title.utf16.count <= 26
            Text(clip.title).font(.system(size: quote ? 17 : 13, weight: quote ? .semibold : .regular))
              .tracking(quote ? 0.2 : 0).lineSpacing(quote ? 4 : 3).lineLimit(quote ? 4 : 8)
              .multilineTextAlignment(.leading)
              .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: quote ? .leading : .topLeading)
              .padding(.bottom, 12)
          } else if kind == .url {
            Spacer()
            Text(clip.link?.host ?? "").font(.system(size: 10, weight: .medium)).opacity(0.8).lineLimit(1)
            Text(clip.title).font(.system(size: 12.5, weight: .semibold)).lineLimit(2)
          } else if kind == .file || kind == .group {
            FilePreview(clip: clip)
            Text(clip.bytes).font(.system(size: 11)).foregroundStyle(.tertiary)
          } else if preview == nil {
            Glyph("image", 34).foregroundStyle(.green).frame(maxWidth: .infinity, maxHeight: .infinity)
          }
        }.padding(12).foregroundStyle(dark ? Color.white : .primary)
      }
      .overlay(alignment: .bottomTrailing) {
        if selecting {
          Image(systemName: selected ? "checkmark.circle.fill" : "circle").font(.system(size: 22, weight: .medium))
            .foregroundStyle(selected ? Color.ink : .secondary.opacity(0.52)).background(.white, in: Circle())
            .padding(10)
        } else if latest {
          Circle().fill(dark ? .white : Color.ink).frame(width: 6, height: 6).padding(12)
        }
      }
      .clipShape(RoundedRectangle(cornerRadius: 14))
      .overlay {
        if selected { RoundedRectangle(cornerRadius: 14).strokeBorder(Color.ink, lineWidth: 2) }
      }
      .overlay {
        if copied {
          Label(ux("home.card.copied"), systemImage: "checkmark").font(.caption.bold()).padding(9).floatingGlass()
        }
      }
  }
}

struct FileDetailCard: View {
  let clip: Clip
  var body: some View {
    VStack(spacing: 12) {
      FilePreview(clip: clip).frame(height: 118)
      Text(clip.text.isEmpty ? clip.title : clip.text).font(.headline).textSelection(.enabled)
        .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
      Text(clip.bytes).font(.subheadline).foregroundStyle(.secondary)
    }.padding(22).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      .accessibilityIdentifier("detail-file-card")
  }
}

struct FilePreview: View {
  private func suffix(_ filename: NSString) -> String {
    filename.pathExtension.isEmpty ? clip.displayKind.title : filename.pathExtension.uppercased()
  }
  let clip: Clip
  var body: some View {
    let kind = clip.displayKind
    let filename = clip.text as NSString
    ZStack {
      if kind == .group {
        RoundedRectangle(cornerRadius: 5).fill(.tertiary).rotationEffect(.degrees(-6))
        RoundedRectangle(cornerRadius: 5).fill(.tertiary).rotationEffect(.degrees(6))
      }
      VStack(spacing: 6) {
        Text(kind == .group ? kind.title : suffix(filename))
          .font(.system(size: 11, weight: .bold)).foregroundStyle(.white)
          .padding(.vertical, 3).padding(.horizontal, 8).background(
            kind == .group
              ? .purple
              : filename.pathExtension.lowercased() == "zip"
                ? Color(red: 0.56, green: 0.42, blue: 0.32) : Color.red, in: RoundedRectangle(cornerRadius: 5))
        Text(filename.deletingPathExtension).multilineTextAlignment(.center).lineLimit(2).font(.system(size: 10.5))
          .foregroundStyle(.secondary)
      }.padding(6).frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color.card, in: RoundedRectangle(cornerRadius: 5))
        .overlay(alignment: .topTrailing) {
          Path { path in
            path.move(to: .zero); path.addLine(to: CGPoint(x: 18, y: 18))
            path.addLine(to: CGPoint(x: 0, y: 18)); path.closeSubpath()
          }.fill(Color(uiColor: .systemGray5)).frame(width: 18, height: 18)
        }
        .shadow(color: .black.opacity(0.11), radius: 4, y: 3)
    }.frame(width: 92).frame(maxWidth: .infinity, maxHeight: .infinity)
  }
}

struct HistoryRow: View {
  let clip: Clip
  let compact, selecting, selected: Bool
  @State private var imageID: String?
  var body: some View {
    HStack(spacing: 12) {
      if selecting { Image(systemName: selected ? "checkmark.circle.fill" : "circle").foregroundStyle(.blue) }
      HistoryThumbnail(clip: clip, edge: compact ? 28 : 36)
      VStack(alignment: .leading, spacing: 5) {
        Text(clip.title).lineLimit(compact ? 1 : 3)
        if !compact {
          let kind = imageID == clip.id ? HistoryKind.image : clip.displayKind
          Text(kind.title + " · " + clip.bytes).font(.caption).foregroundStyle(.secondary)
        }
      }
      Spacer()
      if clip.pinned { Image(systemName: "pin.fill").foregroundStyle(.orange) }
      Text(clip.age).lineLimit(1).font(.caption).foregroundStyle(.secondary)
    }.padding(.vertical, compact ? 0 : 6)
      .onPreferenceChange(PreviewedImageID.self) { imageID = $0 }
  }
}

struct HistoryContext: View {
  enum Action { case close, details, copy, pin, share, send, select, words, plain, tags, star, delete }
  let clip: Clip
  let action: (Action) -> Void
  @State private var more = false
  @State private var confirm = false
  @State private var translation: CGFloat = 0
  @Environment(\.accessibilityReduceMotion) private var reduced

  var body: some View {
    ZStack {
      Color.black.opacity(0.205).ignoresSafeArea().onTapGesture { action(.close) }.accessibilityHidden(true)
      VStack {
        HStack(spacing: 12) {
          Glyph("laptop", 14)
          Text(ux("home.detail.unknownDevice") + " · " + clip.age).font(.system(size: 12, weight: .medium))
          Button { action(.tags) } label: {
            Text("#" + (clip.tags?.first ?? "builtin:" + clip.displayKind.rawValue))
              .font(.system(size: 11, weight: .semibold)).padding(5)
              .background(.quaternary, in: Capsule())
          }.accessibilityIdentifier("history-top-tag")
          Spacer()
          Button { action(.pin) } label: { Glyph("pin", 16).frame(width: 32, height: 44) }
            .accessibilityIdentifier("history-top-pin").accessibilityLabel(clip.pinned ? "Unpin" : "Pin")
          Button { action(.close) } label: { Glyph("x", 16).frame(width: 32, height: 44) }
            .accessibilityLabel("Close").accessibilityIdentifier("history-context-close")
        }.padding(.horizontal, 20)
        Spacer()
        preview.offset(y: translation - 5)
          .gesture(DragGesture().onChanged { translation = $0.translation.height }
            .onEnded { drag in
                if abs(drag.translation.height) > 92 {
                  action(.close)
                } else {
                  withAnimation(.spring()) { translation = 0 }
                }
            })
        Spacer()
        actions.padding(.horizontal, 26).padding(.bottom, 22)
      }
    }.buttonStyle(.plain).accessibilityAction(.escape) { action(.close) }
      .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.86), value: more)
  }

  private var preview: some View {
    VStack(spacing: 0) {
      Capsule().fill(.tertiary).frame(width: 36, height: 4).padding(.top, 8)
      if clip.displayKind == .file || clip.displayKind == .image {
        HistoryThumbnail(clip: clip, edge: 128).padding(.top, 8)
      }
      Text(clip.title).font(clip.title.count <= 26 ? .title3.bold() : .body).lineLimit(7)
        .frame(maxWidth: .infinity, minHeight: 72).padding(.horizontal, 16).accessibilityIdentifier(
          "history-preview-text")
      Divider()
      Button { action(.details) } label: {
        HStack {
          if clip.displayKind == .text {
            Text(ux("home.detail.stats.chars", ["count": "\(clip.title.utf16.count)"]) + " · " +
                (clip.title.count <= 26
                  ? ux("history.menu.shortText")
                  : ux(
                    "home.detail.stats.lines", ["count": "\(clip.title.components(separatedBy: .newlines).count)"]))
            )
              .foregroundStyle(.secondary)
          } else { Text(clip.bytes) }
          Spacer()
          Text(ux("home.detail.view")).foregroundStyle(.blue)
          Glyph("chevron-right", 13).foregroundStyle(.blue)
        }.font(.system(size: 12)).padding(.horizontal, 14).frame(height: 36)
      }.accessibilityIdentifier("history-action-detail")
    }.frame(maxWidth: 320).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
      .shadow(color: .black.opacity(0.28), radius: 20, y: 12).padding(.horizontal, 22)
  }

  private var actions: some View {
    VStack(spacing: 10) {
      if confirm {
        HStack {
          primary(ux("common.action.cancel"), id: "history-action-delete-cancel", secondary: true) { confirm = false }
          primary(ux("common.action.delete"), id: "history-action-delete-confirm") { action(.delete) }
        }
      } else {
        HStack(spacing: 8) {
          main(.copy, "copy", "copy", ux("common.action.copy"))
          main(.send, "sendTo", "send", ux("home.detail.sendTo"))
          Button { more.toggle() } label: {
            Glyph("ellipsis", 22).frame(width: 46, height: 46).background(
              Color.card, in: RoundedRectangle(cornerRadius: 15)
            )
              .overlay(alignment: .topTrailing) {
                if !more { Text("3").font(.caption2.bold()).foregroundStyle(Color.card).frame(width: 16, height: 16)
                  .background(Color.ink, in: Circle()).padding(3) }
              }
          }
            .accessibilityIdentifier("history-action-more").accessibilityLabel(ux("common.action.more"))
          Button { confirm = true } label: {
            Glyph("trash-2", 18).foregroundStyle(.red).frame(width: 46, height: 46)
              .background(Color.card, in: RoundedRectangle(cornerRadius: 15))
              .background(.red.opacity(0.09), in: RoundedRectangle(cornerRadius: 15))
          }.accessibilityIdentifier("history-action-delete").accessibilityLabel("Delete")
        }
        ScrollView(.horizontal, showsIndicators: false) {
          HStack(spacing: 6) {
            if clip.displayKind == .text || clip.displayKind == .url {
              secondary(.words, "selectText", "text-cursor", ux("history.menu.selectText"))
            }
            secondary(.select, "select", "circle-check", ux("common.action.select"))
            if clip.displayKind == .text {
              secondary(.plain, "copyPlain", "clipboard", ux("history.menu.copyPlain"))
            }
            secondary(.share, "share", "share", "")
          }
        }
        if more {
          HStack {
            secondary(.tags, "tags", "tag", ux("history.tags.edit"))
            secondary(.star, "star", "star", ux("home.detail.star"))
            secondary(.pin, "togglePin", "pin", ux(clip.pinned ? "history.tags.unpin" : "history.tags.pin"))
          }
        }
      }
    }
  }

  private func main(_ item: Action, _ id: String, _ icon: String, _ title: String) -> some View {
    Button { action(item) } label: {
      HStack(spacing: 6) {
        Glyph(icon, 17)
        Text(title).font(.system(size: 15, weight: .semibold)).lineLimit(1).minimumScaleFactor(0.65)
      }
      .frame(maxWidth: .infinity, minHeight: 46).foregroundStyle(
        item == .copy ? Color(uiColor: .systemBackground) : Color.primary
      )
        .background(item == .copy ? Color.ink : Color.card, in: RoundedRectangle(cornerRadius: 15))
    }.accessibilityIdentifier("history-action-" + id)
  }
  private func secondary(_ item: Action, _ id: String, _ icon: String, _ title: String) -> some View {
    Button { action(item) } label: {
      HStack(spacing: 5) {
        Glyph(icon, 15)
        if !title.isEmpty { Text(title).font(.system(size: 13, weight: .medium)) }
      }.padding(.horizontal, 12).frame(minHeight: 36).background(Color.card, in: Capsule())
    }.accessibilityIdentifier("history-action-" + id).accessibilityLabel(
      title.isEmpty ? ux("common.action.share") : title)
  }
}

struct HistoryPress: ViewModifier {
  let tap: () -> Void
  let doubleTap: () -> Void
  let hold: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var touching = false

  func body(content: Content) -> some View {
    content
      .scaleEffect(touching && !reduced ? 0.97 : 1)
      .animation(reduced ? nil : .easeOut(duration: touching ? 0.18 : 0.15), value: touching)
      // Register the hold first so it does not wait for the double-tap timeout.
      .onLongPressGesture(minimumDuration: 0.35, perform: hold, onPressingChanged: { touching = $0 })
      .onTapGesture(perform: tap)
      .simultaneousGesture(TapGesture(count: 2).onEnded { doubleTap() })
  }
}
