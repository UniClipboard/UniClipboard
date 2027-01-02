package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class TransferTest {
    @Test fun manualDraftPreservesWhitespace() {
        for (draft in listOf("    return 42\n", "\t第一行\r\n第二行  ", " text ")) {
            assertEquals(draft, validatedDraft(draft))
        }
    }

    @Test fun manualDraftRejectsBlankText() {
        for (draft in listOf("", " ", "\t\r\n")) {
            assertThrows(IllegalArgumentException::class.java) { validatedDraft(draft) }
        }
    }

    private fun peer(id: String, direct: Boolean = false, relay: Boolean = false, lan: Boolean = false) =
        Peer(id, "Fixture", "", direct, relay, lan)

    @Test fun vanishedOrEmptyTargetSetCannotBecomeBroadcast() {
        val original = listOf(peer("one"), peer("two"))
        checkTargets(listOf("two"), original)
        for (ids in listOf(emptyList(), listOf("two"), listOf("one", "two"), listOf(""))) {
            assertThrows(IllegalArgumentException::class.java) { checkTargets(ids, original.take(1)) }
        }
    }

    @Test fun broadcastKeepsLanAttemptSeparateFromAvailability() {
        val peers = listOf(peer("direct", direct = true), peer("relay", relay = true),
            peer("offline"), peer("lan", lan = true))
        assertEquals(listOf("direct", "relay", "lan"), broadcast(peers))
        assertEquals(2, peers.count { it.available })
    }

    @Test fun completionRequiresRemoteReceipt() {
        assertEquals(Delivery.Stored, receipt("sent", "relay_stored", 10, 10).state)
        assertEquals(Delivery.Unknown, receipt("sent", "local_written", 10, 10).state)
        assertEquals(Delivery.Received, receipt("sent", "remote_received", 10, 10).state)
        assertFalse(receipt("discarded", "remote_discarded", 10, 10).busy)
        assertNull(receipt("queued", "", 0, 10).percent)
        assertNull(receipt("sending", "", 5, 0).percent)
        assertEquals(50, receipt("sending", "", 5, 10).percent)
    }

    @Test fun draftDoesNotReuseReceiptsOrBroadenSelection() {
        val panel = SendPanel(text = "draft")
        panel.multi = true
        assertFalse(panel.canPick(AddAction.File))
        panel.selected = setOf("one")
        assertTrue(panel.canPick(AddAction.File))
        assertFalse(panel.canPick(AddAction.Clipboard))
        panel.statuses = mapOf("one" to Receipt(Delivery.Received))
        assertFalse(panel.done) // A file was sent while the draft was open.
        panel.finishDraft("draft")
        assertTrue(panel.done)
        panel.draft = "new"
        assertFalse(panel.done)
        assertTrue(panel.statuses.isEmpty())
    }

    @Test fun discardPreservesReasonAndCancellationIsNotFailure() {
        assertEquals(Delivery.TooLarge, receipt("discarded", "remote_discarded", 0, 0, "limit_exceeded").state)
        assertEquals(Delivery.Rejected, receipt("discarded", "remote_discarded", 0, 0).state)
        assertEquals(Delivery.Cancelled, receipt("failed", "", 0, 0, "cancelled").state)
    }

    @Test fun onlySuccessfulCurrentDraftCanBeCleared() {
        val panel = SendPanel(text = "draft")
        panel.statuses = mapOf("one" to Receipt(Delivery.Received), "two" to Receipt(Delivery.Failed))
        panel.finishDraft("draft")
        assertEquals("draft", panel.draft)
        panel.statuses = mapOf("one" to Receipt(Delivery.Stored))
        panel.finishDraft("older")
        assertEquals("draft", panel.draft)
        panel.finishDraft("draft")
        assertEquals("", panel.draft)
    }

    @Test fun fileLabelsMatchExpo() {
        assertEquals("PDF", extension("record.v2.pdf"))
        for (name in listOf(".hidden", "name.", "report.123456", "a.x-z")) assertEquals("", extension(name))
    }

    @Test fun avatarIsStableAndRejectsInvalidFingerprint() {
        val fp = "0123456789abcdef".repeat(2)
        val pixels = catPixels(fp)
        assertEquals(360, pixels.size)
        assertTrue(pixels.count { it != '\u0000' } > 100)
        assertArrayEquals(pixels, catPixels(fp.uppercase().chunked(4).joinToString(" ")))
        assertTrue(catPixels("invalid").isEmpty())
    }
}
