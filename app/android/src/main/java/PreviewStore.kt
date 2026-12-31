package app.uniclipboard.engine

import androidx.compose.runtime.mutableStateMapOf
import kotlinx.coroutines.*

internal data class PreviewKey(val row: Entry, val full: Boolean, val thumbnail: Layout? = null)
internal data class PreviewResult(val value: Preview?)

// UI-thread subscriptions may outlive a stopped Activity's frames. Keep the counts
// for still-mounted overlays, but release thumbnails and work until reconnect.
internal class PreviewStore(
    private val scope: CoroutineScope,
    private val load: suspend (PreviewKey) -> Preview,
) {
    private val values = mutableStateMapOf<PreviewKey, PreviewResult>()
    val results: Map<PreviewKey, PreviewResult> get() = values
    private val observers = mutableMapOf<PreviewKey, Int>()
    private val jobs = mutableMapOf<PreviewKey, Job>()
    private var active = false

    fun start() {
        if (active) return
        active = true
        for (key in observers.keys) if (key !in values) request(key)
    }

    fun stop() {
        active = false
        jobs.values.forEach { it.cancel() }
        jobs.clear()
        // The word picker owns an in-progress selection in this text. Reloading
        // it would reset the tokenization while the selection stays mounted.
        values.keys.removeAll { !it.full || !it.row.text }
    }

    private fun request(key: PreviewKey) {
        jobs[key] = scope.launch {
            val preview = try {
                load(key)
            } catch (error: Exception) {
                ensureActive()
                null
            }
            ensureActive()
            values[key] = PreviewResult(preview)
        }
    }

    fun observe(action: HomeAction.Observe) {
        val key = action.key
        val count = observers.getOrDefault(key, 0)
        if (action.visible) {
            observers[key] = count + 1
            if (active && count == 0) request(key)
        } else if (count > 1) {
            observers[key] = count - 1
        } else {
            observers.remove(key)
            jobs.remove(key)?.cancel()
            values.remove(key)
        }
    }
}
