import SwiftUI

private enum KeyboardStep: Int, CaseIterable {
  case enable, access, use

  var key: String { ["enable", "access", "use"][rawValue] }
  var identifier: String { ["add", "full-access", "switch"][rawValue] }
  var title: String { keyboardCopy("guide." + key + ".title") }
  var detail: String { keyboardCopy("guide." + key + ".body") }
  var tab: String { keyboardCopy("guide." + key + ".tab") }
}

private func keyboardCopy(_ key: String) -> String { ux("settingsIos.keyboard." + key) }

struct KeyboardSetup: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  let added: Bool
  let tryTyping: () -> Void
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var selected: KeyboardStep?
  private var next: KeyboardStep { added ? .access : .enable }
  private var step: KeyboardStep { selected ?? next }

  var body: some View {
    VStack(spacing: 18) {
      steps
      TabView(selection: Binding(get: { step }, set: { selected = $0 })) {
        ForEach(KeyboardStep.allCases, id: \.self) { page in
          KeyboardIllustration(step: page).tag(page)
        }
      }.tabViewStyle(.page(indexDisplayMode: .never)).frame(height: 194)
        .clipShape(RoundedRectangle(cornerRadius: 20)).accessibilityHidden(true)
      instructions
      if step == .use {
        Button(action: tryTyping) {
          SettingsAction(title: keyboardCopy("guide.try"), icon: "keyboard")
        }.accessibilityIdentifier("keyboard-try-button")
      } else {
        Button(action: openAppSettings) {
          SettingsAction(title: keyboardCopy("openSettings"), icon: "arrow.up.right", trailing: true)
        }.accessibilityIdentifier("keyboard-open-settings")
      }
    }.buttonStyle(.plain).padding(.vertical, 6)
      .onValueChange(of: next) { _ in selected = nil }
  }

  private var steps: some View {
    let vertical = typeSize.isAccessibilitySize
    let layout = vertical ? AnyLayout(VStackLayout(spacing: 4)) : AnyLayout(HStackLayout(spacing: 4))
    return layout {
      ForEach(KeyboardStep.allCases, id: \.self) { page in
        let active = page == step
        let complete = page == .enable && added
        Button {
          withAnimation(reduced ? nil : .easeInOut(duration: 0.22)) { selected = page }
        } label: {
          HStack(spacing: 6) {
            Image(systemName: complete ? "checkmark.circle.fill" : "\(page.rawValue + 1).circle.fill")
              .font(.body).foregroundStyle(complete ? .green : active ? Color.settingsIndigo : .secondary)
            Text(page.tab).font(.subheadline.weight(active ? .semibold : .regular))
              .multilineTextAlignment(.center)
              .foregroundStyle(active ? Color.primary : .secondary)
          }.frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
            .background(active && vertical ? Color.card : .clear, in: RoundedRectangle(cornerRadius: 18))
        }.accessibilityIdentifier("keyboard-step-" + page.identifier)
          .accessibilityLabel(page.title)
          .accessibilityValue(complete ? keyboardCopy("status.done") : "")
          .accessibilityAddTraits(active ? .isSelected : [])
      }
    }.background {
      if !vertical {
        GeometryReader { geo in
          let width = (geo.size.width - 8) / 3
          Capsule().fill(Color.card).shadow(color: .black.opacity(0.09), radius: 3, y: 1)
            .frame(width: width).offset(x: CGFloat(step.rawValue) * (width + 4))
            .animation(reduced ? nil : .spring(response: 0.32, dampingFraction: 0.88), value: step)
        }
      }
    }.padding(3).background(Color.page, in: RoundedRectangle(cornerRadius: 24))
  }

  // Measure every translation to keep the settings action in place while paging.
  private var instructions: some View {
    ZStack(alignment: .topLeading) {
      ForEach(KeyboardStep.allCases, id: \.self) { page in
        VStack(alignment: .leading, spacing: 8) {
          Text(page.title).font(.title3.bold())
          Text(page.detail).font(.subheadline).foregroundStyle(.secondary).lineSpacing(2)
        }.fixedSize(horizontal: false, vertical: true)
          .opacity(page == step ? 1 : 0)
      }
    }.frame(maxWidth: .infinity, alignment: .leading)
      .accessibilityElement(children: .ignore)
      .accessibilityLabel(step.title + ". " + step.detail)
  }
}

