package app.uniclipboard.engine

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test
import kotlin.coroutines.Continuation
import kotlin.coroutines.resume
import kotlin.coroutines.suspendCoroutine

class PreviewStoreTest {
    private val entry = Entry("one", false, 1, 1, "v1", emptyList())
    private val key = PreviewKey(entry, false)
    private val show = HomeAction.Observe(key, true)
    private val hide = HomeAction.Observe(key, false)

    @Test fun confirmedTagWriteReusesOnlyLoadedVariantsOfTheSameFile() = runBlocking {
        var loads = 0
        val store = PreviewStore(this) { Preview("file ${++loads}") }
        val file = entry.copy(file = true)
        val pinned = file.copy(revision = "v2", tags = listOf("pinned"))
        val grid = PreviewKey(file, false, Layout.Grid)
        val next = grid.copy(row = pinned)
        store.start()
        store.observe(HomeAction.Observe(grid, true))
        yield()
        store.tagsChanged(file, pinned)
        assertNotNull(store.results[grid])
        assertSame(store.results[grid], store.results[next])
        store.observe(HomeAction.Observe(grid, false))
        store.observe(HomeAction.Observe(next, true))
        yield()
        assertEquals(1, loads)
        val changed = pinned.copy(revision = "v3", bytes = 100)
        store.tagsChanged(pinned, changed)
        assertNull(store.results[next.copy(row = changed)])
        store.observe(HomeAction.Observe(next, false))
        assertTrue(store.results.isEmpty())
    }

    @Test fun stopClearsResultsAndResumeLoadsOnlyStillObservedKeys() = runBlocking {
        var loads = 0
        val store = PreviewStore(this) { Preview("pass ${++loads}") }
        store.start()
        store.observe(show)
        store.observe(show)
        yield()
        assertEquals(1, loads)
        assertEquals("pass 1", store.results[key]?.value?.text)
        store.observe(hide)
        assertNotNull(store.results[key])
        store.stop()
        assertTrue(store.results.isEmpty())
        val extra = PreviewKey(entry.copy(id = "two"), true)
        store.observe(HomeAction.Observe(extra, true))
        yield()
        assertEquals(1, loads)
        store.observe(HomeAction.Observe(extra, false))
        store.start()
        store.start()
        yield()
        assertEquals(2, loads)
        assertEquals("pass 2", store.results[key]?.value?.text)
        store.observe(hide)
        assertTrue(store.results.isEmpty())
        store.stop()
        store.start()
        yield()
        assertEquals(2, loads)
    }

    @Test fun mountedFullTextSurvivesStopButLastObserverReleasesIt() = runBlocking {
        var loads = 0
        val store = PreviewStore(this) { loads++; Preview("word selection") }
        val full = PreviewKey(entry, true)
        store.start()
        store.observe(HomeAction.Observe(full, true))
        store.observe(show)
        val other = PreviewKey(entry.copy(id = "other"), false)
        store.observe(HomeAction.Observe(other, true))
        yield()
        store.stop()
        assertEquals(setOf(full), store.results.keys)
        store.observe(hide)
        store.observe(HomeAction.Observe(other, false))
        store.start()
        yield()
        assertEquals(3, loads)
        assertEquals("word selection", store.results[full]?.value?.text)
        store.observe(HomeAction.Observe(full, false))
        assertTrue(store.results.isEmpty())
    }

    @Test fun nonCancellableDecodeCannotOverwriteNewSession() = runBlocking {
        lateinit var late: Continuation<Preview>
        var first = true
        val store = PreviewStore(this) {
            if (first) {
                first = false
                suspendCoroutine { late = it }
            } else Preview("current")
        }
        store.start()
        store.observe(show)
        yield()
        store.stop()
        store.start()
        yield()
        late.resume(Preview("old"))
        yield()
        assertEquals("current", store.results[key]?.value?.text)
    }
}
