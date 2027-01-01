import SwiftUI

struct HistorySelectionBar: View {
  @ObservedObject var items: HistoryItems
  @Binding var selection: Set<String>
  let leaveSelection: () -> Void

  var body: some View {
    let all = !items.clips.isEmpty && selection.count == items.clips.count
    return HStack(spacing: 8) {
      Button { selection = all ? [] : Set(items.clips.map(\.id)) } label: {
        Text(ux(all ? "home.topBar.deselectAll" : "common.action.selectAll"))
          .font(.callout.weight(.semibold)).padding(.horizontal, 16).frame(minHeight: 44)
      }.floatingGlass().accessibilityIdentifier("history-select-all")
      Text(ux("home.topBar.selectedCount", ["n": "\(selection.count)"])).font(.body.weight(.semibold))
        .lineLimit(2).multilineTextAlignment(.center).frame(maxWidth: .infinity)
      Button(action: leaveSelection) {
        Glyph("check", 22).foregroundStyle(Color(uiColor: .systemBackground)).frame(width: 44, height: 44)
          .background(Color.ink, in: Circle())
      }.accessibilityIdentifier("history-select-done").accessibilityLabel(ux("common.action.done"))
    }.padding(.horizontal, 16).buttonStyle(.plain)
  }
}

struct HistorySource: ViewModifier {
  let id: String
  let namespace: Namespace.ID

  func body(content: Content) -> some View {
    if #available(iOS 18, *) {
      content.matchedTransitionSource(id: id, in: namespace)
    } else {
      content
    }
  }
}

struct HistoryPresentation: ViewModifier {
  @Binding var opened: Clip?
  let items: HistoryItems
  let expanded: Bool
  let namespace: Namespace.ID
  @Environment(\.accessibilityReduceMotion) private var reduced

  func body(content: Content) -> some View {
    let presented = !expanded && opened != nil
    if #available(iOS 18, *) {
      content.navigationDestination(isPresented: Binding(get: { presented }, set: { visible in
        if !visible && !expanded { opened = nil }
      })) {
        if let opened {
          Detail(clip: opened, items: items)
            .navigationTransition(.zoom(sourceID: opened.id, in: namespace))
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, opened.kind == "text" ? "phone-detail" : "image-detail"))
#endif
        }
      }
    } else {
      content.allowsHitTesting(!presented).overlay {
        ZStack {
          if !expanded, let opened {
            Detail(clip: opened, items: items, onClose: { self.opened = nil })
              .transition(reduced ? .opacity : .move(edge: .trailing))
          }
        }.allowsHitTesting(presented)
      }
      .animation(reduced || expanded ? nil : .easeOut(duration: 0.26), value: opened?.id)
    }
  }
}

// The system recognizes a double tap separately from the first tap.
// Keep just one uncommitted single tap across the collection.
@MainActor
final class HistoryTaps {
  private(set) var pressedID: String?
  private var feedback: Binding<Bool>?
  private var pending: Task<Void, Never>?

  func cancel() {
    guard pending != nil else { return }
    pending?.cancel()
    pending = nil
    release()
  }

  private func release() {
    pressedID = nil
    feedback?.wrappedValue = false
    feedback = nil
  }

  func schedule(_ id: String, feedback: Binding<Bool>, tap: @escaping () -> Void) {
    let deadline = ContinuousClock.now.advanced(by: .milliseconds(180))
    cancel()
    pressedID = id
    self.feedback = feedback
    feedback.wrappedValue = true
    pending = Task {
      do { try await Task.sleep(until: deadline, tolerance: .zero) } catch { return }
      guard !Task.isCancelled else { return }
      pending = nil
      release()
      tap()
    }
  }
}

struct HistoryPress: ViewModifier {
  let id: String
  let taps: HistoryTaps
  let immediate: Bool
  let prepare: () -> Void
  let tap: () -> Void
  let doubleTap: () -> Void
  let hold: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var touching = false
  @State private var waiting = false
  private var pressed: Bool { touching || waiting }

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
        if immediate {
          tap()
        } else {
          taps.schedule(id, feedback: $waiting, tap: tap)
          prepare()
        }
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
