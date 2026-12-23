import SwiftUI

private func label(_ key: String, _ arguments: CVarArg...) -> String {
  String(format: NSLocalizedString(key, comment: ""), locale: .current, arguments: arguments)
}

private extension ShareDelivery {
  var text: String {
    switch self {
    case .preparing: label("Preparing…")
    case .queued: label("Queued")
    case .sending(let fraction): fraction.map { label("Sending %d%%", Int($0 * 100)) } ?? label("Sending…")
    case .confirming: label("Waiting for receipt")
    case .received: label("Received")
    case .stored: label("Stored on Relay")
    case .unconfirmed: label("Receipt unconfirmed")
    case .declined: label("Declined")
    case .tooLarge: label("Size limit exceeded")
    case .failed, .blocked: label("Transfer failed")
    case .unavailable: label("Device unavailable")
    case .notSaved: label("Couldn’t save to history")
    case .stopped: label("Not sent")
    }
  }
}

struct ShareSheet: View {
  private enum Prompt: String, Identifiable {
    case stop, handoff, history
    var id: String { rawValue }
  }

  @ObservedObject var model: ShareModel
  @Environment(\.dynamicTypeSize) private var textSize
  @Environment(\.colorScheme) private var scheme
  @State private var prompt: Prompt?

  private var large: Bool { textSize >= .xxLarge }
  private var ink: Color { Color(uiColor: .label) }
  private var card: Color { Color(uiColor: .secondarySystemGroupedBackground) }
  private var picking: Bool { model.phase == .picking }

