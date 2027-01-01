package app.uniclipboard.engine

import org.junit.Assert.*
import org.junit.Test

class SmoothnessMonitorTest {
    private val monitor = SmoothnessMonitor()
    private var time = 1L

    private fun advance(ms: Int, hz: Float = 100f, page: Int = 1) {
        time += ms * 1_000_000L
        monitor.frame(time, hz, page)
    }

    @Test fun budgetsFollowRefreshRateAndEachIntervalBelongsToOnePage() {
        advance(0)
        advance(16, 60f)
        advance(16, 120f, 2)
        val snapshot = monitor.snapshot()
        assertEquals(120.0, snapshot.refreshHz!!, 0.0)
        val total = snapshot.overall!!
        assertEquals(2L, total.frames)
        assertEquals(50.0, total.jankyPercent, 0.0)
        assertEquals((16 - 1000.0 / 120) / 0.032, total.hitchMsPerSecond, 0.001)
        assertEquals(0.0, snapshot.pages.getValue(1).jankyPercent, 0.0)
        assertEquals(100.0, snapshot.pages.getValue(2).jankyPercent, 0.0)
    }

    @Test fun pauseResetAndInvalidGapsNeverCreatePhantomFrames() {
        advance(0)
        monitor.pause()
        advance(900)
        advance(2000)
        advance(0)
        assertNull(monitor.snapshot().overall)
        advance(700)
        advance(701)
        assertEquals(1L, monitor.snapshot().overall!!.frozen)
        monitor.reset()
        advance(800)
        assertTrue(monitor.snapshot().pages.isEmpty())
        advance(10)
        assertEquals(1L, monitor.snapshot().pages.getValue(1).frames)
        assertEquals(0L, monitor.snapshot().overall!!.frozen)
    }

    @Test fun percentilesUseNearestRankWithinLast512ButCountsAreCumulative() {
        advance(0)
        repeat(40) { advance(900) }
        repeat(486) { advance(10) }
        repeat(20) { advance(20) }
        repeat(6) { advance(30) }
        val stats = monitor.snapshot().overall!!
        assertEquals(552L, stats.frames)
        assertEquals(40L, stats.frozen)
        assertEquals(20.0, stats.p95Ms, 0.0)
        assertEquals(30.0, stats.p99Ms, 0.0)
    }
}
