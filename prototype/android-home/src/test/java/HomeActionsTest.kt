package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class HomeActionsTest {
    @Test fun reservedAndRepeatedTagsAreRejected() {
        for (name in listOf("", "pinned", "starred", "favorite", "old", "你".repeat(65)))
            assertFalse(canAddTag(name, listOf("old")))
        assertTrue(canAddTag("🌱".repeat(64), emptyList()))
    }

    @Test fun pinnedRecordsAreDeduplicatedAcrossPages() {
        val pin = Entry("p", false, 7, 4, "5", listOf("pinned"))
        val other = pin.copy(id = "a", tags = emptyList())
        val third = other.copy(id = "b")
        val head = mergePage(listOf(pin), listOf(other, pin))
        assertEquals(listOf(pin, other, third), mergePage(head, listOf(pin, third)))
    }

    @Test fun punctuationAndInterveningWhitespaceStayInTheOriginalSlice() {
        val text = "「你好，world！」\n\n测试 🌱42"
        val words = characterTokens(text, false)
        assertEquals(text, words.joinToString("") { it.value })
        val all = words.indices.filter { words[it].selectable }.toSet()
        assertEquals(text, selectionText(text, selectionRuns(words, all), Join.Original))
        val first = selectionRuns(words, all.take(3).toSet())
        assertEquals("「你好，world！」", selectionText(text, first, Join.Original))
        val chars = characterTokens(text, true)
        assertEquals("「你好，world！」", remap(first, chars).joinToString("") { chars[it].value })
        assertEquals("🌱", words.first { it.value.contains("🌱") }.value)
    }

    @Test fun disjointSelectionsNeverIncludeUnselectedWords() {
        val text = "aa hidden bb\n\ncc hidden dd"
        val tokens = characterTokens(text, false)
        val runs = selectionRuns(tokens, setOf(0, 4, 10))
        assertEquals("aa bb\n\ndd", selectionText(text, runs, Join.Original))
        assertEquals("aa bb dd", selectionText(text, runs, Join.Space))
        assertEquals("aa\nbb\ndd", selectionText(text, runs, Join.Newline))
        assertEquals("", selectionText(text, emptyList(), Join.Newline))
    }

    @Test fun truncationNeverSplitsAnEmoji() {
        val prefix = "a".repeat(4999)
        assertEquals(prefix, pickerText(prefix + "🌱"))
        assertEquals(prefix + "b", pickerText(prefix + "b"))
    }
}
