import Foundation

/// One history item during the keyboard session. The panel can close while a send is active.
@MainActor
final class KeyboardSendProgress {
  typealias Report = @MainActor (ShareDelivery) -> Void
  private var attempts: [String: UUID] = [:]
  private(set) var states: [String: ShareDelivery] = [:]
  var hasActiveSend: Bool { states.values.contains(where: \.active) }
  var onChange: ((String, ShareDelivery) -> Void)?

  func start(device: String, submit: (@escaping Report) -> Void) {
    if let state = states[device], !state.retryable { return }
    let attempt = UUID()
    attempts[device] = attempt
    states[device] = .preparing
    onChange?(device, .preparing)
    submit { [weak self] next in
      guard let self, self.attempts[device] == attempt, let previous = self.states[device],
            previous.active || (previous == .stored && next == .received), previous != next else { return }
      if self.onChange == nil && !next.active {
        self.states[device] = nil
        self.attempts[device] = nil
        return
      }
      self.states[device] = next
      self.onChange?(device, next)
    }
  }

  // A new visit can explicitly send again. Keep in-flight submissions bound to their buttons.
  func detach() {
    onChange = nil
    states = states.filter { $0.value.active }
    attempts = attempts.filter { states[$0.key] != nil }
  }
}
