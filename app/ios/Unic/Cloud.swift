import AuthenticationServices
import CryptoKit
import Security
import SwiftUI

struct CloudAccount: Decodable, Equatable {
  let signedIn: Bool
  let reauthRequired: Bool?
  let email, account: String?
  var identity: String { email ?? account ?? "Unic Cloud" }
  var authenticated: Bool { signedIn && reauthRequired != true }
}

extension AppState {
  var officialRelay: Bool {
    let relay = (settings["sync"] as? Fields)?["relay"] as? Fields
    return (relay?["url"] as? String ?? "").isEmpty
  }

  func refreshCloud() async throws {
    let result = try await host.withEngine { engine in
      try decode(CloudAccount.self, callGoString { engine.getCloudStatus($0) })
    }
    try Task.checkCancellation()
    cloudAccount = result
  }

  func fetchQuota() async throws -> RelayQuota {
    try await host.withEngine { engine in
      try RelayQuota(object(callGoString { engine.getCloudRelayUsage($0) }))
    }
  }
}

struct CloudPage: View {
  @EnvironmentObject private var state: AppState
  private var login = CloudLogin()
  @State private var account: CloudAccount?
  @State private var signOut = false
  @State private var busy = false
  @State private var failed = false
  @State private var requestTask: Task<Void, Never>?

  @Environment(\.dismiss) private var dismiss
  @State private var expanded = false
  @State private var confirmation: CloudAccount?
  @State private var usageFailed = false
  private func label(_ key: String) -> String { ux("settings.live." + key) }
  private var identity: String { account?.identity ?? "Unic Cloud" }

  var body: some View {
    Form {
      if let account {
        if account.signedIn || account.reauthRequired == true {
          Section {
            LabeledContent(label("cloudAccountEmail"), value: identity).privacySensitive()
              .accessibilityIdentifier("cloud-account-email")
            LabeledContent(
              label("cloudAccountStatus"),
              value: label(account.reauthRequired == true ? "cloudReauthRequired" : "cloudSignedIn")
            )
              .accessibilityIdentifier("cloud-account-status")
            LabeledContent(label("cloudAccountDevice"), value: state.name).accessibilityIdentifier(
              "cloud-account-device")
            if account.reauthRequired == true {
              Button(label("cloudReauthAction")) { run { try await login.signIn() } }
                .accessibilityIdentifier("cloud-reauth")
            }
          }
          if account.authenticated && state.officialRelay { quota }
          Section {
            Button(label("cloudSignOut"), role: .destructive) { signOut = true }
              .accessibilityIdentifier("cloud-sign-out")
              .confirmationDialog(label("cloudSignOutConfirmTitle"), isPresented: $signOut, titleVisibility: .visible) {
                Button(label("cloudSignOut"), role: .destructive) {
                  run { _ = try await state.host.withEngine { engine in try callGoString { engine.logoutCloud($0) } } }
                }
              } message: { Text(label("cloudSignOutConfirmBody")) }
          }
          Section {
            DisclosureGroup(label("cloudDangerZone"), isExpanded: $expanded) {
              Text(label("cloudDangerZoneFooter")).font(.footnote).foregroundStyle(.secondary)
              Button(label("cloudDeleteAccount"), role: .destructive) { confirmation = account }
                .accessibilityIdentifier("cloud-delete-account")
                .disabled(!account.signedIn || account.reauthRequired == true || account.account?.isEmpty != false)
            }
          }
        } else {
          Button(label("cloudSignIn")) { run { try await login.signIn() } }
            .accessibilityIdentifier("cloud-sign-in")
          Text(label("cloudSignInDesc")).font(.footnote).foregroundStyle(.secondary)
        }
      }
      if busy { ProgressView() }
      if failed { Button("Try again") { run {} } }
    }
    .navigationTitle(ux("settings.category.account")).disabled(busy)
    .onAppear { run {} }
    .onDisappear { requestTask?.cancel(); requestTask = nil; expanded = false }
    .sheet(isPresented: Binding(get: { confirmation != nil }, set: { if !$0 { confirmation = nil } })) {
      if let expected = confirmation {
        AccountDeletion(identity: expected.identity) {
          confirmation = nil
          run {
            try await state.host.withEngine { engine in
              let current = try decode(CloudAccount.self, callGoString { engine.getCloudStatus($0) })
              guard current.signedIn, current.reauthRequired != true, current.account != nil,
                current.account == expected.account, current.email == expected.email
              else { throw NativeFailure.malformed }
              _ = try callGoString { engine.deleteCloudAccount($0) }
            }
          }
        }
      }
    }
  }

  private var quota: some View {
    Section {
      if let usage = state.relayQuota {
        QuotaMeter(quota: usage, cached: usageFailed)
      } else {
        Text(label(usageFailed ? "relayQuotaFetchError" : "relayQuotaLoading"))
          .font(.footnote).foregroundStyle(usageFailed ? Color.orange : .secondary)
      }
      Button { run {} } label: {
        SettingsLabel(title: label(busy ? "relayQuotaRefreshing" : "relayQuotaRefresh"))
      }.buttonStyle(.plain).accessibilityIdentifier("relay-quota-refresh")
    } header: { Text(label("relayQuotaSection")) } footer: { Text(label("relayQuotaFooter")) }
  }

