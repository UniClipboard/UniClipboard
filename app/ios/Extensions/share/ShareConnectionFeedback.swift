import SwiftUI

// A waiting arc has no percentage or completion state. Only Engine bytes drive the transfer ring.
struct ConnectionArc: View {
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var portion = 0.08

  var body: some View {
    Circle().trim(from: 0, to: reduceMotion ? 0.2 : portion)
      .stroke(Color.blue, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
      .padding(1.25).rotationEffect(.degrees(-90))
      .onAppear {
        guard !reduceMotion else { return }
        withAnimation(.timingCurve(0.08, 0.75, 0.2, 1, duration: 30)) { portion = 0.72 }
      }
      .accessibilityHidden(true)
  }
}

struct PlaceholderPulse: ViewModifier {
  @State private var bright = false

  func body(content: Content) -> some View {
    content.opacity(bright ? 1 : 0.6)
      .onAppear {
        withAnimation(.easeInOut(duration: 0.85).repeatForever(autoreverses: true)) {
          bright = true
        }
      }
  }
}
