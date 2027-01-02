package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class ClipboardObservationTest {
    private val position = ClipboardObservation()

    @Test fun suspensionRetiresOutstandingReadsAndRestartsAtOne() {
        position.baseline("old") {}
        position.advance { assertEquals(2L, it) }
        val old = position.generation
        position.reset(backgroundSending = true)
        assertNotEquals(old, position.generation)
        assertEquals("", position.epoch)
        assertEquals(0L, position.sequence)
        val suspended = position.generation
        position.resume(100)
        assertNotEquals(suspended, position.generation)
        assertTrue(position.baselineOnly(0))
        assertTrue(position.baselineOnly(100))
        assertFalse(position.baselineOnly(101))
        position.baseline("fresh") {}
        assertFalse(position.baselineOnly(0))
        assertEquals(1L, position.sequence)
    }

    @Test fun foregroundOnlyCaptureAcceptsCopiesMadeWhileAway() {
        position.reset(backgroundSending = false)
        val suspended = position.generation
        position.resume(100)
        assertNotEquals(suspended, position.generation)
        assertFalse(position.baselineOnly(90))
        assertFalse(position.baselineOnly(0))
    }

    @Test fun automaticReceiveRetriesFailedRecoveryOnlyWhileActive() {
        position.baseline("initial") {}
        assertThrows(IllegalStateException::class.java) {
            position.advance<Unit> { error("lost apply acknowledgement") }
        }
        assertThrows(IllegalStateException::class.java) {
            position.baseline("failed") { error("baseline unavailable") }
        }
        assertFalse(position.prepareApply(automatic = true, suspended = true) { fail() })
        assertTrue(position.uncertain)
        assertTrue(position.prepareApply(automatic = true, suspended = false) {
            position.baseline("recovered") {}
        })
        assertFalse(position.uncertain)
        assertEquals("recovered", position.epoch)
        assertEquals(1L, position.sequence)
        assertTrue(position.prepareApply(automatic = true, suspended = false) { fail() })
    }

    @Test fun failedRecoverySuppressesOnlyTheUnconfirmedCopy() {
        for (version in listOf("version", null)) {
            position.baseline("initial") {}
            assertThrows(IllegalStateException::class.java) {
                position.advance<Unit>(version ?: "old") { error("lost result") }
            }
            assertThrows(IllegalStateException::class.java) {
                position.baseline("failed") { error("baseline unavailable") }
            }
            assertTrue(position.requiresBaseline(1L, version, "old"))
            assertFalse(position.requiresBaseline(2L, version?.let { "new-version" }, "new"))
            position.baseline("empty") {}
            assertTrue(position.requiresBaseline(1L, version, "old"))
            position.advance { assertEquals(2L, it) }
            assertFalse(position.requiresBaseline(1L, version, "old"))
        }
    }

    @Test fun ambiguousSubmissionRequiresANewBaseline() {
        position.baseline("old") {}
        assertThrows(IllegalStateException::class.java) {
            position.advance<Unit> { error("lost response") }
        }
        assertEquals(1L, position.sequence)
        assertTrue(position.uncertain)
        assertThrows(IllegalStateException::class.java) { position.advance { fail() } }
        assertThrows(IllegalStateException::class.java) { position.baseline("failed") { error("offline") } }
        assertTrue(position.uncertain)
        assertEquals("old", position.epoch)
        position.baseline("new") {}
        assertFalse(position.uncertain)
        assertEquals(2L, position.advance { it })
    }
}
