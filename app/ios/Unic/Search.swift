import SwiftUI

struct SearchFilter: Equatable {
  var kind = "all"
  var date = "all"
  var source = "all"
  var tag = ""
  var empty: Bool { self == SearchFilter() }

  func fields(keyword: Bool) -> Fields {
    var filter: Fields = [:]
    if !tag.isEmpty { filter["tags"] = [tag] }
    addDate(to: &filter)
    let types = keyword ? "types" : "kinds"
    switch kind {
    case "image": filter[types] = ["image", "files"]
    case "url", "text": filter[types] = keyword ? ["text", "richtext"] : ["text"]
    case "file", "group": filter[types] = ["files", "directory", "directory_reference"]
    default: break
    }
    if source != "all" {
      if keyword {
        let remote = [["kind": "remote_device"], ["kind": "external"]]
        filter["sources"] = source == "local" ? [["kind": "local"], ["kind": "migration"]] : remote
      } else {
        filter["origin_kinds"] =
          source == "local" ? ["local_system", "explicit", "action", "migration"] : ["remote_device", "external"]
      }
    }
    return filter
  }

  private func addDate(to filter: inout Fields) {
    let calendar = Calendar.current
    let today = calendar.startOfDay(for: Date())
    func midnight(_ days: Int) -> Int64 {
      Int64((calendar.date(byAdding: .day, value: days, to: today) ?? today).timeIntervalSince1970 * 1000)
    }
    switch date {
    case "today": filter["created_from_ms"] = midnight(0); filter["created_before_ms"] = midnight(1)
    case "yesterday": filter["created_from_ms"] = midnight(-1); filter["created_before_ms"] = midnight(0)
    case "pastWeek": filter["created_from_ms"] = midnight(-6)
    default: break
    }
  }
}

enum HistoryKind: String, CaseIterable {
  case text, url, image, file, group
  var title: String { ux("history.kind." + rawValue) }
  var icon: String {
    switch self {
    case .text: return "type"
    case .url: return "link"
    case .image: return "image"
    case .file: return "file"
    case .group: return "layers"
    }
  }
  var tint: Color {
    switch self {
    case .text: return .blue
    case .url: return .cyan
    case .image: return .green
    case .file: return .orange
    case .group: return .purple
    }
  }
}

struct SearchDock: View {
  @Binding var query: String
  var focus: FocusState<Bool>.Binding
  let close: () -> Void
  var body: some View {
    HStack(spacing: 16) {
      HStack(spacing: 12) {
        Glyph("search", 25)
        TextField(ux("home.topBar.searchPlaceholder"), text: $query)
          .font(.title3).focused(focus).autocorrectionDisabled()
          .textInputAutocapitalization(.never).submitLabel(.search)
          .accessibilityIdentifier("history-search-input")
        if !query.isEmpty {
          Button {
            query = ""
          } label: {
            Glyph("circle-x", 20).foregroundStyle(.secondary).controlTarget()
          }
            .accessibilityIdentifier("history-search-clear").accessibilityLabel(ux("home.a11y.clearSearch"))
        }
      }.padding(.leading, 18).padding(.trailing, 10).frame(minHeight: 56).floatingGlass()
      Button(action: close) { Glyph("x", 24).frame(width: 56, height: 56).contentShape(Circle()) }
        .accessibilityIdentifier("history-search-close").accessibilityLabel("Cancel").floatingGlass()
    }.buttonStyle(.plain).padding(.leading, 20).padding(.trailing, 16).padding(.bottom, 30)

  }
}

