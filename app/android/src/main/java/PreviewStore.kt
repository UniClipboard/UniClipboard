package app.uniclipboard.engine

import androidx.compose.runtime.mutableStateMapOf
import kotlinx.coroutines.*

internal data class PreviewKey(val row: Entry, val full: Boolean, val thumbnail: Layout? = null)
internal data class PreviewResult(val value: Preview?)
internal typealias PreviewLookup = (PreviewKey) -> PreviewResult?

// UI-thread subscriptions may outlive a stopped Activity's frames. Keep the counts
// for still-mounted overlays, but release thumbnails and work until reconnect.
internal class PreviewStore(
    private val scope: CoroutineScope,
    private val cache: PreviewCache? = null,
    private val load: suspend (PreviewKey) -> Preview,
) {
    private val values = mutableStateMapOf<PreviewKey, PreviewResult>()
    val results: Map<PreviewKey, PreviewResult> get() = values
    private val observers = mutableMapOf<PreviewKey, Int>()
    private val jobs = mutableMapOf<PreviewKey, Job>()
    private var active = false

    // Composition may read a hit, but only a committed subscription can take it.
    fun lookup(key: PreviewKey): PreviewResult? {
        values[key]?.let { return it }
        if (!active || key.full) return null
        return cache?.cached(key)?.let(::PreviewResult)
    }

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
        values.keys.removeAll { it !in observers || !it.full || !it.row.text }
    }

    // Only a successful expected-revision tag write proves the content is unchanged.
    // Bridge visible variants until Compose switches keys, never forward an in-flight load.
    fun tagsChanged(before: Entry, after: Entry) {
        values.keys.removeAll { it !in observers }
        if (before.copy(tags = after.tags, revision = after.revision) != after) return
        for (key in observers.keys) {
            if (key.row != before) continue
            val result = values[key] ?: continue
            if (result.value != null) values[key.copy(row = after)] = result
        }
    }

    private fun request(key: PreviewKey) {
        if (key.thumbnail == Layout.Grid) {
            cache?.mountGrid(key)?.let {
                values[key] = PreviewResult(it)
                return
            }
        }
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
            if (active && count == 0 && key !in values) request(key)
        } else if (count > 1) {
            observers[key] = count - 1
        } else {
            observers.remove(key)
            jobs.remove(key)?.cancel()
            val result = values.remove(key)
            if (key.thumbnail == Layout.Grid) cache?.unmountGrid(key, result?.value)
        }
    }
}
