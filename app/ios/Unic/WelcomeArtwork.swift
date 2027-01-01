import SwiftUI

struct WelcomeArtwork: View {
  @State private var floating = false
  @Environment(\.accessibilityReduceMotion) private var reduced
  var body: some View {
    ZStack {
      Circle().fill(Color.ink.opacity(0.06)).frame(width: 216)
      Brand(size: 78)
    }
    .frame(maxWidth: 324, minHeight: 248, maxHeight: 248)
    .overlay(alignment: .topLeading) { chip("type", "Text", .blue).padding(.leading, 6).padding(.top, 10) }
    .overlay(alignment: .topTrailing) { chip("link", "Link", .cyan).padding(.trailing, 4).padding(.top, 20) }
    .overlay(alignment: .bottomLeading) { chip("image", "Image", .green).padding(.leading, 10).padding(.bottom, 16) }
    .overlay(alignment: .bottomTrailing) { chip("file", "File", .orange).padding(.trailing, 8).padding(.bottom, 8) }
    .accessibilityHidden(true)
    .onAppear { floating = !reduced }
  }

  private func chip(_ icon: String, _ kind: String, _ color: Color) -> some View {
    let upload = kind == "Text" || kind == "File"
    return HStack(spacing: 8) {
      Glyph(icon, 13).foregroundStyle(color).frame(width: 26, height: 26)
        .background(color.opacity(0.14), in: RoundedRectangle(cornerRadius: 8))
      VStack(alignment: .leading, spacing: 1) {
        Text(kind == "Link" ? "github.com/unic" : guide("slides.card" + kind + "Title"))
          .font(.system(size: 12, weight: .semibold))
        Text(guide("slides.card" + kind + "Kind")).font(.system(size: 10)).foregroundStyle(.secondary)
      }.lineLimit(1)
    }.padding(.horizontal, 11).padding(.vertical, 8)
      .background(Color.card, in: RoundedRectangle(cornerRadius: 14))
      .overlay(RoundedRectangle(cornerRadius: 14).stroke(.secondary.opacity(0.14), lineWidth: 0.5))
      .shadow(color: .black.opacity(0.1), radius: 14, y: 6)
      .offset(y: floating ? (upload ? -6 : 6) : 0)
      .animation(
        reduced ? nil : .easeInOut(duration: upload ? 2.1 : 2.4).repeatForever(autoreverses: true), value: floating)
  }
}

struct SyncArtwork: View {
  @State private var move = false
  @Environment(\.accessibilityReduceMotion) private var reduced
  var body: some View {
    HStack(spacing: 0) {
      VStack(spacing: 2) {
        VStack(alignment: .leading, spacing: 6) {
          HStack(spacing: 4) {
            ForEach(0..<3, id: \.self) { _ in
              Circle().fill(Color.secondary.opacity(0.11)).frame(width: 5, height: 5)
            }
          }
          Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 86, height: 7)
          Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 58, height: 7)
          Spacer()
          Text("⌘C · git push").font(.system(size: 10, weight: .semibold)).padding(.horizontal, 7)
            .frame(maxWidth: .infinity, minHeight: 22, alignment: .leading).background(
              .quaternary, in: RoundedRectangle(cornerRadius: 8))
        }.padding(10).frame(width: 136, height: 98).background(Color.card, in: RoundedRectangle(cornerRadius: 13))
          .shadow(color: .black.opacity(0.1), radius: 16, y: 8)
        Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 156, height: 6)
      }
      ZStack {
        Rectangle().fill(Color.secondary.opacity(0.11)).frame(height: 1)
        Circle().fill(Color.ink).frame(width: 9).offset(x: reduced ? 0 : move ? 22 : -22)
          .animation(reduced ? nil : .linear(duration: 1.8).repeatForever(autoreverses: false), value: move)
        HStack(spacing: 3) { Glyph("lock", 10); Text("E2EE").font(.system(size: 10, weight: .semibold)) }
          .foregroundStyle(.green).fixedSize().padding(4).background(Color.card, in: Capsule()).offset(y: -21)
      }.frame(maxWidth: .infinity)
      VStack(spacing: 7) {
        Capsule().fill(Color.secondary.opacity(0.11)).frame(width: 30, height: 5)
        Text(guide("slides.syncReceived")).font(.system(size: 10, weight: .semibold)).foregroundStyle(.green)
          .frame(maxWidth: .infinity, minHeight: 25).background(
            .green.opacity(0.12), in: RoundedRectangle(cornerRadius: 9))
        ForEach(0..<2, id: \.self) { _ in
          RoundedRectangle(cornerRadius: 8).fill(Color.secondary.opacity(0.11)).frame(height: 22)
        }
        Spacer()
      }.padding(9).frame(width: 94, height: 156).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
        .shadow(color: .black.opacity(0.12), radius: 16, y: 9)
    }.padding(.horizontal, 8).frame(maxWidth: 324, minHeight: 224)
      .accessibilityHidden(true).onAppear { move = true }
  }
}

struct KeyboardArtwork: View {
  var body: some View {
    VStack(spacing: 10) {
      HStack {
        Text(guide("slides.iosKeyboardLabel")).font(.system(size: 11.5, weight: .semibold)).foregroundStyle(.secondary)
        Spacer()
        Text(guide("slides.iosKeyboardPill")).font(.system(size: 10, weight: .semibold))
          .foregroundStyle(.green).padding(.horizontal, 8).padding(.vertical, 2).background(
            .green.opacity(0.12), in: Capsule())
      }
      HStack(spacing: 8) {
        VStack(spacing: 5) {
          ForEach(0..<3, id: \.self) { index in
            RoundedRectangle(cornerRadius: 3.5).fill(index == 0 ? Color.ink : .secondary.opacity(0.26)).frame(
              width: 11, height: 11)
          }
        }.frame(width: 26, height: 62).background(Color.card, in: RoundedRectangle(cornerRadius: 9))
        VStack(spacing: 6) {
          HStack {
            Text("482 917").font(.system(size: 12, weight: .bold)).monospacedDigit().foregroundStyle(.purple)
            Spacer()
            Text("MacBook Pro").font(.system(size: 10)).foregroundStyle(.secondary)
          }.padding(.horizontal, 9).frame(height: 28).background(Color.card, in: RoundedRectangle(cornerRadius: 9))
          Text("uniclipboard.app").font(.system(size: 12, weight: .semibold)).padding(.horizontal, 9)
            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading).background(
              Color.card, in: RoundedRectangle(cornerRadius: 9))
        }
      }.padding(9).background(Color.secondary.opacity(0.09), in: RoundedRectangle(cornerRadius: 15))
      HStack(spacing: 9) {
        Brand(size: 26)
        VStack(alignment: .leading, spacing: 1) {
          Text(guide("slides.iosShareTitle")).font(.system(size: 12, weight: .semibold))
          Text(guide("slides.iosShareSub")).font(.system(size: 10)).foregroundStyle(.secondary)
        }
        Spacer()
        Glyph("chevron-right", 15).foregroundStyle(.tertiary)
      }.padding(.horizontal, 10).frame(height: 44).background(
        Color.secondary.opacity(0.09), in: RoundedRectangle(cornerRadius: 14))
    }.lineLimit(1).padding(14).frame(maxWidth: 300).background(Color.card, in: RoundedRectangle(cornerRadius: 22))
      .shadow(color: .black.opacity(0.1), radius: 20, y: 10).accessibilityHidden(true)
  }
}
