import SwiftUI

struct HistorySource: ViewModifier {
  let id: String
  let namespace: Namespace.ID

  func body(content: Content) -> some View {
    if #available(iOS 18, *) {
      content.matchedTransitionSource(id: id, in: namespace) { source in
        source.clipShape(RoundedRectangle(cornerRadius: 14))
      }
    } else {
      content
    }
  }
}

struct HistoryPresentation: ViewModifier {
  @Binding var opened: Clip?
  let expanded: Bool
  let namespace: Namespace.ID
  @Environment(\.accessibilityReduceMotion) private var reduced

  private struct Destination: Hashable {
    let clip: Clip
    static func == (lhs: Self, rhs: Self) -> Bool { lhs.clip.id == rhs.clip.id }
    func hash(into hasher: inout Hasher) { hasher.combine(clip.id) }
  }

  private var destination: Binding<Destination?> {
    Binding(get: { expanded ? nil : opened.map(Destination.init) }, set: {
      if !expanded { opened = $0?.clip }
    })
  }

  func body(content: Content) -> some View {
    if #available(iOS 18, *), !reduced {
      content.navigationDestination(item: destination) { item in
        Detail(clip: item.clip, nativeTransition: true)
          .navigationTransition(.zoom(sourceID: item.clip.id, in: namespace))
      }
    } else {
      content.allowsHitTesting(expanded || opened == nil)
        .overlay {
          if !expanded, let opened {
            Detail(clip: opened, onClose: { self.opened = nil }).id(opened.id)
              .transition(reduced ? .opacity : .move(edge: .trailing))
          }
        }
        .animation(reduced ? nil : .easeOut(duration: 0.26), value: opened?.id)
    }
  }
}
