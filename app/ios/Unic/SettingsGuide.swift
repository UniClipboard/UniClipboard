import SwiftUI

struct ShareGuide: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @State private var showing = false
  private func label(_ key: String) -> String { ux("settingsIos.share." + key) }
  var body: some View {
    Form {
      Section {
        VStack(spacing: 17) {
          ShareIllustration().frame(height: 198).background(Color.page, in: RoundedRectangle(cornerRadius: 18))
          SettingsIntro(title: label("hero.title"), detail: label("hero.description"))
          SettingsFlow(steps: [
            ("square.and.arrow.up", label("flow.tapShare")),
            ("brand", label("flow.pickApp")),
            ("laptopcomputer.and.iphone", label("flow.chooseDevices"))
          ], color: .blue)
          ShareLink(item: label("testMessage")) {
            SettingsAction(title: label("tryButton"), icon: "square.and.arrow.up", trailing: true)
          }.buttonStyle(.plain).accessibilityIdentifier("share-try-now")
        }.padding(.vertical, 11)
      }
      Section(label("worksWith.title")) {
        let count = typeSize.isAccessibilitySize ? 2 : 4
        LazyVGrid(columns: Array(repeating: GridItem(.flexible()), count: count), spacing: 12) {
          ForEach(0..<4) { index in
            VStack(spacing: 8) {
              TileIcon(icon: ["text.alignleft", "link", "photo.fill", "doc"][index],
                       color: [Color.gray, .blue, .orange, .settingsIndigo][index])
              Text(label("worksWith." + ["text", "links", "images", "files"][index]))
                .font(.footnote).foregroundStyle(.secondary)
            }.frame(maxWidth: .infinity).accessibilityElement(children: .combine)
          }
        }.padding(.vertical, 6)
      }
      Section {
        Button { showing = true } label: {
          SettingsLabel(title: label("quickAccess.favoritesRow"), icon: "star.fill", color: .yellow,
                        subtitle: label("quickAccess.favoritesRowSubtitle"), arrow: "chevron.right")
        }.buttonStyle(.plain).accessibilityIdentifier("share-favorites-guide")
      } header: { Text(label("quickAccess.title")) } footer: { Text(label("quickAccess.footer")) }
    }
    .sheet(isPresented: $showing) {
      SettingsGuide(share: true)
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "share-guide"))
#endif
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("share-guide") { showing = $0 }
#endif
  }
}

struct SettingsGuide: View {
  let share: Bool
  @Environment(\.dismiss) private var dismiss
  @Environment(\.accessibilityReduceMotion) private var reduced
  @State private var index = 0
  private var pages: [String] {
    share ? ["openSheet", "findMore", "addFavorite", "moveToTop"] : ["findApp", "openPaste", "chooseAllow"]
  }
  private var prefix: String { share ? "share-guide-" : "clipboard-guide-" }
  private func label(_ key: String, _ args: [String: String] = [:]) -> String {
    ux((share ? "settingsIos.share" : "settingsPermissions.clipboardAccess") + ".guide." + key, args)
  }
  var body: some View {
    VStack(spacing: 0) {
      ZStack {
        Text(label("title")).font(.headline).multilineTextAlignment(.center).padding(.horizontal, 54)
        HStack {
          if index > 0 {
            Button { move(-1) } label: { Image(systemName: "chevron.left").controlTarget() }
              .accessibilityLabel(label("back")).accessibilityIdentifier(prefix + "back")
          }
          Spacer()
          Button { dismiss() } label: {
            Image(systemName: "xmark").frame(width: 34, height: 34).background(.thinMaterial, in: Circle())
              .controlTarget()
          }.accessibilityLabel(label("close")).accessibilityIdentifier(prefix + "close")
        }.foregroundStyle(.secondary)
      }.padding(.horizontal, 10).padding(.top, 18).padding(.bottom, 14)
      VStack(alignment: .leading, spacing: 8) {
        Text(label("progress", ["current": String(index + 1), "total": String(pages.count)]))
          .font(.footnote).foregroundStyle(.secondary)
        HStack(spacing: 6) {
          ForEach(pages.indices, id: \.self) { step in
            Capsule().fill(step <= index ? Color.blue : Color(uiColor: .systemGray5)).frame(height: 4)
          }
        }
      }.padding(.horizontal, 20).padding(.bottom, 12)
      TabView(selection: $index) {
        ForEach(pages.indices, id: \.self) { step in page(step).tag(step) }
      }.tabViewStyle(.page(indexDisplayMode: .never))
      actions
    }.background(Color.card).presentationDetents([.large]).presentationDragIndicator(.visible)
  }

