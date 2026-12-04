package app.uniclipboard.engine

import android.app.Activity
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.view.FrameMetrics
import android.view.Window
import org.json.JSONObject
import java.lang.ref.WeakReference
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.round

/**
 * In-process Android smoothness monitor backed by Window.OnFrameMetricsAvailableListener
 * (API 24+, zero extra dependencies). Adapts to the active display refresh rate (60/90/120Hz)
 * and records overall + per-screen janky/frozen frames, Hitch Time Ratio (ms/s), and bounded
 * P95/P99 frame durations using the same JSON schema as iOS SmoothnessMonitor.swift.
 */
internal class AndroidSmoothnessMonitor {
  companion object {
    private const val MAX_SAMPLE_RING = 512
    private const val FROZEN_THRESHOLD_MS = 700.0
    private const val JANK_GRACE_MULTIPLIER = 1.15
  }

  private class Bucket {
    var totalFrames: Int = 0
    var jankyFrames: Int = 0
    var frozenFrames: Int = 0
    var hitchMs: Double = 0.0
    var elapsedSeconds: Double = 0.0
    var maxFrameMs: Double = 0.0
    val samples = ArrayList<Double>(MAX_SAMPLE_RING)
    var sampleCursor: Int = 0

    fun record(frameMs: Double, budgetMs: Double) {
      totalFrames += 1
      elapsedSeconds += max(frameMs, budgetMs) / 1000.0
      if (frameMs > maxFrameMs) {
        maxFrameMs = frameMs
      }
      if (frameMs > budgetMs * JANK_GRACE_MULTIPLIER) {
        jankyFrames += 1
        hitchMs += max(0.0, frameMs - budgetMs)
      }
      if (frameMs > FROZEN_THRESHOLD_MS) {
        frozenFrames += 1
      }
      if (samples.size < MAX_SAMPLE_RING) {
        samples.add(frameMs)
      } else {
        samples[sampleCursor] = frameMs
        sampleCursor = (sampleCursor + 1) % MAX_SAMPLE_RING
      }
    }

    fun toJson(): JSONObject {
      val sorted = samples.sorted()
      fun percentile(p: Double): Double {
        if (sorted.isEmpty()) return 0.0
        val idx = (ceil(sorted.size * p).toInt() - 1).coerceIn(0, sorted.lastIndex)
        return round(sorted[idx] * 100.0) / 100.0
      }
      val jankyPct = if (totalFrames > 0) round((jankyFrames.toDouble() / totalFrames) * 10000.0) / 100.0 else 0.0
      val hitchRatio = if (elapsedSeconds > 0.0) round((hitchMs / elapsedSeconds) * 100.0) / 100.0 else 0.0
      return JSONObject().apply {
        put("total_frames", totalFrames)
        put("janky_frames", jankyFrames)
        put("janky_pct", jankyPct)
        put("frozen_frames", frozenFrames)
        put("hitch_ms", round(hitchMs * 100.0) / 100.0)
        put("elapsed_seconds", round(elapsedSeconds * 100.0) / 100.0)
        put("hitch_time_ratio_ms_per_sec", hitchRatio)
        put("p95_ms", percentile(0.95))
        put("p99_ms", percentile(0.99))
        put("max_frame_ms", round(maxFrameMs * 100.0) / 100.0)
      }
    }
  }

  private val lock = Any()
  private var attachedWindowRef: WeakReference<Window>? = null
  private var handlerThread: HandlerThread? = null
  private var listener: Window.OnFrameMetricsAvailableListener? = null
  private var refreshRateHz: Double = 60.0
  private var currentScreen: String = "Main"
  private var overall = Bucket()
  private val screens = LinkedHashMap<String, Bucket>()

  fun ensureAttached(activity: Activity?) {
    if (activity == null || Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return
    val window = activity.window ?: return
    val hz = resolveRefreshRate(activity)
    synchronized(lock) {
      refreshRateHz = hz
      if (attachedWindowRef?.get() === window && listener != null) return
      detachLocked()

      val thread = HandlerThread("unic-frame-metrics").apply { start() }
      val handler = Handler(thread.looper)
      val frameListener = Window.OnFrameMetricsAvailableListener { _, frameMetrics, _ ->
        val firstDraw = frameMetrics.getMetric(FrameMetrics.FIRST_DRAW_FRAME)
        if (firstDraw == 1L) return@OnFrameMetricsAvailableListener
        val totalNs = frameMetrics.getMetric(FrameMetrics.TOTAL_DURATION)
        if (totalNs <= 0L) return@OnFrameMetricsAvailableListener
        val frameMs = totalNs / 1_000_000.0
        if (frameMs <= 0.0 || frameMs > 60_000.0) return@OnFrameMetricsAvailableListener

        synchronized(lock) {
          val budgetMs = 1000.0 / refreshRateHz
          overall.record(frameMs, budgetMs)
          val bucket = screens.getOrPut(currentScreen) { Bucket() }
          bucket.record(frameMs, budgetMs)
        }
      }
      try {
        window.addOnFrameMetricsAvailableListener(frameListener, handler)
        attachedWindowRef = WeakReference(window)
        handlerThread = thread
        listener = frameListener
      } catch (_: Throwable) {
        thread.quitSafely()
      }
    }
  }

  fun setScreen(screen: String, activity: Activity?) {
    ensureAttached(activity)
    val normalized = screen.trim()
    if (normalized.isEmpty()) return
    synchronized(lock) {
      currentScreen = normalized.take(64)
    }
  }

  fun reset() {
    synchronized(lock) {
      overall = Bucket()
      screens.clear()
    }
  }

  fun stop() {
    synchronized(lock) {
      detachLocked()
    }
  }

  fun snapshotJson(activity: Activity?): String {
    ensureAttached(activity)
    synchronized(lock) {
      val budgetMs = round((1000.0 / refreshRateHz) * 100.0) / 100.0
      val screenJson = JSONObject()
      for ((name, bucket) in screens) {
        screenJson.put(name, bucket.toJson())
      }
      return JSONObject().apply {
        put("platform", "android")
        put("active_screen", currentScreen)
        put("refresh_rate_hz", round(refreshRateHz * 100.0) / 100.0)
        put("frame_budget_ms", budgetMs)
        put("overall", overall.toJson())
        put("screens", screenJson)
      }.toString()
    }
  }

  private fun detachLocked() {
    val win = attachedWindowRef?.get()
    val l = listener
    if (win != null && l != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
      try {
        win.removeOnFrameMetricsAvailableListener(l)
      } catch (_: Throwable) {
      }
    }
    attachedWindowRef = null
    listener = null
    handlerThread?.quitSafely()
    handlerThread = null
  }

  @Suppress("DEPRECATION")
  private fun resolveRefreshRate(activity: Activity): Double {
    val hz = try {
      if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
        activity.display?.refreshRate
      } else {
        activity.windowManager?.defaultDisplay?.refreshRate
      }
    } catch (_: Throwable) {
      null
    }
    return if (hz != null && hz.isFinite() && hz >= 30f && hz <= 240f) hz.toDouble() else 60.0
  }
}
