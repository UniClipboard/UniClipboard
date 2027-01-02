import Foundation
import ImageIO
import UIKit
import UnicCore

/// Both the foreground app and the keyboard publish the same bounded snapshot.
struct KeyboardSnapshotBuilder {
  private static let maxImages = 20
  private static let maxImageBytes: Int64 = 4 * 1024 * 1024
  private static let thumbnailMaxPixel = 260
  private static let maxFullTextChars = 8_000
  private static let maxTitleChars = 320

  let engine: MobileEngine
  let thumbsDir: URL
  let imgsDir: URL
  let selfDeviceName: String
  let deviceNames: [String: String]
  let nowMs: Int64
  private let fileManager = FileManager.default
  private(set) var keepThumbs = Set<String>()
  private(set) var keepImages = Set<String>()
  private(set) var items: [KeyboardSnapshotItem] = []
  private var imageCount = 0

  init(engine: MobileEngine, thumbs: URL, images: URL, names: KeyboardDeviceNames) {
    self.engine = engine
    self.thumbsDir = thumbs
    self.imgsDir = images
    self.selfDeviceName = names.local
    self.deviceNames = names.peers
    self.nowMs = Int64(Date().timeIntervalSince1970 * 1000)
  }

  private struct Row {
    let id: String
    let revision: String
    let deviceName: String
    let lastSeenAtMs: Int64
    let pinned: Bool
  }

  mutating func append(_ raw: [String: Any]) {
    guard let id = raw["id"] as? String,
          let kind = raw["kind"] as? String else { return }

    // Skip expired items.
    if let expiresAt = (raw["expires_at_ms"] as? NSNumber)?.int64Value, expiresAt > 0, expiresAt < nowMs {
      return
    }

    let revision = String(describing: raw["revision"] ?? "1")
    let lastSeenAtMs = (raw["last_seen_at_ms"] as? NSNumber)?.int64Value
      ?? (raw["created_at_ms"] as? NSNumber)?.int64Value ?? nowMs
    let tags = (raw["tags"] as? [String]) ?? []
    let pinned = tags.contains("pinned")
    let deviceName = resolveDeviceName(raw: raw, deviceNames: deviceNames, selfDeviceName: selfDeviceName)
    let row = Row(id: id, revision: revision, deviceName: deviceName, lastSeenAtMs: lastSeenAtMs, pinned: pinned)
    if kind == "image" || kind == "files" {
      appendImage(row)
    } else {
      let parts = raw["parts"] as? [[String: Any]]
      let plain = parts?.first { $0["mime"] as? String == "text/plain" }
      let size = (plain?["size"] as? NSNumber)?.intValue
      autoreleasepool { appendText(row, limit: KeyboardTextPolicy.readLimit(textBytes: size)) }
    }
  }

