import SwiftUI

extension View {
  // The app and Share extension both support iOS 16.4.
  @ViewBuilder
  func onValueChange<Value: Equatable>(of value: Value, perform action: @escaping (Value) -> Void) -> some View {
    if #available(iOS 17, *) {
      onChange(of: value) { _, next in action(next) }
    } else {
      onChange(of: value, perform: action)
    }
  }
}
