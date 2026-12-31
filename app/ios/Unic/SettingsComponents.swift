import SwiftUI

extension Color {
  static let settingsViolet = Color(red: 175 / 255, green: 82 / 255, blue: 222 / 255)
  static let settingsIndigo = Color(red: 88 / 255, green: 86 / 255, blue: 214 / 255)
}

func openAppSettings() {
  if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
}

struct SettingsLabel: View {
  let title: String
  var icon: String?
  var color: Color = .gray
  var subtitle: String?
  var value = ""
  var status: Color = .secondary
  var arrow: String?

  var body: some View {
    HStack(spacing: 12) {
      if let icon { TileIcon(icon: icon, color: color) }
      VStack(alignment: .leading, spacing: 2) {
        Text(title).foregroundStyle(Color.primary)
        if let subtitle {
          Text(subtitle).font(.system(size: 13)).foregroundStyle(Color.secondary)
            .fixedSize(horizontal: false, vertical: true)
        }
      }
      Spacer(minLength: 0)
      if !value.isEmpty {
        Text(value).foregroundStyle(status).lineLimit(1).truncationMode(.middle)
      }
      if let arrow {
        Image(systemName: arrow).font(.system(size: 12, weight: .semibold)).foregroundStyle(Color.secondary)
      }
    }.frame(minHeight: subtitle != nil ? 38 : icon == nil ? 22 : 28).contentShape(Rectangle())
  }
}

struct SettingsAction: View {
  let title: String
  let icon: String
  var trailing = false
  var body: some View {
    HStack(spacing: 9) {
      if !trailing { Image(systemName: icon) }
      Text(title).multilineTextAlignment(.center)
      if trailing { Image(systemName: icon) }
    }.font(.body.weight(.semibold)).foregroundStyle(Color(uiColor: .systemBackground))
      .padding(.horizontal, 10).frame(maxWidth: .infinity, minHeight: 50).background(Color.ink, in: Capsule())
      .contentShape(Capsule())
  }
}

struct SettingsIntro: View {
  let title: String
  let detail: String
  var icon: String?
  var color: Color = .settingsIndigo
  var spacing: CGFloat = 14
  var body: some View {
    VStack(alignment: .leading, spacing: icon == nil ? 7 : spacing) {
      HStack(spacing: 12) {
        if let icon { TileIcon(icon: icon, color: color) }
        Text(title).font(.system(size: icon == nil ? 22 : 20, weight: .bold))
      }
      Text(detail).font(.system(size: 15)).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }.frame(maxWidth: .infinity, alignment: .leading)
  }
}

struct SettingsFlow: View {
  let steps: [(String, String)]
  let color: Color
  var body: some View {
    HStack(alignment: .top, spacing: 6) {
      ForEach(steps.indices, id: \.self) { index in
        if index > 0 {
          Image(systemName: "chevron.right").font(.caption.bold()).frame(height: 40)
        }
        VStack(spacing: 6) {
          Group {
            if steps[index].0 == "brand" {
              Brand(size: 26)
            } else {
              Image(systemName: steps[index].0).font(.system(size: 18)).foregroundStyle(color)
            }
          }.frame(width: 40, height: 40).background(Color.page, in: Circle())
          Text(steps[index].1).font(.system(size: 13)).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }.frame(maxWidth: .infinity)
      }
    }
  }
}

struct AboutPage: View {
  private var version: String {
    let info = Bundle.main.infoDictionary
    let name = info?["CFBundleShortVersionString"] as? String ?? "0.0.0"
    let build = info?["CFBundleVersion"] as? String ?? ""
    return name == "0.0.0" || build.isEmpty || build == name ? name : "\(name) (\(build))"
  }
  var body: some View {
    Form {
      Section {
        VStack(spacing: 6) {
          Brand(size: 84).padding(.bottom, 6)
          Text("Unic").font(.system(size: 22, weight: .bold))
          Text(ux("settings.about.version") + " " + version).foregroundStyle(.secondary)
        }.frame(maxWidth: .infinity).padding(.vertical, 8)
      }.listRowBackground(Color.clear)
      Section {
        Link(destination: URL(string: "https://github.com/UniClipboard/UniClipboard")!) {
          SettingsLabel(title: ux("settings.about.projectHome"), icon: "globe",
                        value: "GitHub", arrow: "arrow.up.right")
        }
        Link(destination: privacyURL) {
          SettingsLabel(title: ux("settings.about.privacyPolicy"), icon: "hand.raised.fill",
                        color: .blue, arrow: "arrow.up.right")
        }.accessibilityIdentifier("about-privacy-policy")
      }.buttonStyle(.plain)
    }
  }
}