  private mutating func appendImage(_ row: Row) {
    let id = row.id
    guard imageCount < Self.maxImages else { return }
    var expErr: NSError?
    let expJSON = engine.exportHistoryImagePreview(id, error: &expErr)
    guard expErr == nil,
          let expData = expJSON.data(using: .utf8),
          let expObj = try? JSONSerialization.jsonObject(with: expData) as? [String: Any],
          let srcPath = expObj["path"] as? String else { return }

    let srcURL = URL(fileURLWithPath: srcPath)
    let partObj = expObj["part"] as? [String: Any]
    let mime = (partObj?["mime"] as? String) ?? "image/png"
    let rawName = (partObj?["name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
    let safeID = safeFileStem(id)
    let ext = imageExtension(for: mime, fallbackName: rawName)
    let displayName = rawName ?? "图片.\(ext)"

    let thumbName = "\(safeID).jpg"
    let thumbDest = thumbsDir.appendingPathComponent(thumbName)
    let dims = generateThumbnailIfNeeded(from: srcURL, to: thumbDest, maxPixel: Self.thumbnailMaxPixel)
    guard fileManager.fileExists(atPath: thumbDest.path) else { return }
    keepThumbs.insert(thumbName)

    let copiedImageName = copyImage(srcURL, name: "\(safeID).\(ext)")
    let formatLabel = ext.uppercased()
    let metaText: String
    if let dims {
      metaText = "\(dims.width) × \(dims.height) · \(formatLabel)"
    } else {
      metaText = formatLabel
    }

    items.append(KeyboardSnapshotItem(
      id: id,
      revision: row.revision,
      kind: "image",
      title: displayName,
      insertText: nil,
      fullText: nil,
      subtitle: nil,
      domain: nil,
      imageMeta: metaText,
      thumbnailFile: thumbName,
      imageFile: copiedImageName,
      deviceName: row.deviceName,
      createdAtMs: row.lastSeenAtMs,
      pinned: row.pinned
    ))
    imageCount += 1
  }

  private mutating func copyImage(_ srcURL: URL, name imgName: String) -> String? {
    let imgDest = imgsDir.appendingPathComponent(imgName)
    var copiedImageName: String?
    if let sizeVal = (try? srcURL.resourceValues(forKeys: [.fileSizeKey]))?.fileSize,
       Int64(sizeVal) <= Self.maxImageBytes {
      if !fileManager.fileExists(atPath: imgDest.path) {
        try? fileManager.copyItem(at: srcURL, to: imgDest)
        try? fileManager.setAttributes(
          [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: imgDest.path)
      }
      if fileManager.fileExists(atPath: imgDest.path) {
        copiedImageName = imgName
        keepImages.insert(imgName)
      }
    }
    return copiedImageName
  }

  // Reuse the media directory so both publishers prune text with the same snapshot.
  private mutating func cacheText(_ text: String) -> String? {
    let body = Data(text.utf8)
    let name = KeyboardTextPolicy.filename(body)
    let url = imgsDir.appendingPathComponent(name)
    if !fileManager.fileExists(atPath: url.path) {
      do { try writeKeyboardFile(data: body, to: url) } catch { return nil }
    }
    keepImages.insert(name)
    return name
  }

  private mutating func appendText(_ row: Row, limit: Int) {
    let id = row.id
    // Text / HTML / Mixed with text representation
    var textErr: NSError?
    let prevJSON = engine.readHistoryTextPreview(id, maxBytes: limit, error: &textErr)
    guard textErr == nil,
          let prevData = prevJSON.data(using: .utf8),
          let prevObj = try? JSONSerialization.jsonObject(with: prevData) as? [String: Any],
          let body = prevObj["text"] as? String,
          let truncated = prevObj["truncated"] as? Bool else { return }

    let external = body.utf8.count > KeyboardTextPolicy.inlineLimit
    let rawText = KeyboardTextPolicy.preview(body)
    let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return }
    // Never expose pairing tickets or secrets in the keyboard snapshot.
    if trimmed.hasPrefix("unic-pair:") { return }

    let classified = classifyText(rawText: rawText, trimmed: trimmed)
    items.append(KeyboardSnapshotItem(
      id: id,
      revision: row.revision,
      kind: classified.kind,
      title: classified.title,
      insertText: classified.insertText,
      fullText: classified.kind == "otp" ? rawText : String(rawText.prefix(Self.maxFullTextChars)),
      textFile: external && !truncated ? cacheText(body) : nil,
      truncated: external || truncated,
      subtitle: classified.subtitle,
      domain: classified.domain,
      imageMeta: nil,
      thumbnailFile: nil,
      imageFile: nil,
      deviceName: row.deviceName,
      createdAtMs: row.lastSeenAtMs,
      pinned: row.pinned
    ))
  }
}

extension KeyboardSnapshotBuilder {
  private struct ClassifiedText {
    let kind: String
    let title: String
    let insertText: String
    let subtitle: String?
    let domain: String?
  }

  private func classifyText(rawText: String, trimmed: String) -> ClassifiedText {
    // 1. High-precision OTP detection
    if let otp = extractOTP(from: trimmed) {
      let hint: String
      if trimmed == otp.code || trimmed.replacingOccurrences(of: " ", with: "") == otp.code {
        hint = "验证码 · 点按填入"
      } else {
        hint = otp.hint
      }
      return ClassifiedText(
        kind: "otp",
        title: otp.code,
        insertText: otp.code,
        subtitle: hint,
        domain: nil
      )
    }

    // 2. Single-line HTTP(S) URL detection
    if !trimmed.contains("\n"),
       trimmed.hasPrefix("http://") || trimmed.hasPrefix("https://"),
       let url = URL(string: trimmed),
       let host = url.host, !host.isEmpty {
      let cleanDomain = host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
      let pathSummary = url.path.isEmpty || url.path == "/" ? cleanDomain : "\(cleanDomain)\(url.path)"
      return ClassifiedText(
        kind: "url",
        title: String(pathSummary.prefix(Self.maxTitleChars)),
        insertText: trimmed,
        subtitle: trimmed,
        domain: cleanDomain
      )
    }

    // 3. Plain text
    let compactTitle = trimmed
      .replacingOccurrences(of: "\r\n", with: "\n")
      .prefix(Self.maxTitleChars)
    return ClassifiedText(
      kind: "text",
      title: String(compactTitle),
      insertText: rawText,
      subtitle: nil,
      domain: nil
    )
  }

  private func extractOTP(from trimmed: String) -> (code: String, hint: String)? {
    guard trimmed.count <= 240 else { return nil }

    // Pure 6-digit code (or 3+3 spaced/hyphenated)
    let stripped = trimmed.replacingOccurrences(of: " ", with: "").replacingOccurrences(of: "-", with: "")
    if stripped.count == 6, stripped.allSatisfy({ $0.isASCII && $0.isNumber }), trimmed.count <= 7 {
      return (stripped, "6 位验证码")
    }

    // Contextual OTP message with explicit keywords
    let lower = trimmed.lowercased()
    let keywords = [
      "验证码", "认证码", "校验码", "动态码", "安全码", "取件码", "确认码",
      "verification code", "security code", "passcode", "one-time",
      "otp", "2fa", "auth code", "login code", "sign-in code", "signin code"
    ]
    guard keywords.contains(where: { lower.contains($0) }) else { return nil }
    guard let code = verificationCode(in: trimmed) else { return nil }
    // Extract optional bracketed sender e.g. 【GitHub】 or [Apple]
    var senderPrefix = ""
    if let open = trimmed.firstIndex(of: "【"), let close = trimmed.firstIndex(of: "】"), open < close {
      let inner = trimmed[trimmed.index(after: open)..<close]
      if !inner.isEmpty && inner.count <= 24 {
        senderPrefix = "\(inner) "
      }
    }
    return (code, "\(senderPrefix)验证码 · 自动提取")
  }

  private func verificationCode(in trimmed: String) -> String? {
    let pattern = "(?<![0-9A-Za-z])([0-9]{4,8})(?![0-9A-Za-z])"
    guard let regex = try? NSRegularExpression(pattern: pattern) else { return nil }
    let range = NSRange(trimmed.startIndex..., in: trimmed)
    let matches = regex.matches(in: trimmed, range: range)
    // Pick the first 6-digit match if available, otherwise first 4-8 digit match.
    var chosen: String?
    for match in matches {
      guard let matchRange = Range(match.range(at: 1), in: trimmed) else { continue }
      let candidate = String(trimmed[matchRange])
      if candidate.count == 6 {
        chosen = candidate
        break
      }
      if chosen == nil {
        chosen = candidate
      }
    }
    return chosen
  }

  private func resolveDeviceName(raw: [String: Any], deviceNames: [String: String], selfDeviceName: String) -> String {
    if let origin = raw["origin"] as? [String: Any],
       let originKind = origin["kind"] as? String {
      if originKind == "remote_device", let devID = origin["device_id"] as? String {
        return deviceNames[devID] ?? String(devID.prefix(8))
      }
      if originKind == "external" {
        return "外部渠道"
      }
      if originKind == "migration" {
        return "v1 迁移"
      }
    }
    if let srcApp = raw["source_application"] as? [String: Any],
       let appName = srcApp["name"] as? String, !appName.isEmpty {
      return appName
    }
    return selfDeviceName
  }

  private func safeFileStem(_ id: String) -> String {
    let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_"))
    let cleaned = id.unicodeScalars.map { allowed.contains($0) ? Character($0) : "_" }
    return String(cleaned.prefix(80))
  }

  private func imageExtension(for mime: String, fallbackName: String?) -> String {
    switch mime.lowercased() {
    case "image/jpeg", "image/jpg": return "jpg"
    case "image/heic": return "heic"
    case "image/heif": return "heif"
    case "image/tiff": return "tiff"
    case "image/webp": return "webp"
    case "image/gif": return "gif"
    case "image/png": return "png"
    default:
      if let name = fallbackName {
        let ext = URL(fileURLWithPath: name).pathExtension.lowercased()
        if !ext.isEmpty && ext.count <= 5 { return ext }
      }
      return "png"
    }
  }

  private func generateThumbnailIfNeeded(from srcURL: URL, to destURL: URL, maxPixel: Int) -> (
    width: Int, height: Int
  )? {
    guard let source = CGImageSourceCreateWithURL(srcURL as CFURL, nil) else { return nil }
    var dims: (width: Int, height: Int)?
    if let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
       let pixelWidth = props[kCGImagePropertyPixelWidth] as? Int,
       let pixelHeight = props[kCGImagePropertyPixelHeight] as? Int,
       pixelWidth > 0, pixelHeight > 0 {
      dims = (pixelWidth, pixelHeight)
    }

    if !fileManager.fileExists(atPath: destURL.path) {
      let options: [CFString: Any] = [
        kCGImageSourceCreateThumbnailFromImageAlways: true,
        kCGImageSourceCreateThumbnailWithTransform: true,
        kCGImageSourceThumbnailMaxPixelSize: maxPixel,
        kCGImageSourceShouldCacheImmediately: true
      ]
      if let cgThumb = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) {
        let uiImg = UIImage(cgImage: cgThumb)
        if let jpeg = uiImg.jpegData(compressionQuality: 0.78) {
          try? writeKeyboardFile(data: jpeg, to: destURL)
        }
      }
    }
    return dims
  }
}

struct KeyboardDeviceNames {
  var local = "iPhone"
  var peers: [String: String] = [:]

  mutating func refresh(_ engine: MobileEngine) {
    var stateErr: NSError?
    let stateJSON = engine.getState(&stateErr)
    if stateErr == nil,
       let data = stateJSON.data(using: .utf8),
       let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
      if let selfObj = obj["self"] as? [String: Any],
         let name = selfObj["name"] as? String, !name.isEmpty {
        local = name
      }
      if let devices = obj["devices"] as? [[String: Any]] {
        for device in devices {
          if let id = device["id"] as? String {
            let name = (device["name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
              ?? (device["reported_name"] as? String).flatMap { $0.isEmpty ? nil : $0 }
              ?? String(id.prefix(8))
            peers[id] = name
          }
        }
      }
    }
  }
}
