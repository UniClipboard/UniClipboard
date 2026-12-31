import Foundation
import UnicCore

private final class SecurityScopedFileStream: NSObject, MobileFileStreamProtocol, @unchecked Sendable {
  let url: URL
  let handle: FileHandle
  private let hasSecurityScope: Bool
  private var closed = false
  let lock = NSLock()

  init(url: URL) throws {
    self.url = url
    self.hasSecurityScope = url.startAccessingSecurityScopedResource()
    do {
      self.handle = try FileHandle(forReadingFrom: url)
    } catch {
      if self.hasSecurityScope {
        url.stopAccessingSecurityScopedResource()
      }
      throw error
    }
  }

  func readChunk(_ maxBytes: Int) throws -> Data {
    lock.lock()
    defer { lock.unlock() }
    if closed || maxBytes <= 0 {
      return Data()
    }
    return try handle.read(upToCount: maxBytes) ?? Data()
  }

  func close() throws {
    lock.lock()
    defer { lock.unlock() }
    if closed {
      return
    }
    closed = true
    try? handle.close()
    if hasSecurityScope {
      url.stopAccessingSecurityScopedResource()
    }
  }
}

final class SecurityScopedFileOpener: NSObject, MobileFileOpenerProtocol, @unchecked Sendable {
  let url: URL
  let fileSize: Int64
  private let fileVersion: String

  init(url: URL, fileSize: Int64, version: String) {
    self.url = url
    self.fileSize = fileSize
    self.fileVersion = version
  }

  func open() throws -> MobileFileStreamProtocol {
    return try SecurityScopedFileStream(url: url)
  }

  func size() -> Int64 {
    return fileSize
  }

  func version() -> String {
    return fileVersion
  }
}
