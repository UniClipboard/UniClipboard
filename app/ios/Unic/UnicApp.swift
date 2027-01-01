import SwiftUI

@main
struct UnicApp: App {
  @StateObject private var state = AppState()
  @Environment(\.scenePhase) private var phase

  init() {
    UnicStartup.markNativeEntry()
    if UIApplication.shared.applicationState != .background { UnicStartup.prepareExistingProfile() }
  }

  var body: some Scene {
    WindowGroup {
      RootPage()
        .sheet(item: $state.incoming, onDismiss: state.shareDismissed) { clip in
          SendSheet(clip: clip, systemShare: true)
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, "incoming"))
#endif
        }
        .environmentObject(state)
        .environmentObject(state.transfers)
        .onOpenURL { url in
          IncomingShare.noteHandoff(url)
          state.shareDismissed()
        }
        .onAppear { if phase == .active { state.activate() } }
        .onValueChange(of: phase) { value in
          if value == .active { state.activate() }
          if value == .background { state.suspend() }
        }
        .alert("Unic", isPresented: Binding(get: { state.issue != nil }, set: { if !$0 { state.issue = nil } })) {
          Button("OK") { state.issue = nil }
        } message: { Text(state.issue ?? "") }
    }
  }
}

private struct RootPage: View {
  @EnvironmentObject private var state: AppState
  @AppStorage("unic.theme-mode") private var theme = "auto"
  @AppStorage("unic.language") private var language = ""

  var body: some View {
    Group {
      switch state.stage {
      case .loading: ProgressView()
      case .main: MainShell()
      case .welcome: Welcome()
      case .migration: MigrationPage()
      case .unavailable:
        VStack(spacing: 20) {
          Text("Couldn’t open your history.")
          Button("Try again") { Task { await state.boot() } }
        }
      }
    }
    .environment(\.locale, language.isEmpty ? .current : Locale(identifier: language))
    .preferredColorScheme(theme == "light" ? .light : theme == "dark" ? .dark : nil)
  }
}