  private func run(_ action: @escaping () async throws -> Void) {
    guard !busy else { return }
    busy = true
    failed = false
    requestTask = Task {
      defer { busy = false }
      do {
        try await action()
        try Task.checkCancellation()
        let status = try await state.host.withEngine { engine in
          try decode(CloudAccount.self, callGoString { engine.getCloudStatus($0) })
        }
        try Task.checkCancellation()
        let previouslySignedIn = account?.signedIn == true || account?.reauthRequired == true
        if account != status { usageFailed = false }
        account = status
        state.cloudAccount = status
        state.scheduleRefresh()
        if previouslySignedIn && !status.signedIn && status.reauthRequired != true { dismiss(); return }
        if status.authenticated && state.officialRelay {
          let data = try? await state.fetchQuota()
          try Task.checkCancellation()
          usageFailed = data == nil
          if let data, state.cloudAccount == status { state.relayQuota = data }
        }
      } catch {
        if !Task.isCancelled { failed = true }
      }
    }
  }
}

@MainActor
struct CloudLogin: DynamicProperty {
  @EnvironmentObject private var state: AppState
  @Environment(\.webAuthenticationSession) private var browser
  @State private var task: Task<Void, Never>?
  var busy: Bool { task != nil }

  func start(enableRelay: Bool = false) {
    guard !busy else { return }
    task = Task {
      defer { task = nil }
      do {
        try await signIn(enableRelay: enableRelay)
        try Task.checkCancellation()
        try await state.refreshCloud()
        state.scheduleRefresh()
      } catch { state.report(error) }
    }
  }

  func cancel() { task?.cancel() }

  func signIn(enableRelay: Bool = false) async throws {
    let scheme = Bundle.main.bundleIdentifier == "app.uniclipboard.UniClipboard.dev"
      ? "uniclipboard-ui-shell" : "uniclipboard"
    let redirect = scheme + "://auth/callback"
    let verifier = try Self.randomValue()
    let nonce = try Self.randomValue()
    let challenge = Self.base64url(Data(SHA256.hash(data: Data(verifier.utf8))))
    let device = String(state.name.prefix(120))
    var url = URLComponents(string: "https://cloud.uniclipboard.app/cli/authorize")!
    url.queryItems = [
      URLQueryItem(name: "redirect_uri", value: redirect),
      URLQueryItem(name: "state", value: nonce),
      URLQueryItem(name: "code_challenge", value: challenge),
      URLQueryItem(name: "code_challenge_method", value: "S256"),
      URLQueryItem(name: "device_name", value: device)
    ]
    guard let start = url.url else { throw NativeFailure.malformed }
    let deadline = ContinuousClock.now.advanced(by: .seconds(300))
    let callback: URL
    do {
      callback = try await browser.authenticate(using: start, callbackURLScheme: scheme)
    } catch ASWebAuthenticationSessionError.canceledLogin { return }
    try Task.checkCancellation()
    guard ContinuousClock.now < deadline,
          let response = URLComponents(url: callback, resolvingAgainstBaseURL: false),
          response.scheme == scheme, response.host == "auth", response.path == "/callback",
          response.user == nil, response.password == nil, response.port == nil,
          let items = response.queryItems, !items.contains(where: { $0.name == "error" }),
          items.filter({ $0.name == "state" }).map(\.value) == [nonce],
          items.filter({ $0.name == "code" }).count == 1,
          let code = items.first(where: { $0.name == "code" })?.value, !code.isEmpty
    else { throw NativeFailure.malformed }
    let data = try request(["code": code, "code_verifier": verifier, "redirect_uri": redirect,
                            "device_name": device, "auto_enable_relay": enableRelay])
    try await state.host.completeLogin(data)
  }

  private static func randomValue() throws -> String {
    var bytes = [UInt8](repeating: 0, count: 32)
    guard SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes) == errSecSuccess
    else { throw NativeFailure.malformed }
    return base64url(Data(bytes))
  }

  private static func base64url(_ data: Data) -> String {
    data.base64EncodedString().replacingOccurrences(of: "+", with: "-")
      .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
  }
}

private struct AccountDeletion: View {
  let identity: String
  let confirmed: () -> Void
  @Environment(\.dismiss) private var dismiss
  @Environment(\.scenePhase) private var phase
  @State private var final = false

  var body: some View {
    let key = final ? "settings.live.cloudDeleteConfirm2" : "settings.live.cloudDeleteConfirm1"
    NavigationStack {
      Form {
        Text(ux(key + "Body", ["email": identity])).privacySensitive()
        if final {
          Button(ux(key + "Action"), role: .destructive, action: confirmed)
        } else {
          Button(ux(key + "Action")) { final = true }
        }
      }.navigationTitle(ux(key + "Title")).navigationBarTitleDisplayMode(.inline)
        .toolbar { Button("Cancel") { dismiss() } }
    }.onChange(of: phase) { if $0 != .active { dismiss() } }
  }
}
