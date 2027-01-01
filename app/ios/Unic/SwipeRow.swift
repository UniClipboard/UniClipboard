import SwiftUI

extension View {
  func historyRowFrame(compact: Bool) -> some View {
    padding(.horizontal, 16).padding(.vertical, 9)
      .frame(maxWidth: .infinity, minHeight: compact ? 48 : 72)
      .background(Color.card)
  }

  func historyRowSeparator(compact: Bool) -> some View {
    overlay(alignment: .bottom) {
      Color(uiColor: .separator).frame(height: 0.5).padding(.leading, compact ? 56 : 64)
    }
  }
}

/// Resolve a horizontal pan independently of list scrolling. The row surface
/// moves, its separator and hit testing coordinate system stay in place.
struct SwipeRow<Content: View>: View {
  let id: String
  @Binding var open: String?
  let enabled: Bool
  let compact: Bool
  let copy: (() -> Void)?
  let more: () -> Void
  let delete: () -> Void
  @ViewBuilder let content: () -> Content

  @Environment(\.accessibilityReduceMotion) private var reduced
  @Environment(\.scenePhase) private var phase
  @GestureState private var touching = false
  @State private var width: CGFloat = 0
  @State private var offset: CGFloat = 0
  @State private var origin: CGFloat?
  @State private var vertical = false
  @State private var startedOpen = false
  @State private var showActions = false
  @State private var takeover = false
  @State private var generation = 0

  private var armed: Bool { offset >= 88 }
  private var reveal: CGFloat { max(0, -offset) }
  private var snap: Animation? { reduced ? nil : .interpolatingSpring(mass: 0.85, stiffness: 320, damping: 28) }

  var body: some View {
    content()
      .historyRowFrame(compact: compact)
      .overlay {
        if open == id && offset < 0 {
          Color.clear.contentShape(Rectangle()).onTapGesture { reset() }
        }
      }
      .offset(x: offset)
      .background {
        GeometryReader { geo in
          HStack(spacing: 0) {
            if showActions {
              if let copy {
                action("copy", "copy", Color.ink, copy)
                  .scaleEffect(armed ? 1.06 : 0.92)
                  .animation(reduced ? nil : .interpolatingSpring(mass: 0.6, stiffness: 380, damping: 14), value: armed)
                  .frame(width: max(0, offset)).background(Color.ink).clipped()
                  .accessibilityHidden(!armed)
              }
              Spacer(minLength: 0)
              HStack(spacing: 0) {
                action("more", "ellipsis", Color(uiColor: .systemGray)) { reset(); more() }
                  .frame(width: takeover ? 0 : reveal / 2).clipped()
                action("delete", "trash-2", .red) { commitDelete() }
              }.frame(width: reveal).clipped().accessibilityHidden(reveal < 74)
                .animation(
                  reduced ? nil : .interpolatingSpring(mass: 0.72, stiffness: 360, damping: 22), value: takeover)
            }
          }
          // Keep availability branches off the row root. List must know
          // each element produces one row without evaluating every swipe view.
          .onAppear { width = geo.size.width }
          .onValueChange(of: geo.size.width) { width = $0; reset() }
          .onValueChange(of: touching) { down in
            if !down {
              vertical = false
              if origin != nil { settle(startedOpen ? -148 : 0) }
            }
          }
          .onValueChange(of: open) { value in if value != id && offset != 0 { reset() } }
          .onValueChange(of: enabled) { _ in reset() }
          .onValueChange(of: phase) { if $0 != .active { reset() } }
        }
      }
      .clipped().contentShape(Rectangle())
      .historyRowSeparator(compact: compact)
      .simultaneousGesture(pan, including: enabled ? .all : .subviews)
      .onDisappear { reset() }
      .accessibilityAction(named: Text(ux("common.action.delete")), delete)
  }

  private func action(_ name: String, _ icon: String, _ color: Color, _ perform: @escaping () -> Void) -> some View {
    Button(action: perform) {
      VStack(spacing: 4) {
        Glyph(icon, compact ? 18 : 20)
        if !compact { Text(ux("common.action." + name)).font(.caption).lineLimit(1) }
      }.foregroundStyle(name == "copy" ? Color.card : .white)
        .frame(maxWidth: .infinity, maxHeight: .infinity).background(color)
    }.buttonStyle(.plain).accessibilityIdentifier("history-swipe-" + name)
      .accessibilityLabel(ux("common.action." + name))
  }

  private func resisted(_ raw: CGFloat) -> CGFloat {
    if raw > 88 {
      let excess = raw - 88
      return 88 + excess * 44 / (excess + 44)
    }
    let limit = width * 0.72
    if raw < -limit {
      let excess = -raw - limit, cap = width * 0.2
      return -(limit + excess * cap / (excess + cap))
    }
    return raw
  }

  private var pan: some Gesture {
    // Let List recognize vertical scrolling before the row claims a drag.
    // Rejecting vertical movement in onChanged alone is too late.
    DragGesture(minimumDistance: 20, coordinateSpace: .global)
      .updating($touching) { _, value, _ in value = true }
      .onChanged { drag in
        guard enabled, !vertical, width > 0 else { return }
        let distanceX = drag.translation.width
        if origin == nil {
          if abs(drag.translation.height) > 10 { vertical = true; return }
          generation += 1
          showActions = true
          startedOpen = offset < -1
          origin = distanceX - offset
          open = id
        }
        let raw = distanceX - (origin ?? distanceX)
        let value = resisted(startedOpen || copy == nil ? min(raw, 0) : raw)
        let full = -value >= width * 0.55
        if (full && !takeover) || (value >= 88 && !armed) {
          UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        }
        takeover = full
        offset = value
      }
      .onEnded { drag in
        vertical = false
        guard origin != nil else { return }
        let velocity = (drag.predictedEndTranslation.width - drag.translation.width) / 0.5
        if takeover {
          commitDelete()
        } else if armed, let copy {
          settle(0, then: copy)
        } else if offset <= 0 && velocity <= 700 && (reveal >= 74 || velocity < -700) {
          settle(-148)
        } else {
          settle(0)
        }
      }
  }

  private func reset() {
    generation += 1
    if phase != .active { showActions = false }
    settle(0)
  }

  private func commitDelete() {
    takeover = true
    settle(-max(420, width), then: delete)
  }

  private func settle(_ target: CGFloat, then action: (() -> Void)? = nil) {
    origin = nil
    let deleting = target < -148
    let stamp = generation
    let update = {
      offset = target
      takeover = deleting
      if target == 0 && open == id { open = nil }
    }
    let finish = {
      guard stamp == generation else { return }
      if target == 0 { showActions = false }
      guard phase == .active else { return }
      action?()
      if deleting { reset() }
    }
    if reduced { update(); finish(); return }
    let animation = deleting ? Animation.easeOut(duration: 0.2) : snap
    if #available(iOS 17, *) {
      withAnimation(animation, completionCriteria: .removed, update, completion: finish)
    } else {
      withAnimation(animation, update)
      if action != nil || target == 0 {
        DispatchQueue.main.asyncAfter(deadline: .now() + (deleting ? 0.2 : 0.5), execute: finish)
      }
    }
  }
}
