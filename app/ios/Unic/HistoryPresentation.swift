import SwiftUI

struct HistorySource: ViewModifier {
  let id: String
  let namespace: Namespace.ID
  let active: Bool

  func body(content: Content) -> some View {
    content.background {
      if #available(iOS 18, *), active {
        Color.clear.matchedGeometryEffect(id: id, in: namespace)
      }
    }
  }
}

struct HistoryPresentation: ViewModifier {
  @Binding var opened: Clip?
  let expanded: Bool
  let namespace: Namespace.ID
  @Environment(\.accessibilityReduceMotion) private var reduced

  func body(content: Content) -> some View {
    let presented = !expanded && opened != nil
    content.allowsHitTesting(!presented).overlay {
      ZStack {
        if !expanded, let opened {
          let detail = Detail(clip: opened, onClose: { self.opened = nil }).id(opened.id)
          if #available(iOS 18, *), !reduced {
            GeometryReader { bounds in
              detail.frame(width: bounds.size.width, height: bounds.size.height)
                .matchedGeometryEffect(id: opened.id, in: namespace)
            }
            .transition(.opacity)
          } else {
            detail.transition(reduced ? .opacity : .move(edge: .trailing))
          }
        }
      }
      // Disable the entire outgoing layer at dismissal, even while SwiftUI
      // retains the detail for its transition back to the source.
      .allowsHitTesting(presented)
    }
    .animation(reduced || expanded ? nil : .easeOut(duration: 0.26), value: opened?.id)
  }
}

// The system recognizes a double tap separately from the first tap.
// Keep just one uncommitted single tap across the collection.
@MainActor
final class HistoryTaps: ObservableObject {
  @Published private(set) var pressedID: String?
  private var pending: Task<Void, Never>?

  func cancel() {
    guard pending != nil else { return }
    pending?.cancel()
    pending = nil
    pressedID = nil
  }

  func schedule(_ id: String, tap: @escaping () -> Void) {
    cancel()
    pressedID = id
    pending = Task {
      do { try await Task.sleep(for: .milliseconds(180)) } catch { return }
      guard !Task.isCancelled else { return }
      pending = nil
      pressedID = nil
      tap()
    }
  }
}

struct HistoryPress: ViewModifier {
  let id: String
  @ObservedObject var taps: HistoryTaps
  let immediate: Bool
  let tap: () -> Void
  let doubleTap: () -> Void
  let hold: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var touching = false
  private var pressed: Bool { touching || taps.pressedID == id }

  func body(content: Content) -> some View {
    content
      .scaleEffect(pressed && !reduced ? 0.97 : 1)
      .opacity(pressed && reduced ? 0.72 : 1)
      .animation(reduced ? nil : .easeOut(duration: pressed ? 0.08 : 0.15), value: pressed)
      .onLongPressGesture(minimumDuration: 0.35, perform: { taps.cancel(); hold() }, onPressingChanged: { down in
        historyEvent(down ? "down" : "up")
        touching = down
      })
      .onTapGesture {
        historyEvent("tap")
        if reduced { historyEvent("reduced") }
        if immediate { tap() } else { taps.schedule(id, tap: tap) }
      }
      .simultaneousGesture(TapGesture(count: 2).onEnded {
        guard !immediate, taps.pressedID == id else { return }
        historyEvent("double")
        taps.cancel()
        doubleTap()
      })
      .onDisappear { if taps.pressedID == id { taps.cancel() } }
  }
}

// The isolated simulator driver creates this file only for a measured
// interaction. Never include identifiers, clipboard values or URLs.
func historyEvent(_ event: StaticString) {
  #if targetEnvironment(simulator)
  let time = DispatchTime.now().uptimeNanoseconds
  let url = FileManager.default.temporaryDirectory.appendingPathComponent("history-events")
  guard let file = try? FileHandle(forWritingTo: url) else { return }
  defer { try? file.close() }
  _ = try? file.seekToEnd()
  try? file.write(contentsOf: Data("\(time) \(event)\n".utf8))
  #endif
}
