import SwiftUI
import UnicCore

struct Clip: Decodable, Identifiable {
  let id, revision, kind: String
  struct Origin: Decodable { let deviceId: String? }
  struct Source: Decodable { let name: String? }
  struct Part: Decodable {
    let kind: String
    let mime: String?
    let size: Int64
    let available: Bool
  }
  let origin: Origin?
  let sourceApplication: Source?
  let parts: [Part]?
  let tags: [String]?
  let createdAtMs: Int64
  let lastSeenAtMs: Int64?
  let totalBytes: Int64
  var text = ""
  var title: String {
    if !text.isEmpty { return text }
    switch kind {
    case "image": return String(localized: "Image")
    case "file", "files": return String(localized: "Files")
    case "directory", "directory_reference": return String(localized: "Folder")
    default: return String(localized: "Text")
    }
  }
  private var plainTextBytes: Int64? {
    parts?.first { $0.kind == "representation" && $0.available && $0.mime == "text/plain" && $0.size > 0 }?.size
  }

  var canCopyPlain: Bool { canCopy && (plainTextBytes ?? .max) <= 2_097_152 }

  // ApplyHistory restores one representation. An image preview of a
  // file does not give the mobile binding permission to restore that file.
  var canCopy: Bool {
    guard let parts else { return false }
    switch kind {
    case "text", "html", "mixed":
      return (plainTextBytes ?? .max) <= 4_194_304
    case "image":
      guard let image = parts.first(where: { $0.mime?.hasPrefix("image/") == true }),
            image.kind == "representation", image.available, image.size > 0, let mime = image.mime else {
        return false
      }
      return mime == "image/png" || (parts.count == 1 && IOSClipboardFormats.images.contains(mime))
    default: return false
    }
  }

  var pinned: Bool { tags?.contains("pinned") == true }
  var date: Date { Date(timeIntervalSince1970: Double(lastSeenAtMs ?? createdAtMs) / 1000) }
  var icon: String {
    switch kind {
    case "image": return "photo"
    case "text", "html": return "text.alignleft"
    case "directory", "directory_reference": return "folder"
    default: return "doc"
    }
  }
  enum CodingKeys: String, CodingKey {
    case id, revision, kind, tags, createdAtMs, lastSeenAtMs, totalBytes, origin, sourceApplication, parts
  }
}

struct HistoryPage: Decodable {
  struct Hit: Decodable { let item: Clip }
  let items: [Clip]?
  let hits: [Hit]?
  let nextCursor: String?
  let historyRevision: String
}

struct HistoryKey: Equatable {
  let query: String
  let revision: Int
  let active: Bool
  let filter: SearchFilter
}

struct HistoryResults {
  let page: HistoryPage
  let clips: [Clip]
  let tags: [String]

  // Preserve the Engine order and cursor. Probe only single files on the
  // requested page, serially, and never change their storage or action kind.
  func matching(_ kind: String, host: EngineHost) async throws -> [Clip] {
    if kind == "all" { return clips }
    var matches = [Clip]()
    for clip in clips {
      try Task.checkCancellation()
      if clip.displayKind.rawValue == kind {
        matches.append(clip)
      } else if kind == "image", clip.displayKind == .file,
                try await HistoryPreview.matchesFile(clip, host: host) {
        matches.append(clip)
      }
    }
    return matches
  }
}

extension HistoryKey {
  func fetch(_ engine: MobileEngine, after: String?) throws -> HistoryResults {
    var payload: Fields = ["limit": 40]
    if let after { payload["cursor"] = after }
    let terms = query.split(whereSeparator: \.isWhitespace).map(String.init)
    var filter = self.filter.fields(keyword: !terms.isEmpty)
    let json: String
    if terms.isEmpty {
      payload["filter"] = filter
      let encoded = try request(payload)
      json = try callGoString { engine.listHistory(encoded, error: $0) }
    } else {
      filter["text_terms"] = terms
      payload["query"] = filter
      let encoded = try request(payload)
      json = try callGoString { engine.searchHistory(nil, reqJSON: encoded, error: $0) }
    }
    let page = try decode(HistoryPage.self, json)
    var clips = page.items ?? page.hits?.map(\.item) ?? []
    for index in clips.indices where ["text", "html", "mixed"].contains(clips[index].kind) {
      let raw = try? callGoString { engine.readHistoryTextPreview(clips[index].id, maxBytes: 768, error: $0) }
      if let raw { clips[index].text = (try? object(raw)["text"] as? String) ?? "" }
    }
    for index in clips.indices where [.file, .group].contains(clips[index].displayKind) {
      let raw = try? callGoString { engine.historyFileMetadata(clips[index].id, error: $0) }
      if let raw, let files = try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [Fields] {
        clips[index].text = files.first?["name"] as? String ?? ""
      }
    }
    let raw = try? callGoString { engine.listHistoryTags($0) }
    let labels = raw.flatMap { try? decode([String].self, $0) } ?? []
    return HistoryResults(page: page, clips: clips, tags: labels)
  }
}

extension Array where Element == Clip {
  struct DayGroup {
    let title: String
    var items: [Clip]
  }

  var groups: [DayGroup] {
    let calendar = Calendar.current
    let grouped = Dictionary(grouping: self) { item in
      item.pinned ? Date.distantFuture : calendar.startOfDay(for: item.date)
    }
    return grouped.keys.sorted(by: >).map { day in
      let title: String
      if day == .distantFuture {
        title = ux("history.tags.pin")
      } else if calendar.isDateInToday(day) {
        title = ux("history.filter.date.today")
      } else if calendar.isDateInYesterday(day) {
        title = ux("history.filter.date.yesterday")
      } else {
        title = day.formatted(date: .abbreviated, time: .omitted)
      }
      return DayGroup(title: title, items: grouped[day] ?? [])
    }
  }
}
