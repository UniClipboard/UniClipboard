package app.uniclipboard.engine

import android.app.Activity
import android.os.Build
import android.os.Process
import android.os.SystemClock
import android.system.Os
import mobile.Mobile
import mobile.Startup
import java.io.File
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit

internal object UnicStartup {
  private val worker = ThreadPoolExecutor(0, 1, 15, TimeUnit.SECONDS, LinkedBlockingQueue())
  private var activitySeen = false // Activity and service lifecycle callbacks run on the main thread.
  private var backgroundEntry = false
  private var nativeEntry: Long? = null // Accessed on worker only.
  private var attempt: Startup? = null
  private var currentKind = "normal"
  private var dataDirectory: String? = null
  private var homeReached = false
  private var backgrounded = false
  private var foregroundEntry: Long? = null

  fun noteBackgroundEntry() {
    if (!activitySeen) backgroundEntry = true
  }

  fun firstActivity(activity: Activity) {
    if (activitySeen) return
    activitySeen = true
    val restored = backgroundEntry
    val started = if (!restored && Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
      Process.getStartUptimeMillis()
    } else {
      SystemClock.uptimeMillis()
    }
    val override = runCatching { mobileLaunchOverride(activity, "UNIC_MOBILE_DATA_DIR") }.getOrNull()
    val context = activity.applicationContext
    worker.execute {
      nativeEntry = started
      if (restored) currentKind = "restore"
      runCatching {
        val directory = override?.let { File(it) } ?: File(context.filesDir, "unic-v2")
        if (directory.isDirectory) begin(directory.canonicalPath)
      }
    }
  }

  fun profileResolved(path: String) {
    worker.execute { begin(path) }
  }

  private fun begin(path: String) {
    val started = nativeEntry ?: return
    if (attempt != null) return
    dataDirectory = path
    startAttempt(path, started)
  }

  private fun startAttempt(path: String, started: Long) {
    attempt = Mobile.beginStartup(path, SystemClock.uptimeMillis() - started)?.also {
      it.setKind(currentKind)
    }
  }

  fun didEnterForeground() {
    val now = SystemClock.uptimeMillis()
    worker.execute { foregroundEntry = now }
  }

  fun resumeFocusedHome() {
    worker.execute {
      if (!homeReached || !backgrounded) return@execute
      val started = foregroundEntry ?: return@execute
      val directory = dataDirectory ?: return@execute
      backgrounded = false
      currentKind = "resume"
      startAttempt(directory, started)
      attempt?.setPhase("engine")
    }
  }

  fun kind(kind: String) {
    worker.execute {
      currentKind = kind
      attempt?.setKind(kind)
    }
  }

  fun phase(phase: String) {
    worker.execute { attempt?.setPhase(phase) }
  }

  fun finish(code: String) {
    worker.execute {
      if (code.isEmpty()) homeReached = true
      attempt?.finish(code)
    }
  }

  fun cancelOnBackground() {
    worker.execute {
      backgrounded = true
      foregroundEntry = null
      if (currentKind != "setup" && currentKind != "migration") attempt?.finish("cancelled")
    }
  }
}

internal fun mobileLaunchOverride(activity: Activity?, key: String): String? {
  val fromIntent = activity?.intent?.getStringExtra(key)?.trim()
  if (!fromIntent.isNullOrEmpty()) return fromIntent
  val fromEnv = Os.getenv(key)?.trim()
  return fromEnv?.takeIf { it.isNotEmpty() }
}