private struct KeyboardIllustration: View {
  let step: KeyboardStep
  @Environment(\.colorScheme) private var scheme
  private let tint = Color.settingsIndigo
  private var surface: Color { Color(uiColor: .secondarySystemGroupedBackground) }

  var body: some View {
    ZStack {
      Color.page
      LinearGradient(colors: [tint.opacity(0.13), tint.opacity(0.035)], startPoint: .topLeading,
                     endPoint: .bottomTrailing)
      if step == .use { keyboard } else { settings }
    }.dynamicTypeSize(.medium).accessibilityHidden(true)
  }

  private var settings: some View {
    VStack(spacing: 14) {
      ZStack {
        Text(keyboardCopy("guide.keyboards")).font(.system(size: 15, weight: .semibold))
        HStack(spacing: 3) {
          Image(systemName: "chevron.left").font(.footnote.bold())
          Text("Unic").font(.footnote)
          Spacer()
          Text(keyboardCopy("guide.example")).font(.caption2).foregroundStyle(Color.secondary)
        }.foregroundStyle(.blue)
      }
      VStack(spacing: 0) {
        toggle("Unic", active: step == .enable)
        Divider().padding(.leading, 14)
        toggle(keyboardCopy("setup.fullAccess.title"), active: step == .access)
      }.background(surface, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: tint.opacity(0.12), radius: 10, y: 6)
    }.padding(.horizontal, 20).frame(maxWidth: 390)
  }

  private func toggle(_ name: String, active: Bool) -> some View {
    HStack(spacing: 8) {
      Text(name).font(.system(size: 15, weight: active ? .semibold : .regular))
        .foregroundStyle(active ? Color.primary : .secondary)
      Spacer(minLength: 0)
      let enabled = active || step == .access
      Capsule().fill(enabled ? Color.green : Color(uiColor: .systemGray4)).frame(width: 48, height: 28)
        .overlay(alignment: enabled ? .trailing : .leading) {
          Circle().fill(.white).padding(2).shadow(color: .black.opacity(0.14), radius: 2, y: 1)
        }
        .overlay {
          if active {
            Capsule().stroke(tint, lineWidth: 2).padding(-5)
            Capsule().stroke(tint.opacity(0.13), lineWidth: 5).padding(-8)
          }
        }
    }.padding(.horizontal, 16).frame(height: 54)
  }

  private var keyboard: some View {
    VStack(spacing: 7) {
      ForEach(["QWERTYUIOP", "ASDFGHJKL", "ZXCVBNM"], id: \.self) { row in
        HStack(spacing: 5) {
          ForEach(Array(row), id: \.self) { letter in
            key.overlay(Text(String(letter)).font(.caption2).foregroundStyle(.secondary))
          }
        }.padding(.horizontal, CGFloat(10 - row.count) * 14)
      }
      HStack(spacing: 5) {
        key.frame(width: 48).overlay(Text("123").font(.caption))
        key
        key.frame(width: 62).overlay(Image(systemName: "return"))
      }
      HStack {
        Image(systemName: "globe").font(.title2).foregroundStyle(tint).frame(width: 38, height: 38)
          .background(surface, in: Circle()).overlay(Circle().stroke(tint, lineWidth: 2))
        Spacer()
        Image(systemName: "mic").font(.title3).foregroundStyle(.secondary)
      }.padding(.horizontal, 9)
    }.padding(.horizontal, 10).frame(maxWidth: 380)
      .overlay(alignment: .bottomLeading) {
        VStack(spacing: 0) {
          HStack(spacing: 10) {
            Brand(size: 25)
            Text("Unic").font(.body.weight(.semibold))
            Spacer()
            Image(systemName: "checkmark").font(.subheadline.bold()).foregroundStyle(tint)
          }.padding(12)
          Divider()
          HStack {
            Image(systemName: "face.smiling")
            Text("Emoji").font(.subheadline)
            Spacer()
          }.foregroundStyle(.secondary).padding(12)
        }.frame(width: 175).background(surface, in: RoundedRectangle(cornerRadius: 18))
          .shadow(color: .black.opacity(scheme == .dark ? 0.45 : 0.16), radius: 12, y: 6)
          .padding(.leading, 14).padding(.bottom, 46)
      }
  }

  private var key: some View {
    RoundedRectangle(cornerRadius: 5).fill(surface).frame(height: 26)
      .shadow(color: .black.opacity(0.2), radius: 0, y: 1)
  }
}