  private func move(_ delta: Int) {
    withAnimation(reduced ? nil : .easeInOut(duration: 0.2)) {
      index = min(pages.count - 1, max(0, index + delta))
    }
  }

  private var actions: some View {
    VStack(spacing: 10) {
      Group {
        if share {
          ShareLink(item: ux("settingsIos.share.testMessage")) {
            SettingsAction(title: label("openShareSheet"), icon: "square.and.arrow.up", trailing: true)
          }
        } else {
          Button(action: openAppSettings) {
            SettingsAction(title: label("openSettings"), icon: "arrow.up.right", trailing: true)
          }
        }
      }.accessibilityIdentifier(prefix + "primary")
      let last = index == pages.count - 1
      Button { if last { dismiss() } else { move(1) } } label: {
        Text(label(last ? "done" : "next")).font(.headline).frame(maxWidth: .infinity, minHeight: 50)
          .background(Color(uiColor: .systemGray4), in: Capsule())
      }.accessibilityIdentifier(prefix + "next")
    }.buttonStyle(.plain).padding(.horizontal, 20).padding(.bottom, 17).padding(.top, 10)
  }

  private func page(_ step: Int) -> some View {
    let key = "steps." + pages[step] + "."
    return ScrollView {
      VStack(alignment: .leading, spacing: 10) {
        Group {
          if share { ShareIllustration(step: step) } else { PasteIllustration(step: step) }
        }.frame(maxWidth: .infinity).frame(height: 300).background(Color.page, in: RoundedRectangle(cornerRadius: 22))
          .accessibilityHidden(true).padding(.bottom, 6)
        Text(label(key + "title")).font(.title2.bold())
        Text(label(key + "description")).padding(.top, -2).font(.subheadline).foregroundStyle(.secondary)
        if !share {
          HStack(alignment: .top, spacing: 12) {
            Image(systemName: "info.circle").foregroundStyle(.secondary)
            Text(label(key + "tip"))
          }.font(.footnote)
            .frame(maxWidth: .infinity, alignment: .leading).padding(14)
            .background(Color.page, in: RoundedRectangle(cornerRadius: 14)).padding(.top, 4)
        }
      }.padding(.horizontal, 20).padding(.bottom, 16)
    }
  }
}

private struct PasteIllustration: View {
  let step: Int
  private func label(_ key: String) -> String { ux("settingsPermissions.clipboardAccess.guide.illustration." + key) }
  var body: some View {
    VStack(alignment: .leading, spacing: 10) {
      Label(step == 0 ? label("settings") : step == 1 ? label("apps") : "Unic", systemImage: "chevron.left")
        .foregroundStyle(.blue)
      Text(step == 0 ? label("apps") : step == 1 ? "Unic" : label("pasteFromOtherApps")).font(.title3.bold())
      if step == 0 {
        Label(label("search"), systemImage: "magnifyingglass").foregroundStyle(.secondary)
          .frame(maxWidth: .infinity, alignment: .leading).padding(8).background(.quaternary, in: Capsule())
      } else if step == 1 {
        Text(label("accessHeader")).foregroundStyle(.secondary)
      }
      VStack(spacing: 0) {
        ForEach(0..<(step == 2 ? 3 : 4), id: \.self) { row in
          HStack {
            if step == 2 {
              Text(label(["ask", "deny", "allow"][row]))
              Spacer()
              if row == 2 { Image(systemName: "checkmark").foregroundStyle(.blue) }
            } else {
              if row == 2 {
                Brand(size: 26)
                Text(step == 0 ? "Unic" : label("pasteFromOtherApps")).fontWeight(.semibold)
                Spacer()
                if step == 1 { Text(label("ask")).foregroundStyle(.secondary) }
              } else {
                RoundedRectangle(cornerRadius: 6).fill(.tertiary).frame(width: 26, height: 26)
                Capsule().fill(.quaternary).frame(width: 68, height: 9)
                Spacer()
              }
              if row == 2 {
                Circle().fill(.blue.opacity(0.25)).frame(width: 22, height: 22)
                  .overlay(Circle().stroke(Color.blue))
              }
              Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
            }
          }.padding(.horizontal, 8).frame(height: 42).highlightStep(row == 2).padding(.horizontal, 5)
        }
      }.background(Color.card, in: RoundedRectangle(cornerRadius: 14))
    }.font(.subheadline).padding(14).dynamicTypeSize(...DynamicTypeSize.medium)
  }
}

