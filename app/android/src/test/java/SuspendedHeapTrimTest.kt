package app.uniclipboard.engine

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class SuspendedHeapTrimTest {
    @Test fun foregroundAndShutdownCancelPendingRelease() = runBlocking {
        val gate = CompletableDeferred<Unit>()
        val trim = SuspendedHeapTrim(this, { 0L }, { fail("released after cancel") }, { gate.await() })
        trim.schedule { true }
        yield()
        trim.cancel()
        gate.complete(Unit)
        yield()
    }

    @Test fun busyEngineSkipsTrimAndDuplicateAndRapidTransitionsCoalesce() = runBlocking {
        var time = 0L
        var count = 0
        var idle = true
        val trim = SuspendedHeapTrim(this, { time }, { count++ }, {})
        trim.schedule { idle }
        idle = false
        yield()
        assertEquals(0, count)
        trim.schedule { true }
        trim.schedule { fail("duplicate"); true }
        yield()
        assertEquals(1, count)
        trim.cancel()
        time = 24_999
        trim.schedule { true }
        yield()
        assertEquals(1, count)
        time++
        trim.schedule { true }
        yield()
        assertEquals(2, count)
    }
}
