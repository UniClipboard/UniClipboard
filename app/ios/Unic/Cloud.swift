import AuthenticationServices
import CryptoKit
import Security
import SwiftUI

struct CloudAccount: Decodable, Equatable {
  let signedIn: Bool
  let reauthRequired: Bool?
  let email, account, cloudUrl: String?
  let signedInAtMs: Int64?
  var identity: String { email ?? account ?? "Unic Cloud" }
  var authenticated: Bool { signedIn && reauthRequired != true }
}

extension AppState {
  var officialRelay: Bool {
    let relay = (settings["sync"] as? Fields)?["relay"] as? Fields
    return (relay?["url"] as? String ?? "").isEmpty
  }

  @discardableResult
  func refreshCloud() async throws -> CloudAccount {
    let epoch = generation
    cloudRequest &+= 1
    let ticket = cloudRequest
    let result = try await host.readCloud { engine in
      try decode(CloudAccount.self, callGoString { engine.getCloudStatus($0) })
    }
    try Task.checkCancellation()
    guard active, epoch == generation, cloudRequest == ticket else { throw CancellationError() }
    if cloudAccount != result { cloudAccount = result }
    return result
  }

  func refreshQuota() async throws {
    let epoch = generation
    guard let expected = cloudAccount, expected.authenticated, officialRelay else { throw CancellationError() }
    let (current, quota) = try await host.readCloud { engine in
      // An authoritative rejection can revoke the session during the GET.
      let usage = Result { try RelayQuota(object(callGoString { engine.getCloudRelayUsage($0) })) }
      let current = try decode(CloudAccount.self, callGoString { engine.getCloudStatus($0) })
      return (current, usage)
    }
    try Task.checkCancellation()
    guard active, epoch == generation, cloudAccount == expected, officialRelay else { throw CancellationError() }
    guard current == expected else {
      cloudAccount = current
      throw CancellationError()
    }
    let value = try quota.get()
    if relayQuota != value { relayQuota = value }
  }
}

struct CloudPage: View {
  @EnvironmentObject private var state: AppState
  private var login = CloudLogin()
  @State private var account: CloudAccount?
  @State private var signOut = false
  private enum Request { case account, quota }
  @State private var request: Request?
  private var busy: Bool { request != nil }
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
            Button(label("cloudSignOut"), role: .destructive) { if ready() { signOut = true } }
              .accessibilityIdentifier("cloud-sign-out")
              .confirmationDialog(label("cloudSignOutConfirmTitle"), isPresented: $signOut, titleVisibility: .visible) {
                Button(label("cloudSignOut"), role: .destructive) {
                  run { try await state.host.signOutCloud() }
                }
              } message: { Text(label("cloudSignOutConfirmBody")) }
          }
          Section {
            DisclosureGroup(label("cloudDangerZone"), isExpanded: $expanded) {
              Text(label("cloudDangerZoneFooter")).font(.footnote).foregroundStyle(.secondary)
              Button(label("cloudDeleteAccount"), role: .destructive) { if ready() { confirmation = account } }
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
      if request == .account { ProgressView() }
      if failed { Button("Try again") { run {} } }
    }
    .navigationTitle(ux("settings.category.account")).disabled(request == .account)
    .onAppear { run {} }
    .onValueChange(of: state.cloudAccount) { account = $0 }
    .onDisappear { requestTask?.cancel(); requestTask = nil; request = nil; expanded = false }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("quota-fixture") { account = $0 ? PixelScenes.account : state.cloudAccount }
    .pixelCommand("quota-wait") { if $0 { _ = ready() } else { state.issue = nil } }
    .pixelCommand("quota-action") { request = $0 ? .quota : nil }
    .pixelCommand("account-confirm") { confirmation = $0 ? PixelScenes.account : nil }
#endif
    .sheet(isPresented: Binding(get: { confirmation != nil }, set: { if !$0 { confirmation = nil } })) {
      if let expected = confirmation {
        AccountDeletion(identity: expected.identity) {
          confirmation = nil
          run { try await state.host.deleteCloudAccount(expected) }
        }
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.page, "account-confirm"))
#endif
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
      Button { run(.quota) {} } label: {
        SettingsLabel(title: label(busy ? "relayQuotaRefreshing" : "relayQuotaRefresh"))
      }
#if UNIC_UI_GATE && targetEnvironment(simulator)
      .background(PixelAnchor(.action, "quota-action"))
#endif
      .buttonStyle(.plain).disabled(request == .quota).accessibilityIdentifier("relay-quota-refresh")
    } header: { Text(label("relayQuotaSection")) } footer: { Text(label("relayQuotaFooter")) }
  }

  private func loadQuota(for status: CloudAccount) async {
    do {
      try await state.refreshQuota()
      usageFailed = false
    } catch is CancellationError { return } catch {
      if !Task.isCancelled && state.cloudAccount == status { usageFailed = true }
    }
  }

  private func ready() -> Bool {
    if request == .quota { state.issue = ux("settingsIos.operationPending") }
    return !busy
  }

  private func run(_ scope: Request = .account, _ action: @escaping () async throws -> Void) {
    guard ready() else { return }
    request = scope
    failed = false
    requestTask = Task {
      defer { if !Task.isCancelled { request = nil } }
      let previous = account
      do {
        try await action()
        try Task.checkCancellation()
        let status = try await state.refreshCloud()
        try Task.checkCancellation()
        let previouslySignedIn = previous?.signedIn == true || previous?.reauthRequired == true
        if previous != status { usageFailed = false }
        account = status
        state.scheduleRefresh()
        if previouslySignedIn && !status.signedIn && status.reauthRequired != true { dismiss(); return }
        if status.authenticated && state.officialRelay {
          await loadQuota(for: status)
        }
      } catch is CancellationError { return } catch {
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
    }.onValueChange(of: phase) { if $0 != .active { dismiss() } }
  }
}