  var body: some View {
    GeometryReader { bounds in
      let small = bounds.size.height < 580
      VStack(spacing: 0) {
        header.padding(.vertical, small ? 6 : 12)
        ScrollView {
          VStack(spacing: 12) {
            preview
            if model.phase == .publishFailed {
              Text(label("Couldn’t save these items. Try again."))
              ForEach(model.pending) { Text(verbatim: $0.title).lineLimit(2) }
            } else {
              if picking, let notice { Text(notice).multilineTextAlignment(.center).padding(.vertical, 8) }
              if !model.devices.isEmpty {
                HStack {
                  Text(picking ? label("Choose devices") : label("Recipients")).fontWeight(.semibold)
                  Spacer()
                  Text(model.selection.isEmpty ? label("Select one or more") : label("%d selected", model.selection.count))
                }
                .font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 4)
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12),
                                          count: large || bounds.size.width < 310 ? 1 : 2), spacing: 12) {
                  ForEach(model.devices) { device in tile(device, small: small) }
                }
              } else if model.preparingDevices {
                ProgressView(label("Finding devices…")).padding()
              }
              if !picking, model.items.count > 1 {
                ForEach(model.devices.filter { model.selection.contains($0.id) }) { device in
                  DisclosureGroup(device.name) {
                    ForEach(model.items) { item in
                      HStack {
                        Text(verbatim: item.title).lineLimit(1)
                        Spacer()
                        Text(model.results[item.id]?[device.id]?.text ?? label("Queued")).layoutPriority(1)
                      }.font(.footnote)
                    }
                  }
                }
              }
              if large { summaryView }
            }
          }.padding(.bottom, 6)
        }.scrollBounceBehavior(.basedOnSize)
        if !large { summaryView.frame(minHeight: small ? 36 : 48) }
        action.padding(.vertical, small ? 5 : 10)
      }
      .padding(.horizontal, small ? 12 : 16)
    }
    .foregroundStyle(ink)
    .background(Color(uiColor: .systemGroupedBackground).ignoresSafeArea())
    .interactiveDismissDisabled(model.locked)
    .onChange(of: model.phase) { _, next in
      prompt = nil
      if next != .closing { AccessibilityNotification.Announcement(summary).post() }
    }
    .onChange(of: model.confirming) { _, waiting in
      if waiting { AccessibilityNotification.Announcement(label("Waiting for receipt")).post() }
    }
    .alert(item: $prompt) { item in
      switch item {
      case .stop:
        Alert(title: Text(label("Stop sending?")), message: Text(label("Items already received can’t be recalled.")),
              primaryButton: .destructive(Text(label("Stop sending")), action: model.stop),
              secondaryButton: .cancel(Text(label("Keep waiting"))))
      case .handoff:
        Alert(title: Text(label("Continue in Unic?")),
              message: Text(label("Save unsent items, then open Unic manually to choose devices. Nothing sends automatically.")),
              primaryButton: .default(Text(label("Save and finish")), action: model.publish),
              secondaryButton: .cancel(Text(label("Stay here"))))
      case .history:
        Alert(title: Text(label("View in Unic")),
              message: Text(label("Open Unic manually to view history. Nothing will be sent again.")),
              primaryButton: .default(Text(label("Done")), action: model.close),
              secondaryButton: .cancel(Text(label("Stay here"))))
      }
    }
  }

  private var header: some View {
    ZStack {
      Text(label("Send to")).font(.headline).lineLimit(1).minimumScaleFactor(0.7)
        .padding(.horizontal, 84).accessibilityAddTraits(.isHeader)
      HStack {
        Button { prompt = model.pending.isEmpty ? .history : .handoff } label: {
          HStack(spacing: 5) {
            Text(verbatim: "Unic").font(.system(size: 15, weight: .semibold))
            Image(systemName: "arrow.up.right").font(.system(size: 13, weight: .semibold))
          }.frame(width: 80, height: 44).background(card, in: Capsule())
        }
        .accessibilityLabel(model.pending.isEmpty ? label("View in Unic") : label("Continue in Unic?"))
        .accessibilityIdentifier("share-continue")
        .disabled(!model.canContinue).opacity(model.canContinue ? 1 : 0.4)
        Spacer()
        Button { if model.phase == .sending { prompt = .stop } else { model.close() } } label: {
          Image(systemName: "xmark").font(.system(size: 16, weight: .semibold))
            .frame(width: 44, height: 44).background(card, in: Circle())
        }
        .disabled(model.locked && model.phase != .sending)
        .accessibilityLabel(model.phase == .sending ? label("Stop sending") : label("Close"))
        .accessibilityIdentifier("send-close")
      }.buttonStyle(.plain)
    }.dynamicTypeSize(...DynamicTypeSize.xxxLarge)
  }

  private var preview: some View {
    HStack(spacing: 12) {
      if let item = model.items.first {
        if let image = item.thumbnail {
          Image(uiImage: image).resizable().scaledToFill().frame(width: 44, height: 44)
            .clipShape(RoundedRectangle(cornerRadius: 10)).accessibilityHidden(true)
        } else {
          Image(systemName: item.symbol).font(.system(size: 23)).foregroundStyle(.orange)
            .frame(width: 44, height: 44).background(.orange.opacity(0.13), in: RoundedRectangle(cornerRadius: 10))
        }
        VStack(alignment: .leading, spacing: 2) {
          Text(verbatim: item.title).font(.subheadline.weight(.semibold)).lineLimit(2).truncationMode(.middle)
          let bytes = model.items.reduce(0) { $0 + $1.bytes }
          let size = ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
          Text(model.items.count > 1 ? label("%d items · %@", model.items.count, size) : size)
            .font(.footnote).foregroundStyle(.secondary)
        }
      } else if model.problem == .limit || model.problem == .unreadable {
        Image(systemName: "exclamationmark.triangle").foregroundStyle(.orange)
        Text(label("Share unavailable"))
      } else {
        ProgressView()
        Text(label("Preparing…"))
      }
      Spacer(minLength: 0)
    }.padding(12).background(card, in: RoundedRectangle(cornerRadius: 18))
  }

  private func tile(_ device: ShareDevice, small: Bool) -> some View {
    let chosen = model.selection.contains(device.id)
    let states = model.deliveries(device.id)
    let result = states.first(where: \.active) ?? states.first(where: { $0 != .received && $0 != .stored })
      ?? states.first(where: { $0 == .stored }) ?? states.first
    let route = switch device.route {
    case .connected: label("Connected")
    case .relay: label("Relay available")
    case .unknown: label("Not connected")
    }
    let status = result?.text ?? (chosen && model.locked ? label("Queued") : route)
    let (tint, badge) = appearance(result, device: device)
    let size: CGFloat = small ? 56 : 68
    let shape = RoundedRectangle(cornerRadius: 18)
    let row = large ? AnyLayout(HStackLayout(spacing: 14)) : AnyLayout(VStackLayout(spacing: 6))
    return Button { model.toggle(device) } label: {
      row {
        ZStack {
          Circle().strokeBorder(.secondary.opacity(0.2), lineWidth: 2.5)
          if let result {
            if case .sending(let portion?) = result {
              ring(tint, portion)
            } else if result.active {
              ProgressView().tint(tint).scaleEffect(size / 22)
            } else { ring(tint, 1) }
          }
          Circle().fill(card).padding(5)
          Circle().fill(.secondary.opacity(0.09)).padding(7)
          DeviceCat(features: device.cat).frame(width: 36, height: 33)
        }
        .frame(width: size, height: size)
        .overlay(alignment: .bottomTrailing) {
          Image(systemName: badge).font(.system(size: result == nil ? 12 : 16, weight: .semibold))
            .foregroundStyle(result == nil ? Color.secondary : tint).frame(width: 21, height: 21)
            .background(card, in: Circle()).padding(3)
        }
        VStack(alignment: large ? .leading : .center, spacing: 3) {
          Text(verbatim: device.name).font(.subheadline.weight(.semibold)).lineLimit(1)
          Text(status).font(.footnote).foregroundStyle(result == nil ? Color.secondary : tint)
            .lineLimit(large ? nil : 2).multilineTextAlignment(large ? .leading : .center).monospacedDigit()
        }
        if large { Spacer(minLength: 16) }
      }
      .padding(.horizontal, 8).padding(.vertical, 8)
      .frame(maxWidth: .infinity, minHeight: large ? 100 : small ? 123 : 149)
      .background(card, in: shape)
      .overlay { shape.strokeBorder(tint.opacity(chosen ? 1 : 0), lineWidth: 1.5) }
      .overlay(alignment: .topLeading) {
        if !large && picking {
          Circle().fill(device.route == .connected ? Color.green : device.route == .relay ? .blue : .gray)
            .frame(width: 7, height: 7).padding(14)
        }
      }
      .overlay(alignment: .topTrailing) {
        if chosen && picking { Image(systemName: "checkmark.circle.fill").font(.system(size: 21)).padding(10) }
      }
      .opacity(chosen || picking ? 1 : 0.62)
      .contentShape(shape)
    }
    .buttonStyle(ShareButtonStyle())
    .disabled(!picking)
    .accessibilityLabel(device.name).accessibilityValue(status)
    .accessibilityAddTraits(chosen ? .isSelected : [])
    .accessibilityIdentifier("send-device-tile-" + device.id)
  }

  private func appearance(_ status: ShareDelivery?, device: ShareDevice) -> (Color, String) {
    let kind = switch device.kind {
    case "phone": "iphone"
    case "tablet": "ipad"
    case "computer": "laptopcomputer"
    default: "display"
    }
    switch status {
    case .received: return (scheme == .dark ? .green : Color(red: 0.09, green: 0.47, blue: 0.23), "checkmark.circle.fill")
    case .stored: return (.blue, "cloud.fill")
    case .unconfirmed: return (scheme == .dark ? .orange : .brown, "questionmark.circle.fill")
    case nil: return (ink, kind)
    default: return status?.active == true ? (.blue, kind) : (.red, "exclamationmark.circle.fill")
    }
  }

  private func ring(_ tint: Color, _ portion: Double) -> some View {
    Circle().trim(from: 0, to: portion).stroke(tint, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
      .padding(1.25).rotationEffect(.degrees(-90))
  }

  private var notice: String? {
    switch model.problem {
    case .limit: return label("Too many items or too much data. Share fewer items.")
    case .unreadable: return label("Can’t read every item. Check the files and share again.")
    case .uninitialized: return label("Open Unic to set up this device first.")
    case .busy: return label("Unic is busy. Try again or continue in Unic.")
    case .unavailable: return label("Can’t load devices. Try again.")
    case .trustChanged: return label("Devices changed. Choose again.")
    case nil:
      return !model.preparingDevices && model.devices.isEmpty ? label("Pair a device in Unic first.") : nil
    }
  }

  private var summary: String {
    switch model.phase {
    case .picking: return model.selection.isEmpty ? "" : label("Tap Send to confirm.")
    case .sending: return model.confirming ? label("Waiting for receipt") : label("Sending…")
    case .stopping: return label("Stopping…")
    case .publishing: return label("Saving…")
    case .publishFailed, .closing: return ""
    case .finished:
      let states = model.results.values.flatMap(\.values)
      if states.contains(.unconfirmed) { return label("Check the recipient before sending again.") }
      if states.contains(.notSaved) { return label("Can’t send without a saved history item.") }
      if model.total == 1 { return states.first?.text ?? label("Not sent") }
      if states.allSatisfy({ $0 == .stored }) { return label("Stored on Relay") }
      if model.items.count == 1 {
        return label("%d of %d devices received the item", model.received, model.total)
      }
      if model.selection.count > 1 {
        return label("%d of %d deliveries confirmed", model.received, model.total)
      }
      return label("Received %d of %d", model.received, model.total)
    }
  }

  private var summaryView: some View {
    Text(summary).font(.footnote).multilineTextAlignment(.center)
      .foregroundStyle(.secondary).accessibilityIdentifier("share-summary")
  }

  private var actionTitle: String {
    switch model.phase {
    case .picking:
      if model.canRetryStart { return label("Try again") }
      if model.selection.count == 1, let selected = model.devices.first(where: { model.selection.contains($0.id) }) {
        return label("Send to %@", selected.name)
      }
      return model.selection.isEmpty ? label("Send") : label("Send to %d devices", model.selection.count)
    case .finished: return model.canRetrySend ? label("Retry failed transfers") : label("Done")
    case .publishFailed: return label("Try again")
    case .closing: return label("Done")
    default: return summary
    }
  }

  private var action: some View {
    let disabled = model.locked || (picking && !model.ready && !model.canRetryStart)
    let done = model.phase == .finished && !model.canRetrySend
    return Button {
      if model.canRetryStart { model.connect() }
      else if model.phase == .publishFailed { model.publish() }
      else if done { model.close() }
      else { model.send() }
    } label: {
      HStack(spacing: 8) {
        if picking && !model.canRetryStart { Image(systemName: "paperplane") }
        if model.locked { ProgressView().controlSize(.small).tint(card).accessibilityHidden(true) }
        ViewThatFits(in: .horizontal) {
          Text(actionTitle).fixedSize()
          Text(picking && !model.selection.isEmpty ? label("Send (%d)", model.selection.count) : actionTitle)
            .lineLimit(1).minimumScaleFactor(0.65)
        }
      }
      .font(.headline).monospacedDigit().padding(.horizontal, 12)
      .frame(maxWidth: .infinity, minHeight: 52)
      .foregroundStyle(card).background(ink, in: Capsule())
      .opacity(disabled && !model.locked ? 0.38 : 1)
    }
    .buttonStyle(ShareButtonStyle())
    .disabled(disabled)
    .dynamicTypeSize(...DynamicTypeSize.accessibility2)
    .accessibilityLabel(actionTitle)
    .accessibilityIdentifier(done ? "share-done" : "share-send")
  }
}

private struct ShareButtonStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View {
    configuration.label.opacity(configuration.isPressed ? 0.72 : 1)
  }
}
