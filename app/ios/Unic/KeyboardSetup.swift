import SwiftUI

struct KeyboardSetup: View {
  let added: Bool
  let fullAccess: Bool
  let tryTyping: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var selected: Int?
  private var step: Int { selected ?? (added ? (fullAccess ? 2 : 1) : 0) }
  private var accent: Color { .settingsIndigo }
  private func label(_ key: String) -> String { ux("settingsIos.keyboard." + key) }

  var body: some View {
    VStack(alignment: .leading, spacing: 14) {
      HStack(spacing: 10) {
        Brand(size: 32)
        Text(label(fullAccess ? "ready.title" : added ? "almostThere.title" : "hero.title"))
          .font(.title3.bold())
      }
      VStack(spacing: 0) {
        ForEach(0..<3) { index in
          if index > 0 { Divider().padding(.leading, 38) }
          stepButton(index)
          if step == index {
            VStack(alignment: .leading, spacing: 10) {
              Text(label(["illustration.enable", "illustration.access", "setup.switch.instructions"][index]))
                .font(.subheadline).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
              illustration(index)
              if index == 1 {
                Label(label("setup.fullAccess.readsOnly"), systemImage: "lock.shield")
                  .font(.footnote).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
              }
            }.padding(.bottom, 12)
          }
        }
      }
      if step == 2 {
        Button(action: tryTyping) {
          SettingsAction(title: label("howToUse.tryLabel"), icon: "keyboard")
        }.buttonStyle(.plain).accessibilityIdentifier("keyboard-try-button")
      } else {
        Button(action: openAppSettings) {
          SettingsAction(title: label("openSettings"), icon: "gearshape.fill")
        }.buttonStyle(.plain).accessibilityIdentifier("keyboard-open-settings")
      }
    }.padding(.vertical, 8)
      .onChange(of: added) { _ in selected = nil }
      .onChange(of: fullAccess) { _ in selected = nil }
  }

  private func stepButton(_ index: Int) -> some View {
    let completed = index == 0 ? added : fullAccess
    let key = ["add", "fullAccess", "switch"][index]
    let status = completed ? ["done", "on", "detected"][index] : index == 0 ? "notAdded" : "notChecked"
    return Button {
      withAnimation(reduced ? nil : .easeInOut(duration: 0.2)) { selected = step == index ? -1 : index }
    } label: {
      HStack(spacing: 10) {
        Image(systemName: completed ? "checkmark.circle.fill" : "\(index + 1).circle.fill")
          .font(.system(size: 23)).foregroundStyle(completed ? .green : step == index ? accent : Color.secondary)
          .frame(width: 28)
        Text(label("setup." + key + ".title")).font(.body.weight(step == index ? .semibold : .regular))
        Spacer(minLength: 0)
        Text(label("status." + status)).font(.footnote)
          .foregroundStyle(completed ? Color.green : .secondary)
        Image(systemName: step == index ? "chevron.up" : "chevron.down")
          .font(.caption.bold()).foregroundStyle(.secondary)
      }.frame(minHeight: 50).contentShape(Rectangle())
    }.buttonStyle(.plain).accessibilityAddTraits(step == index ? .isSelected : [])
      .accessibilityIdentifier("keyboard-step-" + ["add", "full-access", "switch"][index])
  }

  private func illustration(_ index: Int) -> some View {
    VStack(spacing: 10) {
      HStack {
        Label(index == 2 ? label("howToUse.switchTitle") : label("illustration.keyboards"),
              systemImage: index == 2 ? "globe" : "chevron.left").font(.footnote.weight(.medium))
        Spacer()
        Text(label("illustration.example")).font(.caption2).foregroundStyle(.secondary)
      }
      if index == 2 {
        HStack {
          Image(systemName: "globe").font(.title2).foregroundStyle(accent).padding(10)
            .background(accent.opacity(0.12), in: Circle())
          Image(systemName: "arrow.right").foregroundStyle(.secondary)
          HStack {
            Brand(size: 24)
            Text("Unic").font(.subheadline.bold())
            Spacer()
            Image(systemName: "checkmark").foregroundStyle(accent)
          }.padding(10).background(Color.card, in: RoundedRectangle(cornerRadius: 12))
        }
      } else {
        VStack(spacing: 0) {
          switchRow("Unic", highlight: index == 0)
          if index == 1 {
            Divider()
            switchRow(label("setup.fullAccess.title"), highlight: true)
          }
        }.background(Color.card, in: RoundedRectangle(cornerRadius: 12))
        if index == 1 {
          HStack {
            Image(systemName: "exclamationmark.triangle").foregroundStyle(.orange)
            Text(label("setup.fullAccess.systemWarning")).foregroundStyle(.secondary)
            Spacer(minLength: 2)
            Text(label("illustration.allow")).fontWeight(.semibold).foregroundStyle(.blue)
          }.font(.caption)
        }
      }
    }.padding(12).background(Color.page, in: RoundedRectangle(cornerRadius: 16))
      .allowsHitTesting(false).accessibilityHidden(true)
  }

  private func switchRow(_ title: String, highlight: Bool) -> some View {
    HStack {
      Text(title).font(.subheadline.weight(highlight ? .semibold : .regular))
      Spacer()
      if highlight { Image(systemName: "arrow.right").font(.footnote.bold()).foregroundStyle(accent) }
      Capsule().fill(Color.green).frame(width: 44, height: 26)
        .overlay(alignment: .trailing) { Circle().fill(.white).padding(2) }
    }.padding(10).overlay(RoundedRectangle(cornerRadius: 12).stroke(highlight ? accent : .clear, lineWidth: 1.5))
  }
}