struct Suggestions: View {
  @Environment(\.dynamicTypeSize) private var typeSize
  @Binding var filter: SearchFilter
  var body: some View {
    VStack(alignment: .leading, spacing: 22) {
      Text(ux("home.search.suggestions")).font(.title2.bold()).frame(minHeight: 28).padding(
        .horizontal, 4)
      section("kind") {
        let count = typeSize.isAccessibilitySize ? 2 : 3
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: count), spacing: 8) {
          ForEach(HistoryKind.allCases, id: \.rawValue) { kind in
            Button { filter.kind = kind.rawValue } label: {
              VStack(spacing: 5) {
                Glyph(kind.icon, 22).foregroundStyle(kind.tint)
                Text(kind.title).font(.footnote.weight(.semibold))
              }.frame(maxWidth: .infinity, minHeight: 64).background(Color.card, in: RoundedRectangle(cornerRadius: 16))
            }.accessibilityIdentifier("history-shortcut-kind-" + kind.rawValue)
          }
        }
      }
      section("date") { chips("date", ["today", "yesterday", "pastWeek"], $filter.date) }
      section("source") { chips("source", ["local", "remote"], $filter.source) }
    }.buttonStyle(.plain).padding(.horizontal, 16)
  }

  private func section<Items: View>(_ name: String, @ViewBuilder items: () -> Items) -> some View {
    VStack(alignment: .leading, spacing: 10) {
      Text(ux("history.filter.chip." + name)).font(.footnote.weight(.semibold))
        .foregroundStyle(.secondary).padding(.horizontal, 4)
      items()
    }
  }

  private func chips(_ key: String, _ values: [String], _ selection: Binding<String>) -> some View {
    ScrollView(.horizontal) {
      HStack(spacing: 8) {
        ForEach(values, id: \.self) { value in
          Button { selection.wrappedValue = value } label: {
            HStack(spacing: 6) {
              if key == "source" { Glyph(value == "local" ? "smartphone" : "laptop", 17).foregroundStyle(.secondary) }
              Text(ux("history.filter." + key + "." + value)).font(.subheadline.weight(.medium))
            }.padding(.horizontal, 14).frame(minHeight: 36).background(Color.card, in: Capsule()).controlTarget()
          }.accessibilityIdentifier("history-shortcut-" + key + "-" + value)
        }
      }
    }.scrollIndicators(.hidden, axes: .horizontal)
  }
}

struct Filters: View {
  @Binding var filter: SearchFilter
  let tags: [String]
  let count: Int?
  var body: some View {
    VStack(spacing: 0) {
      ScrollView(.horizontal) {
        HStack(spacing: 8) {
          menu("kind", values: HistoryKind.allCases.map(\.rawValue), value: $filter.kind)
          menu("date", values: ["today", "yesterday", "pastWeek"], value: $filter.date)
          menu("source", values: ["local", "remote"], value: $filter.source)
          if !tags.isEmpty { menu("tag", values: tags, value: $filter.tag) }
        }.padding(.horizontal, 16)
      }.scrollIndicators(.hidden, axes: .horizontal).fixedSize(horizontal: false, vertical: true).frame(minHeight: 44)
      HStack {
        if let count {
          Text(ux("home.search.resultCount", ["count": "\(count)"])).foregroundStyle(.secondary)
            .accessibilityIdentifier("history-search-result-count")
        }
        Spacer()
        if !filter.empty {
          Button(ux("home.search.clear")) { filter = SearchFilter() }.accessibilityIdentifier("history-filter-clear")
        }
      }.font(.footnote).padding(.horizontal, 20).frame(minHeight: 32)
    }.background(Color.page)
  }

  private func menu(_ key: String, values: [String], value: Binding<String>) -> some View {
    let off = key == "tag" ? "" : "all"
    let active = value.wrappedValue != off
    let label = key == "tag" ? ux("history.tags.filter") : ux("history.filter.chip." + key)
    func name(_ item: String) -> String {
      if key == "tag" { return item }
      return ux((key == "kind" ? "history.kind." : "history.filter." + key + ".") + item)
    }
    return Menu {
      Picker(label, selection: value) {
        Text(ux(key == "tag" ? "history.tags.all" : "history.filter.chip.all")).tag(off)
        ForEach(values, id: \.self) { item in Text(name(item)).tag(item) }
      }
    } label: {
      HStack(spacing: 6) {
        Text(active ? name(value.wrappedValue) : label)
        Image(systemName: "chevron.down").font(.caption2)
      }.font(.subheadline.weight(.medium)).padding(.horizontal, 14).frame(minHeight: 36)
        .foregroundStyle(active ? Color(uiColor: .systemBackground) : .primary)
        .background(active ? Color.ink : Color.card, in: Capsule()).controlTarget()
    }.accessibilityIdentifier("history-filter-" + key)
  }
}
