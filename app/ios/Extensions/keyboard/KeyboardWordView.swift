import NaturalLanguage
import UIKit

/// Draw rounded token backgrounds without adding a view per word.
private final class WordLayoutManager: NSLayoutManager {
  override func fillBackgroundRectArray(_ rectArray: UnsafePointer<CGRect>, count rectCount: Int,
                                        forCharacterRange charRange: NSRange, color: UIColor) {
    color.setFill()
    for rect in UnsafeBufferPointer(start: rectArray, count: rectCount) {
      // TextKit includes line spacing in the background except on the last line.
      let chip = CGRect(x: rect.minX, y: rect.minY - 4, width: rect.width, height: 27)
      UIBezierPath(roundedRect: chip, cornerRadius: 8).fill()
    }
  }
}

/// Keep selection in source UTF-16 offsets. The spaces between chips are presentation only.
@MainActor
final class KeyboardWordView: UITextView {
  private struct Token {
    let source: NSRange
    let display: NSRange
  }

  // Materialize only the tokens requested by assistive technology.
  private final class AccessibleToken: UIAccessibilityElement {
    let index: Int
    weak var owner: KeyboardWordView?

    init(owner: KeyboardWordView, index: Int) {
      self.index = index
      self.owner = owner
      super.init(accessibilityContainer: owner)
    }

    override func accessibilityActivate() -> Bool {
      guard let owner, owner.elements[index] === self else { return false }
      owner.toggleToken(index)
      return true
    }

    override func accessibilityElementDidBecomeFocused() {
      guard let owner, owner.elements[index] === self else { return }
      owner.scrollRangeToVisible(owner.tokens[index].display)
    }
  }

  private var elements: [Int: AccessibleToken] = [:]
  private let storage = NSTextStorage()
  private let source: String
  // Paginate large snapshots so character mode never materializes 64 KiB of attributed chips.
  private let pages: [Range<String.Index>]
  private(set) var page = 0
  var pageCount: Int { pages.count }
  private lazy var paint = UIPanGestureRecognizer(target: self, action: #selector(pick))
  private var tokens: [Token] = []
  private var selection = IndexSet()
  private var excluded = IndexSet()
  private var lastIndex: Int?
  private var adding = true
  var onChange: (() -> Void)?
  var hasSelection: Bool { !selection.isEmpty }
  var allSelected: Bool { selection.count == source.utf16.count }

  init(_ source: String) {
    self.source = source
    var chunks: [Range<String.Index>] = []
    var start = source.startIndex
    repeat {
      let end = source.index(start, offsetBy: 1000, limitedBy: source.endIndex) ?? source.endIndex
      chunks.append(start..<end)
      start = end
    } while start < source.endIndex
    pages = chunks
    let layout = WordLayoutManager()
    let container = NSTextContainer(size: CGSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
    container.widthTracksTextView = true
    container.lineFragmentPadding = 0
    layout.addTextContainer(container)
    storage.addLayoutManager(layout)
    super.init(frame: .zero, textContainer: container)
    isAccessibilityElement = false
    isEditable = false
    isSelectable = false
    backgroundColor = .clear
    alwaysBounceVertical = false
    // The keyboard draws its own token edges beneath the fixed header and footer.
    #if compiler(>=6.2)
    if #available(iOS 26.0, *) {
      topEdgeEffect.isHidden = true
      bottomEdgeEffect.isHidden = true
    }
    #endif
    textContainerInset = UIEdgeInsets(top: 6, left: 0, bottom: 8, right: 0)
    addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(pick)))
    addGestureRecognizer(paint)
    panGestureRecognizer.require(toFail: paint)
    render(characters: false)
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError() }

  func render(characters: Bool, step: Int = 0) {
    guard pages.indices.contains(page + step) else { return }
    page += step
    let bounds = pages[page]
    lastIndex = nil
    let output = NSMutableAttributedString()
    elements.removeAll()
    tokens.removeAll(keepingCapacity: true)
    let paragraph = NSMutableParagraphStyle()
    paragraph.lineSpacing = 13
    let style: [NSAttributedString.Key: Any] = [
      .font: UIFont.systemFont(ofSize: 15), .foregroundColor: KeyboardTheme.accent, .paragraphStyle: paragraph
    ]
    var chipStyle = style
    chipStyle[.backgroundColor] = KeyboardTheme.fill
    func append(_ range: Range<String.Index>) {
      let value = source[range]
      if !characters && value.allSatisfy(\.isWhitespace) {
        output.append(NSAttributedString(string: String(value), attributes: style))
        return
      }
      let start = output.length
      let label = characters && value.allSatisfy(\.isWhitespace) ? (value.contains("\n") ? "↵" : "␣") : String(value)
      output.append(NSAttributedString(string: "\u{a0}" + label + "\u{a0}", attributes: chipStyle))
      tokens.append(
        Token(source: NSRange(range, in: source), display: NSRange(location: start, length: output.length - start)))
      output.append(NSAttributedString(string: " ", attributes: style))
    }
    func appendCharacters(_ range: Range<String.Index>) {
      for index in source[range].indices { append(index..<source.index(after: index)) }
    }
    var cursor = bounds.lowerBound
    if !characters {
      let tokenizer = NLTokenizer(unit: .word)
      tokenizer.string = source
      tokenizer.enumerateTokens(in: bounds) { range, _ in
        guard range.lowerBound >= cursor, range.upperBound <= bounds.upperBound,
          range.lowerBound.samePosition(in: source) != nil,
              range.upperBound.samePosition(in: source) != nil else { return true }
        appendCharacters(cursor..<range.lowerBound)
        append(range)
        cursor = range.upperBound
        return true
      }
    }
    appendCharacters(cursor..<bounds.upperBound)
    textStorage.setAttributedString(output)
    if hasSelection { refresh(tokens.indices) } else { onChange?() }
    scrollToSelection(step: step)
  }

  private func scrollToSelection(step: Int) {
    if step == 0, let first = tokens.first(where: { selection.intersects(integersIn: Range($0.source)!) }) {
      scrollRangeToVisible(first.display)
    } else {
      setContentOffset(.zero, animated: false)
    }
  }
}

