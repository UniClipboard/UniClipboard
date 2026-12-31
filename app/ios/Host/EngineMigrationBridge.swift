import Foundation
import Security
import UnicCore

final class MigrationProgressBridge: NSObject, MobileMigrationProgressSinkProtocol, @unchecked Sendable {
  let callback: (String, Int, Int) -> Void

  init(_ callback: @escaping (String, Int, Int) -> Void) {
    self.callback = callback
  }

  func onProgress(_ stage: String?, processed: Int, total: Int) {
    callback(stage ?? "import", processed, total)
  }
}

final class KeychainSecretBridge: NSObject, MobileSecretProviderProtocol, @unchecked Sendable {
  func readSecret(_ service: String?, account: String?) throws -> Data {
    guard let service = service, let account = account else {
      throw NSError(
        domain: "app.uniclipboard.engine", code: -1,
        userInfo: [NSLocalizedDescriptionKey: "missing credential identifier"])
    }
    let query: [CFString: Any] = [
      kSecClass: kSecClassGenericPassword,
      kSecAttrService: service,
      kSecAttrAccount: account,
      kSecReturnData: true,
      kSecMatchLimit: kSecMatchLimitOne
    ]
    var result: AnyObject?
    let status = SecItemCopyMatching(query as CFDictionary, &result)
    if status == errSecSuccess, let data = result as? Data, !data.isEmpty {
      return data
    }
    throw NSError(
      domain: "app.uniclipboard.engine", code: Int(status),
      userInfo: [NSLocalizedDescriptionKey: "keychain credential unavailable"])
  }
}
