package app.uniclipboard.engine

import android.os.Bundle
import android.os.Debug
import android.view.Choreographer
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.lazy.grid.LazyGridState
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.test.core.app.ActivityScenario
import androidx.test.platform.app.InstrumentationRegistry
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import org.junit.Test

// Use the platform frame clock. A paused test dispatcher would starve preview subscriptions during scroll.
class GridScrollTest {
    @Test fun scrollTextGrid() {
        val rows = List(100) { Entry("row$it", false, 1, 400, "v1", emptyList()) }
        val samples = rows.associateWith { Preview(("${it.id} sample text for wrapping 中文预览 ").repeat(14)) }
        val grid = LazyGridState()
        var loads = 0
        lateinit var store: PreviewStore
        ActivityScenario.launch(ComponentActivity::class.java).use { scenario ->
            scenario.onActivity { activity ->
                activity.setContent {
                    val scope = rememberCoroutineScope()
                    store = remember {
                        PreviewStore(scope) { loads++; samples.getValue(it.row) }.apply { start() }
                    }
                    MaterialTheme {
                        HistoryCollection(HomeUiState(ready = true, home = Feed(rows = rows, cursor = null),
                            previews = store::lookup), grid) { if (it is HomeAction.Observe) store.observe(it) }
                    }
                }
            }
            InstrumentationRegistry.getInstrumentation().waitForIdleSync()
            repeat(3) { pass ->
                val monitor = SmoothnessMonitor()
                val done = CountDownLatch(1)
                var cpu = 0L
                var peak = 0
                var missing = 0
                var before = 0
                scenario.onActivity { activity ->
                    val rate = activity.window.decorView.display.refreshRate
                    val clock = Choreographer.getInstance()
                    clock.postFrameCallback(object : Choreographer.FrameCallback {
                        var step = 0
                        override fun doFrame(time: Long) {
                            if (step == 0) {
                                before = loads
                                cpu = Debug.threadCpuTimeNanos()
                            }
                            monitor.frame(time, rate, R.string.clipboard)
                            val index = grid.firstVisibleItemIndex
                            peak = maxOf(peak, index)
                            if (store.results[PreviewKey(rows[index], false)] == null) missing++
                            if (step == 160) {
                                cpu = Debug.threadCpuTimeNanos() - cpu
                                done.countDown()
                                return
                            }
                            grid.dispatchRawDelta(if (step++ < 80) 80f else -80f)
                            clock.postFrameCallback(this)
                        }
                    })
                }
                check(done.await(60, TimeUnit.SECONDS))
                scenario.onActivity {
                    val stats = monitor.snapshot()
                    InstrumentationRegistry.getInstrumentation().sendStatus(2, Bundle().apply {
                        putString("grid_scroll", "pass=$pass hz=${stats.refreshHz} cpuMs=${cpu / 1_000_000} " +
                            "peak=$peak loads=${loads - before} missing=$missing ${stats.overall}")
                    })
                    check(peak > 0 && grid.firstVisibleItemIndex == 0 && loads > before)
                    check(store.results[PreviewKey(rows.first(), false)]?.value == samples[rows.first()])
                }
            }
        }
    }
}
