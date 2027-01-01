package app.uniclipboard.engine

import kotlin.math.ceil

internal data class FrameStats(
    val frames: Long,
    val jankyPercent: Double,
    val hitchMsPerSecond: Double,
    val frozen: Long,
    val p95Ms: Double,
    val p99Ms: Double,
)

internal data class SmoothnessSnapshot(
    val refreshHz: Double? = null,
    val overall: FrameStats? = null,
    val pages: Map<Int, FrameStats> = emptyMap(),
)

internal val HomeUiState.framePage: Int
    get() = when {
        section.page != null -> section.page.title
        section.selectedDevice != null -> R.string.frames_device
        section.tab != AppTab.Home -> section.tab.label
        overlays.detail != null -> R.string.details
        search.active -> R.string.search
        else -> R.string.clipboard
    }

internal class SmoothnessMonitor {
    private var overall = FrameBucket()
    private val pages = linkedMapOf<Int, FrameBucket>()
    private var currentPage = 0
    private var currentBucket: FrameBucket? = null
    private var previous = 0L
    private var rate = 0.0

    fun pause() {
        previous = 0L
    }

    fun reset() {
        pause()
        overall = FrameBucket()
        pages.clear()
        currentBucket = null
    }

    fun frame(timestampNanos: Long, refreshHz: Float, page: Int) {
        rate = refreshHz.toDouble()
        val start = previous
        previous = timestampNanos
        val interval = timestampNanos - start
        if (start == 0L || interval !in 1L until 2_000_000_000L || rate <= 0 || !rate.isFinite()) return
        val duration = interval / 1_000_000.0
        val budget = 1000.0 / rate
        if (currentBucket == null || page != currentPage) {
            currentPage = page
            currentBucket = pages.getOrPut(page) { FrameBucket() }
        }
        overall.record(duration, budget)
        currentBucket?.record(duration, budget)
    }

    fun snapshot() = SmoothnessSnapshot(
        rate.takeIf { it.isFinite() && it > 0 },
        overall.takeIf { it.frames > 0 }?.stats(),
        pages.mapValues { it.value.stats() },
    )
}

private class FrameBucket {
    private val samples = DoubleArray(512)
    var frames = 0L
        private set
    private var janky = 0L
    private var frozen = 0L
    private var elapsed = 0.0
    private var hitch = 0.0

    fun record(duration: Double, budget: Double) {
        samples[(frames % samples.size).toInt()] = duration
        frames++
        elapsed += duration
        if (duration > budget * 1.15) {
            janky++
            hitch += duration - budget
        }
        if (duration > 700) frozen++
    }

    fun stats(): FrameStats {
        val sorted = samples.copyOf(minOf(frames, samples.size.toLong()).toInt()).apply { sort() }
        fun percentile(fraction: Double) = sorted[ceil(sorted.size * fraction).toInt() - 1]
        return FrameStats(frames, 100.0 * janky / frames, 1000.0 * hitch / elapsed, frozen,
            percentile(0.95), percentile(0.99))
    }
}
