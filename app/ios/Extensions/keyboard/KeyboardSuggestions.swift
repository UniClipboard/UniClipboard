import Foundation
import NaturalLanguage

extension KeyboardClipItem {
  // OTP snapshots store only the code in insertText. The preview contains the message.
  var message: String {
    if kind == .otp { return fullText ?? insertText ?? title }
    return insertText ?? fullText ?? title
  }
}

struct KeyboardSuggestion {
  let value: String
  let symbol: String
}

enum KeyboardSuggestions {
  // Card extraction runs on the visible row path. Reserve system detectors for the expanded panel.
  private static let fields = [
    (#"(?:取件码|提货码|取货码|pickup code)\s*(?:为|是|[:：])?\s*([A-Z0-9]{1,8}(?:-[A-Z0-9]{1,8}){0,3})(?![A-Z0-9-])"#, "number"),
    (#"(?:单号|订单号|tracking number)\s*(?:为|是|[:：])?\s*([A-Z0-9-]{6,40})(?![A-Z0-9-])"#, "shippingbox"),
    (#"((?:今天|明天|后天|周[一二三四五六日天])(?:上午|下午|晚上|中午)?\s*(?:[01]?\d|2[0-3])\s*(?:[:：][0-5]\d|点(?:半|\d{1,2}分)?))"#, "clock"),
    (#"(?:送达|送至|地点[:：]|在)([\p{Han}A-Za-z0-9]{2,14}(?:图书馆|博物馆|驿站|门店|酒店|公园|机场|车站|大厦))"#, "mappin"),
    (#"《([^《》\r\n]{1,60})》"#, "book"),
    (#"(https?://[^\s<>“”「」《》，。；！？、]+)"#, "link"),
    (#"([A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,})"#, "envelope"),
    (#"(?<!\d)(1[3-9]\d[ -]?\d{4}[ -]?\d{4})(?!\d)"#, "phone")
  ].compactMap { pattern, symbol in
    (try? NSRegularExpression(pattern: pattern, options: .caseInsensitive)).map { ($0, symbol) }
  }
  private static let detector = try? NSDataDetector(types:
    NSTextCheckingResult.CheckingType.link.rawValue |
    NSTextCheckingResult.CheckingType.phoneNumber.rawValue |
    NSTextCheckingResult.CheckingType.address.rawValue |
    NSTextCheckingResult.CheckingType.date.rawValue)

  static func extract(_ item: KeyboardClipItem, expanded: Bool) -> [KeyboardSuggestion] {
    guard item.kind != .image else { return [] }
    let limit = expanded ? 10 : 2
    let source = item.message
    let text = String(source.prefix(expanded ? 2000 : 320))
    let clipped = text.utf8.count < source.utf8.count
    var results: [KeyboardSuggestion] = []
    func add(_ value: String, _ symbol: String) {
      guard results.count < limit, !value.isEmpty, value.count <= 180,
            clipped || value != text.trimmingCharacters(in: .whitespacesAndNewlines),
            !results.contains(where: { $0.value == value }) else { return }
      results.append(.init(value: value, symbol: symbol))
    }
    if item.kind == .otp && !text.contains("取件码") {
      add(item.insertText ?? item.title, "number")
    }
    func full() -> Bool { results.count == limit }
    findFields(text, clipped: clipped, add: add, full: full)
    guard !full() else { return results }
    if item.kind == .otp && !results.contains(where: { $0.symbol == "number" }) {
      add(item.insertText ?? item.title, "number")
    }
    guard expanded else { return results }
    findDetails(text, clipped: clipped, add: add, full: full)
    guard !full() else { return results }
    findNames(text, clipped: clipped, add: add, full: full)
    return results
  }

  private static func findFields(
    _ text: String, clipped: Bool, add: @escaping (String, String) -> Void, full: @escaping () -> Bool
  ) {
    let range = NSRange(text.startIndex..., in: text)
    for (regex, symbol) in fields {
      regex.enumerateMatches(in: text, range: range) { match, _, stop in
        guard let match, let matchRange = Range(match.range(at: 1), in: text),
              !clipped || matchRange.upperBound != text.endIndex else { return }
        var value = String(text[matchRange])
        if symbol == "link" {
          while let last = value.last, ".,;!?".contains(last) { value.removeLast() }
          guard URL(string: value)?.host?.isEmpty == false else { return }
        }
        add(value, symbol)
        stop.pointee = ObjCBool(full())
      }
      if full() { return }
    }
  }

  private static func findDetails(
    _ text: String, clipped: Bool, add: @escaping (String, String) -> Void, full: @escaping () -> Bool
  ) {
    let range = NSRange(text.startIndex..., in: text)
    detector?.enumerateMatches(in: text, range: range) { match, _, stop in
      guard let match, let matchRange = Range(match.range, in: text),
            !clipped || matchRange.upperBound != text.endIndex else { return }
      let value = String(text[matchRange])
      switch match.resultType {
      case .link: add(value, "link")
      case .phoneNumber where value.filter(\.isNumber).count >= 7: add(value, "phone")
      case .address: add(value, "mappin")
      case .date: add(value, "clock")
      default: break
      }
      stop.pointee = ObjCBool(full())
    }
  }

  private static func findNames(
    _ text: String, clipped: Bool, add: @escaping (String, String) -> Void, full: @escaping () -> Bool
  ) {
    let tagger = NLTagger(tagSchemes: [.nameType])
    tagger.string = text
    tagger.enumerateTags(in: text.startIndex..<text.endIndex, unit: .word, scheme: .nameType,
                         options: [.omitWhitespace, .omitPunctuation, .joinNames]) { tag, matchRange in
      if !clipped || matchRange.upperBound != text.endIndex {
        switch tag {
        case .personalName: add(String(text[matchRange]), "person")
        case .placeName: add(String(text[matchRange]), "mappin")
        case .organizationName: add(String(text[matchRange]), "building.2")
        default: break
        }
      }
      return !full()
    }
  }
}
