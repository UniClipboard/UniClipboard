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
