package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class ShareQueueTest {
    private fun item(id: String) = Entry(id, false, 7, 4, "5", emptyList())

    @Test fun newBatchReplacesOnlyTheDisplayedPanel() {
        val queue = ShareQueue()
        val current = SendPanel(item("prior"))
        queue.enqueue(listOf(item("one"), item("two")), current)
        val stale = queue.waiting.first()
        queue.enqueue(listOf(item("three"), item("four")), current)
        assertSame(current, queue.replace)
        assertNull(queue.take(stale))
        queue.dismissed(current)
        assertNull(queue.replace)
        assertEquals(listOf("three", "one", "two", "four"), queue.waiting.map { it.row?.id })
        val next = queue.waiting.first()
        assertSame(next, queue.take(next))
        assertTrue(next.fromShare)
        assertTrue(next.selected.isEmpty())
        assertNull(queue.take(next))
        assertFalse(current.fromShare)
    }

    @Test fun draftIsNotDiscardedByAnotherApp() {
        val queue = ShareQueue()
        val draft = SendPanel(text = "unsaved")
        queue.enqueue(listOf(item("one")), draft)
        assertNull(queue.replace)
        assertEquals("unsaved", draft.draft)
        assertEquals("one", queue.waiting.single().row?.id)
    }

    @Test fun unknownOrPartialAuthorizationNeverMeansReady() {
        val host = HostSync(false, false, false, false, false, false, false, false, false,
            ClipboardAccessMethod.OVERLAY_EVENT, "unauthorized", "ready", null, false, false, false, false, false)
        assertEquals(AccessStep.Overlay, host.accessStep())
        assertEquals(AccessStep.Failed, host.copy(authorization = "unknown").accessStep())
        assertEquals(AccessStep.Logs, host.copy(authorization = "ready",
            monitor = "setup-required", setupCommand = "fixture").accessStep())
        val shizuku = host.copy(method = ClipboardAccessMethod.SHIZUKU)
        assertEquals(AccessStep.Grant, shizuku.accessStep())
        assertEquals(AccessStep.Open, shizuku.copy(authorization = "unavailable").accessStep())
        assertEquals(AccessStep.Connecting, shizuku.copy(authorization = "ready", monitor = "connecting").accessStep())
        assertEquals(AccessStep.Ready, shizuku.copy(authorization = "ready").accessStep())
    }
}