private extension View {
  func highlightStep(_ enabled: Bool) -> some View {
    let shape = RoundedRectangle(cornerRadius: 10)
    return background(Color.blue.opacity(enabled ? 0.1 : 0), in: shape)
      .overlay(shape.stroke(enabled ? Color.blue : .clear, lineWidth: 2))
  }
}

private struct ShareIllustration: View {
  var step = 0
  private func label(_ key: String) -> String { ux("settingsIos.share.guide.illustration." + key) }
  var body: some View {
    VStack(spacing: 15) {
      if step < 2 {
        HStack {
          Image(systemName: "text.alignleft").padding(9).background(Color.page, in: RoundedRectangle(cornerRadius: 8))
          VStack(alignment: .leading) {
            Text(label("noteTitle")).font(.subheadline.bold())
            Text(label("noteSubtitle")).font(.caption2).foregroundStyle(.secondary)
          }
          Spacer()
        }
        Divider()
        HStack {
          ForEach(0..<4) { index in
            let selected = index == (step == 0 ? 1 : 3)
            VStack(spacing: 4) {
              Group {
                if selected {
                  if step == 0 { Brand(size: 48) } else { TileIcon(icon: "ellipsis", color: .gray, size: 48) }
                } else {
                  RoundedRectangle(cornerRadius: 10).fill([Color.blue, .gray, .green, .orange][index].opacity(0.55))
                    .frame(width: 48, height: 48)
                }
              }.padding(3).highlightStep(selected)
              Text(name(index)).font(.system(size: 8)).foregroundStyle(.secondary).lineLimit(1)
            }.frame(maxWidth: .infinity).accessibilityElement(children: .combine)
          }
        }
      } else {
        HStack { Spacer(); Text(label("apps")).bold(); Spacer(); Text(label("done")).foregroundStyle(.blue) }
        Text(label("favorites")).foregroundStyle(.secondary)
        ForEach(0..<3) { row in
          let selected = row == (step == 2 ? 2 : 0)
          if row == 2 && step == 2 { Text(label("suggestions")).foregroundStyle(.secondary) }
          HStack {
            if selected && step == 2 { Image(systemName: "plus.circle.fill").foregroundStyle(.green) }
            if selected { Brand(size: 28) } else { TileIcon(icon: "message.fill", color: .green) }
            Text(selected ? "Unic" : label(row == 1 ? "messages" : "notes"))
            Spacer()
            Image(systemName: "line.3.horizontal")
          }.padding(7).highlightStep(selected)
        }
      }
    }.font(.subheadline).padding(14).background(Color.card, in: RoundedRectangle(cornerRadius: 24))
      .shadow(color: .black.opacity(0.09), radius: 12, y: 5).padding(.horizontal, 10)
      .dynamicTypeSize(...DynamicTypeSize.medium).accessibilityHidden(true)
  }

  private func name(_ index: Int) -> String {
    if step == 0 && index == 1 { return "Unic" }
    let keys = step == 0 ? ["airDrop", "", "messages", "notes"] : ["messages", "notes", "reminders", "more"]
    return label(keys[index])
  }
}