extension KeyboardWordView {
  override func accessibilityElementCount() -> Int { tokens.count }

  override func accessibilityElement(at index: Int) -> Any? {
    guard tokens.indices.contains(index) else { return nil }
    if let element = elements[index] { return element }
    let token = tokens[index]
    let element = AccessibleToken(owner: self, index: index)
    element.accessibilityLabel = (textStorage.string as NSString).substring(with: token.display)
      .trimmingCharacters(in: .whitespacesAndNewlines)
    element.accessibilityTraits = selection.contains(integersIn: Range(token.source)!) ? [.button, .selected] : .button
    elements[index] = element
    position(element)
    return element
  }

  override func index(ofAccessibilityElement element: Any) -> Int {
    guard let element = element as? AccessibleToken, elements[element.index] === element else { return NSNotFound }
    return element.index
  }

  override func layoutSubviews() {
    super.layoutSubviews()
    for element in elements.values { position(element) }
  }

  private func position(_ element: AccessibleToken) {
    let glyphs = layoutManager.glyphRange(forCharacterRange: tokens[element.index].display, actualCharacterRange: nil)
    let rect = layoutManager.boundingRect(forGlyphRange: glyphs, in: textContainer)
    element.accessibilityFrameInContainerSpace = rect.offsetBy(dx: textContainerInset.left, dy: textContainerInset.top)
  }

  private func toggleToken(_ index: Int) {
    lastIndex = nil
    selectThrough(index)
    lastIndex = nil
  }

  func toggleAll() {
    excluded.removeAll()
    selection = allSelected ? [] : IndexSet(integersIn: 0..<source.utf16.count)
    refresh(tokens.indices)
  }

  func insertion() -> String {
    guard hasSelection, !allSelected else { return source }
    let raw = source as NSString
    var result = ""
    var end = 0
    for range in selection.rangeView {
      if end > 0 && !excluded.intersects(integersIn: end..<range.lowerBound) {
        let gap = raw.substring(with: NSRange(end..<range.lowerBound))
        if gap.allSatisfy({ $0.isWhitespace || $0.isPunctuation }) {
          result += gap
        } else if gap.contains(where: \.isNewline) {
          result += "\n"
        } else if gap.contains(where: \.isWhitespace) {
          result += " "
        }
      }
      result += raw.substring(with: NSRange(range))
      end = range.upperBound
    }
    return result
  }

  private func refresh(_ indices: Range<Int>) {
    textStorage.beginEditing()
    for index in indices {
      let token = tokens[index]
      let range = Range(token.source)!
      let full = selection.contains(integersIn: range)
      elements[index]?.accessibilityTraits = full ? [.button, .selected] : .button
      textStorage.addAttributes([
        .backgroundColor: full ? KeyboardTheme.accent : KeyboardTheme.fill,
        .foregroundColor: full ? KeyboardTheme.onAccent : KeyboardTheme.accent
      ], range: token.display)
      if !full && selection.intersects(integersIn: range) {
        for part in selection.rangeView(of: range) {
          let start = token.display.location + 1 + part.lowerBound - range.lowerBound
          textStorage.addAttributes([.backgroundColor: KeyboardTheme.accent, .foregroundColor: KeyboardTheme.onAccent],
                                    range: NSRange(location: start, length: part.count))
        }
      }
    }
    textStorage.endEditing()
    onChange?()
  }

  override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
    if gestureRecognizer === paint {
      let velocity = paint.velocity(in: self)
      return abs(velocity.x) > abs(velocity.y)
    }
    return super.gestureRecognizerShouldBegin(gestureRecognizer)
  }

  @objc private func pick(_ gesture: UIGestureRecognizer) {
    if gesture.state == .began || gesture is UITapGestureRecognizer { lastIndex = nil }
    guard gesture.state != .cancelled else { return }
    var point = gesture.location(in: self)
    if gesture.state == .began {
      point.x -= paint.translation(in: self).x
      point.y -= paint.translation(in: self).y
    }
    point.y -= textContainerInset.top
    let glyph = layoutManager.glyphIndex(for: point, in: textContainer)
    guard glyph < layoutManager.numberOfGlyphs else { return }
    let box = layoutManager.boundingRect(forGlyphRange: NSRange(location: glyph, length: 1), in: textContainer)
    guard box.insetBy(dx: -2, dy: -5).contains(point) else { return }
    let offset = layoutManager.characterIndexForGlyph(at: glyph)
    guard let index = tokens.firstIndex(where: { NSLocationInRange(offset, $0.display) }),
          index != lastIndex else { return }
    selectThrough(index)
  }

  private func selectThrough(_ index: Int) {
    if lastIndex == nil { adding = !selection.intersects(integersIn: Range(tokens[index].source)!) }
    let previous = lastIndex ?? index
    let indices = min(previous, index)..<(max(previous, index) + 1)
    for tokenIndex in indices {
      let range = Range(tokens[tokenIndex].source)!
      if adding {
        selection.insert(integersIn: range)
        excluded.remove(integersIn: range)
      } else {
        selection.remove(integersIn: range)
        excluded.insert(integersIn: range)
      }
    }
    if selection.isEmpty { excluded.removeAll() }
    lastIndex = index
    refresh(indices)
  }
}
