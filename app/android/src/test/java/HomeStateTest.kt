package app.uniclipboard.engine

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class HomeStateTest {
    private val first = Entry("one", false, 1, 1, "1", emptyList())
    private val second = first.copy(id = "two")
    private val rows = listOf(first, second)

    @Test fun selectNoneIsDifferentFromExitAndActionsUseDisplayOrder() {
        val off = SelectionState()
        assertNull(off.selected(rows))
        val both = off.toggle(second.id).toggle(first.id)
        assertEquals(rows, both.selected(rows))
        assertEquals(emptyList<Entry>(), both.toggle(first.id).toggle(second.id).selected(rows))
    }

    @Test fun changingFilterClearsOnlyResultsAndTransientSelection() {
        val home = Feed(rows = rows, cursor = "more")
        val original = HomeUiState(home = home, search = SearchState(true, results = Feed(rows = rows)),
            selection = SelectionState(setOf(first.id)), copied = first.id)
        assertSame(original.search, original.search.change(Filters()))
        val next = original.changeSearch(original.search.change(Filters(term = "new")))
        assertTrue(next.feed.rows.isEmpty())
        assertNull(next.selection.ids)
        assertNull(next.copied)
        assertSame(home, next.changeSearch(SearchState()).feed)
        assertTrue(next.invalidate().home.rows.isEmpty())
    }

    @Test fun repeatedCursorStopsAndRefreshReplacesRatherThanAppending() {
        val feed = Feed(rows = listOf(first), cursor = "same")
        val last = feed.loaded(Page(rows, "same"), 2)
        assertEquals(rows, last.rows)
        assertNull(last.cursor)
        val reset = last.copy(refreshing = true).loaded(Page(listOf(second), "more"), 1)
        assertEquals(listOf(second), reset.rows)
        assertEquals(1, reset.scrollReset)
        assertFalse(reset.loading)
        assertFalse(reset.refreshing)
    }

    @Test fun lateReplyCannotPopulateReopenedIdenticalSearch() = runBlocking {
        val initial = SearchState(true, Filters(kind = R.string.image))
        var state = HomeUiState(search = initial, ready = true)
        val gate = CompletableDeferred<Page>()
        var calls = 0
        val pager = HistoryPager(this, { _, _ -> calls++; gate.await() }, { 0 }, { state }, { state = it })
        val request = HomeAction.LoadPage(state.feed)
        pager.load(request)
        pager.load(request)
        yield()
        assertEquals(1, calls)
        state = state.changeSearch(SearchState()).changeSearch(initial.copy(results = Feed()))
        gate.complete(Page(rows, ""))
        yield()
        assertTrue(state.feed.rows.isEmpty())
        assertFalse(state.feed.loading)
    }

    @Test fun silentRefreshKeepsTheLoadedWindowUntilTheReplacementIsReady() = runBlocking {
        val home = Feed().loaded(Page(listOf(first), "more", "a"), 0)
            .loaded(Page(listOf(second), "", "a"), 0)
        var state = HomeUiState(ready = true, home = home).revalidate()
        val tail = CompletableDeferred<Page>()
        val calls = mutableListOf<String>()
        var revision = "a"
        val pager = HistoryPager(this, { _, cursor ->
            calls += cursor
            if (cursor.isEmpty()) Page(listOf(first), "more", revision) else tail.await()
        }, { 0 }, { state }, { state = it })
        pager.load(HomeAction.LoadPage(state.feed))
        yield()
        assertSame(rows[0], state.feed.rows.first())
        assertSame(home.rows, state.feed.rows)
        assertEquals(listOf(""), calls)
        revision = "b"
        state = state.revalidate()
        pager.load(HomeAction.LoadPage(state.feed))
        yield()
        assertTrue(state.feed.loading)
        assertFalse(state.feed.refreshing)
        assertSame(home.rows, state.feed.rows)
        val changed = second.copy(revision = "2")
        tail.complete(Page(listOf(first, changed), "", revision))
        yield()
        assertEquals(listOf(first, changed), state.feed.rows)
        assertEquals(0, state.feed.scrollReset)
        assertFalse(state.feed.revalidating)
        assertEquals(listOf("", "", "more"), calls)
    }

    @Test fun silentRefreshRetriesWithoutClearingAndCanPublishEmptyHistory() = runBlocking {
        var state = HomeUiState(ready = true, home = Feed(rows = rows, cursor = null)).revalidate()
        var attempts = 0
        val pager = HistoryPager(this, { _, cursor ->
            assertEquals("", cursor)
            if (++attempts == 1) error("offline")
            Page(emptyList(), "")
        }, { 0 }, { state }, { state = it })
        pager.load(HomeAction.LoadPage(state.feed))
        yield()
        assertTrue(state.feed.failed)
        assertEquals(rows, state.feed.rows)
        pager.load(HomeAction.LoadPage(state.feed))
        yield()
        assertTrue(state.feed.rows.isEmpty())
        assertNull(state.feed.cursor)
        assertFalse(state.feed.failed)
    }

    @Test fun refreshFailureKeepsRowsAndRetriesFirstPage() = runBlocking {
        var state = HomeUiState(home = Feed(rows = rows, cursor = "more"), ready = true)
        val cursors = mutableListOf<String>()
        val pager = HistoryPager(this, { _, cursor ->
            cursors += cursor
            if (cursors.size == 1) error("offline")
            Page(listOf(first), "")
        }, { 0 }, { state }, { state = it })
        pager.load(HomeAction.LoadPage(state.feed, refresh = true))
        yield()
        assertTrue(state.feed.failed)
        assertEquals(rows, state.feed.rows)
        pager.load(HomeAction.LoadPage(state.feed))
        yield()
        assertEquals(listOf("", ""), cursors)
        assertFalse(state.feed.failed)
        assertEquals(listOf(first), state.feed.rows)
    }

    @Test fun sendSnapshotDoesNotChangeWhenDraftIsEdited() {
        val panel = SendPanel(text = "one")
        val old = panel.snapshot()
        panel.draft = "two"
        panel.selected = setOf("fixture")
        assertEquals("one", old.draft)
        assertTrue(old.selected.isEmpty())
        assertSame(old.identity, panel.snapshot().identity)
        assertNotSame(old.identity, SendPanel().snapshot().identity)
    }
}
