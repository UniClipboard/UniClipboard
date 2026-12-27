package app.uniclipboard.engine

import android.content.Intent
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.View
import com.facebook.react.ReactActivity
import com.facebook.react.ReactHost
import kotlin.system.exitProcess

/** Releases the Expo UI when a separate Android foreground service owns synchronization. */
class AndroidUiLifecycle(
  private val activity: ReactActivity,
  private val reactHost: () -> ReactHost?,
) {
  private val handler = Handler(Looper.getMainLooper())
  private val pendingActivityResults = mutableSetOf<Int>()
  private val activityToken = Any()
  private var stopped = false
  private var externalLaunchAt = 0L
  private var pendingAuthCallback: Uri? = null
  private var authDeadline = 0L
  private var releasing = false
  private var released = false
  private var recreating = false
  private var deferredIntent = false
  private val release = Runnable(::releaseReact)

  fun onStart() {
    activityStarted()
    handler.removeCallbacks(release)
    stopped = false
    externalLaunchAt = 0L
    externalUiHoldUntil = 0L
    onWindowFocusChanged(activity.hasWindowFocus())
    recreateIfVisible()
  }

  fun onStop() {
    activityStopped()
    stopped = true
    onWindowFocusChanged(false)
    handler.removeCallbacks(release)
    handler.postDelayed(release, RELEASE_DELAY_MS)
  }

  fun onDestroy() {
    onWindowFocusChanged(false)
    handler.removeCallbacks(release)
  }

  fun onWindowFocusChanged(hasFocus: Boolean) {
    if (hasFocus && !stopped) {
      val gained = focusedActivity !== activityToken
      focusedActivity = activityToken
      if (gained) focusGainedListener?.invoke()
    } else if (focusedActivity === activityToken) {
      focusedActivity = null
    }
  }

  fun onExternalActivityStarted(intent: Intent, requestCode: Int) {
    if (Looper.myLooper() != Looper.getMainLooper()) {
      handler.post { onExternalActivityStarted(intent, requestCode) }
      return
    }
    externalLaunchAt = SystemClock.elapsedRealtime()
    if (requestCode >= 0) pendingActivityResults.add(requestCode)
    // The browser authorization verifier is held by the active JavaScript instance.
    val url = intent.data ?: return
    if (intent.action != Intent.ACTION_VIEW || !url.isHierarchical ||
      url.path?.endsWith("/cli/authorize") != true || url.getQueryParameter("code_challenge").isNullOrEmpty()
    ) return
    val redirect = url.getQueryParameter("redirect_uri")?.let(Uri::parse) ?: return
    if (redirect.host != "auth" || redirect.path != "/callback") return
    pendingAuthCallback = redirect
    authDeadline = SystemClock.elapsedRealtime() + AUTH_TIMEOUT_MS
  }

  fun onExternalActivityResult(requestCode: Int) {
    pendingActivityResults.remove(requestCode)
  }

  fun deferIntentUntilRecreated(intent: Intent): Boolean {
    handler.removeCallbacks(release)
    externalUiHoldUntil = 0L
    val expected = pendingAuthCallback
    val actual = intent.data
    if (expected != null && actual != null &&
      expected.scheme == actual.scheme && expected.host == actual.host && expected.path == actual.path
    ) pendingAuthCallback = null
    if (!releasing && !released) return false
    // A newly delivered intent belongs to the recreated Activity's React instance.
    activity.intent = intent
    deferredIntent = true
    return true
  }

  private fun canRelease(): Boolean =
    stopped && backgroundServiceRunning && !windowFocused &&
      !activity.isDestroyed && !activity.isFinishing && !activity.isChangingConfigurations &&
      !deferredIntent && pendingActivityResults.isEmpty()

  private fun remainingExternalHold(): Long {
    val launchDeadline = if (externalLaunchAt == 0L) 0L else externalLaunchAt + EXTERNAL_LAUNCH_MS
    val authHoldDeadline = if (pendingAuthCallback == null) 0L else authDeadline
    return maxOf(externalUiHoldUntil, launchDeadline, authHoldDeadline) - SystemClock.elapsedRealtime()
  }

  private fun releaseReact() {
    if (releasing || released || !canRelease()) return
    if (pendingWork?.check?.invoke() == true) {
      handler.postDelayed(release, RELEASE_DELAY_MS)
      return
    }
    val hold = remainingExternalHold()
    if (hold > 0) {
      handler.postDelayed(release, hold)
      return
    }

    val host = reactHost() ?: return
    val delegate = activity.reactDelegate ?: return
    if (host.currentReactContext == null) return
    releasing = true
    delegate.unloadApp()
    activity.setContentView(View(activity))
    host.destroy("UI released during Android background sync", null) {
      handler.post {
        releasing = false
        released = true
        if (canRelease() && pendingWork?.check?.invoke() != true && remainingExternalHold() <= 0) {
          // The React and native code mappings stay in a live process after instance destruction.
          // Only the UI exits here. Android keeps the task and starts a new UI on the next open.
          exitProcess(0)
        }
        recreateIfVisible()
      }
    }
  }

  private fun recreateIfVisible() {
    if (stopped || !released || recreating || activity.isDestroyed || activity.isFinishing) return
    recreating = true
    activity.recreate()
  }

  companion object {
    private const val RELEASE_DELAY_MS = 750L
    private const val EXTERNAL_LAUNCH_MS = 2_000L
    private const val EXTERNAL_UI_HOLD_MS = 60_000L
    private const val AUTH_TIMEOUT_MS = 5 * 60 * 1000L
    private data class PendingWork(val owner: Any, val check: () -> Boolean)

    @Volatile private var backgroundServiceRunning = false
    @Volatile private var pendingWork: PendingWork? = null
    @Volatile private var externalUiHoldUntil = 0L
    @Volatile private var focusedActivity: Any? = null
    @Volatile private var focusGainedListener: (() -> Unit)? = null

    // Android starts the next Activity before stopping the previous one. Only
    // the last stop takes the app off screen, including Home from the scanner.
    private var startedActivities = 0
    @Volatile private var visibilityListener: ((Boolean) -> Unit)? = null

    internal fun activityStarted(scanner: Boolean = false) {
      startedActivities++
      // MainActivity reports foreground on resume, after capturing share intents.
      if (scanner && startedActivities == 1) visibilityListener?.invoke(true)
    }

    internal fun activityStopped() {
      startedActivities--
      if (startedActivities == 0) visibilityListener?.invoke(false)
    }

    internal fun setVisibilityListener(listener: (Boolean) -> Unit) {
      visibilityListener = listener
    }

    internal fun clearVisibilityListener(listener: (Boolean) -> Unit) {
      if (visibilityListener === listener) visibilityListener = null
    }

    internal val windowFocused: Boolean get() = focusedActivity != null

    internal fun setFocusGainedListener(listener: () -> Unit) {
      focusGainedListener = listener
      if (windowFocused) listener()
    }

    internal fun clearFocusGainedListener(listener: () -> Unit) {
      if (focusGainedListener === listener) focusGainedListener = null
    }

    internal fun setBackgroundServiceRunning(running: Boolean) {
      backgroundServiceRunning = running
    }

    // Permissions launched by the separate sync process bypass Activity.startActivityForResult.
    internal fun holdForExternalUi() {
      externalUiHoldUntil = SystemClock.elapsedRealtime() + EXTERNAL_UI_HOLD_MS
    }

    internal fun setPendingWorkCheck(owner: Any, check: () -> Boolean) {
      pendingWork = PendingWork(owner, check)
    }

    internal fun clearPendingWorkCheck(owner: Any) {
      if (pendingWork?.owner === owner) pendingWork = null
    }
  }
}
