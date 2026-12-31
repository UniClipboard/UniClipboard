package app.uniclipboard.engine

import android.icu.text.BreakIterator
import java.util.Locale

// Offsets use UTF-16, as in Expo's utils/wordSegmentation.ts and Android ICU.
internal data class Token(val value: String, val start: Int, val selectable: Boolean) {
    val end get() = start + value.length
    val blank get() = value.isBlank()
}

internal enum class Join(val title: Int) { Original(R.string.original), Space(R.string.space), Newline(R.string.newline) }

internal fun pickerText(source: String): String {
    if (source.length <= 5000) return source
    return source.take(if (source[4999].isHighSurrogate()) 4999 else 5000)
}

private val charPattern = Regex("""[a-zA-Z0-9]+|[\s\p{Z}]+|.""")
private val punctuation = Regex("""\p{P}+""")

internal fun characterTokens(text: String, chars: Boolean, base: Int = 0) =
    charPattern.findAll(text).map {
        val value = it.value
        Token(value, base + it.range.first, value.isNotBlank() && (chars || !punctuation.matches(value)))
    }.toList()

internal fun wordTokens(text: String): List<Token> = buildList {
    val iterator = BreakIterator.getWordInstance(Locale.getDefault())
    iterator.setText(text)
    var start = iterator.first()
    var end = iterator.next()
    while (end != BreakIterator.DONE) {
        val value = text.substring(start, end)
        if (iterator.ruleStatus == BreakIterator.WORD_NONE) addAll(characterTokens(value, false, start))
        else add(Token(value, start, true))
        start = end
        end = iterator.next()
    }
}

internal data class Run(val start: Int, val end: Int, val first: Int, val last: Int)

// Gaps of punctuation and whitespace are retained inside a run, never hidden words.
internal fun selectionRuns(tokens: List<Token>, selected: Set<Int>): List<Run> = buildList {
    if (selected.isEmpty()) return@buildList
    val indices = tokens.indices.filter { tokens[it].selectable }
    var cursor = 0
    while (cursor < indices.size) {
        val first = indices[cursor++]
        if (first !in selected) continue
        var last = first
        while (cursor < indices.size && indices[cursor] in selected) last = indices[cursor++]
        var start = first
        if (first == indices.first()) while (start > 0 && !tokens[start - 1].blank) start--
        var after = last + 1
        var sentence = false
        while (after < tokens.size && !tokens[after].selectable && !tokens[after].blank) {
            if (tokens[after].value.any { it in "。．.！!？?…；;" }) sentence = true
            after++
        }
        val attach = last == indices.last() || (sentence && (after == tokens.size || tokens[after].blank))
        add(Run(tokens[start].start, tokens[if (attach) after - 1 else last].end, first, last))
    }
}

internal fun remap(runs: List<Run>, tokens: List<Token>): Set<Int> = buildSet {
    var n = 0
    for ((i, token) in tokens.withIndex()) {
        while (n < runs.size && runs[n].end <= token.start) n++
        if (n == runs.size) break
        if (token.selectable && runs[n].start < token.end) add(i)
    }
}

internal fun selectionText(text: String, runs: List<Run>, join: Join): String = buildString {
    var previous = 0
    for (run in runs) {
        if (isNotEmpty()) {
            val gap = text.substring(previous, run.start)
            when (join) {
                Join.Space -> append(' ')
                Join.Newline -> append('\n')
                Join.Original -> if ('\n' in gap) append("\n".repeat(gap.count { it == '\n' }.coerceAtMost(2)))
                    else if (gap.any(Char::isWhitespace)) append(' ')
            }
        }
        append(text, run.start, run.end)
        previous = run.end
    }
}
