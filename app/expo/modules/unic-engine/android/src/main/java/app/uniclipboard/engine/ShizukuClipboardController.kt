package app.uniclipboard.engine

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Binder
import android.os.Build
import android.os.DeadObjectException
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.Settings
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import rikka.shizuku.Shizuku
import java.io.File
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Manages the `shizuku` background clipboard mode off the main UI thread.
 *
 * Hardening for long-running reliability:
 * - All Binder IPC (`bindUserService`, `getPrimaryClipStamp`, `getPrimaryClipJson`,
 *   `copyPrimaryClipToFile`, `setPrimaryClipText`) runs on a dedicated `HandlerThread`, never
 *   blocking the Android UI thread (prevents ANRs if Shizuku restarts or stalls).
 * - Binding watchdog timeout (10s) prevents `binding = true` from wedging permanently if a bind
 *   callback is dropped; automatic exponential-backoff reconnect on disconnect / `DeadObjectException`.
 * - Screen-aware monitoring pauses polling while screen is off/locked and checks immediately on
 *   screen-on / unlock.
 * - Uses lightweight `getPrimaryClipStamp()` first to avoid copying large clip text on idle ticks.
 */
internal class ShizukuClipboardController(
  private val appContext: Context,
  private val onBackgroundClipCaptured: (AndroidClipSnapshot) -> Unit,
  private val onStateChanged: (String) -> Unit,
  private val canReadAutomatically: () -> Boolean,
) {
  companion object {
    private const val TAG = "UnicShizukuClip"
    private const val REQUEST_CODE_PERMISSION = 10086
    private const val ACTIVE_POLL_INTERVAL_MS = 1000L
    private const val IDLE_POLL_INTERVAL_MS = 2000L
    private const val IDLE_BACKOFF_AFTER_MS = 30_000L
    private const val BIND_STALE_TIMEOUT_MS = 10_000L
    private const val CONNECT_WAIT_SECONDS = 3L
    private const val INITIAL_RECONNECT_BACKOFF_MS = 1000L
    private const val MAX_RECONNECT_BACKOFF_MS = 30_000L
    private const val SHIZUKU_PACKAGE = "moe.shizuku.privileged.api"
    private const val SHIZUKU_LAUNCHER_ACTIVITY = "moe.shizuku.manager.MainActivity"
    private const val SHIZUKU_SETUP_URL = "https://shizuku.rikka.app/guide/setup/"
  }

  private val workerThread = HandlerThread("unic-shizuku-worker").apply {
    isDaemon = true
    start()
  }
  private val workerHandler = Handler(workerThread.looper)

  private val callerToken = Binder()
  private val stateLock = Any()

  @Volatile private var clipboardService: IClipboardUserService? = null
  @Volatile private var serviceConnected = false
  @Volatile private var connectionLatch = CountDownLatch(1)
  @Volatile private var binding = false
  @Volatile private var bindingStartedAtMs = 0L
  @Volatile private var reconnectBackoffMs = INITIAL_RECONNECT_BACKOFF_MS

  @Volatile private var monitoringDesired = false
  @Volatile private var screenInteractive = true
  @Volatile private var appInForeground = true
  @Volatile private var cachedHasPermission = false
  @Volatile private var cachedBgRestricted = false
  @Volatile private var listenersRegistered = false
  @Volatile private var notifiedUnavailable = false

  private var lastStamp = ""
  private var lastSnapshotJson = ""
  private var lastWrittenVersion: String? = null
  private var lastClipChangeElapsedMs = SystemClock.elapsedRealtime()

  private val userServiceArgs: Shizuku.UserServiceArgs by lazy {
    Shizuku.UserServiceArgs(
      ComponentName(appContext.packageName, ClipboardUserService::class.java.name)
    )
      .daemon(false)
      .processNameSuffix("clipboard")
      .debuggable(BuildConfig.DEBUG)
      .version(8)
  }

  private val bindWatchdogRunnable: Runnable = Runnable {
    val timedOutMs = synchronized(stateLock) {
      if (!binding || clipboardService != null) return@Runnable
      val elapsed = SystemClock.elapsedRealtime() - bindingStartedAtMs
      binding = false
      bindingStartedAtMs = 0L
      connectionLatch.countDown()
      elapsed
    }
    Log.w(TAG, "Shizuku bindUserService watchdog timed out after ${timedOutMs}ms; unbinding")
    try {
      Shizuku.unbindUserService(userServiceArgs, serviceConnection, true)
    } catch (_: Exception) {
    }
    if (monitoringDesired && hasPermission()) {
      scheduleReconnect()
    }
  }

  private val serviceConnection: ServiceConnection = object : ServiceConnection {
    override fun onServiceConnected(name: ComponentName?, binder: IBinder?) {
      workerHandler.removeCallbacks(bindWatchdogRunnable)
      val iface = binder?.let(IClipboardUserService.Stub::asInterface)
      synchronized(stateLock) {
        binding = false
        bindingStartedAtMs = 0L
        clipboardService = iface
        serviceConnected = iface != null
        reconnectBackoffMs = INITIAL_RECONNECT_BACKOFF_MS
        connectionLatch.countDown()
      }
      Log.i(
        TAG,
        "ClipboardUserService connected (component=${name?.flattenToShortString()}, hasInterface=${iface != null}, monitoringDesired=$monitoringDesired)",
      )
      workerHandler.post {
        try {
          iface?.init(callerToken)
        } catch (error: Exception) {
          Log.w(TAG, "ClipboardUserService init failed: ${error.javaClass.simpleName}")
        }
        if (monitoringDesired) {
          seedBaselineFromService(iface)
          reconcilePollLoop(immediate = false)
        }
      }
      onStateChanged("connected")
    }

    override fun onServiceDisconnected(name: ComponentName?) {
      workerHandler.removeCallbacks(bindWatchdogRunnable)
      synchronized(stateLock) {
        binding = false
        bindingStartedAtMs = 0L
        clipboardService = null
        serviceConnected = false
      }
      Log.w(
        TAG,
        "ClipboardUserService disconnected (component=${name?.flattenToShortString()}, monitoringDesired=$monitoringDesired)",
      )
      onStateChanged("disconnected")
      if (monitoringDesired && hasPermission()) {
        scheduleReconnect()
      }
    }
  }

  private val permissionListener = Shizuku.OnRequestPermissionResultListener { requestCode, result ->
    if (requestCode == REQUEST_CODE_PERMISSION) {
      val granted = result == PackageManager.PERMISSION_GRANTED
      cachedHasPermission = granted
      Log.i(TAG, "Shizuku permission result: granted=$granted (monitoringDesired=$monitoringDesired)")
      if (granted) {
        workerHandler.post { bindUserServiceInternal() }
      }
      onStateChanged(if (granted) "authorized" else "denied")
    }
  }

  private val binderReceivedListener = Shizuku.OnBinderReceivedListener {
    synchronized(stateLock) {
      reconnectBackoffMs = INITIAL_RECONNECT_BACKOFF_MS
    }
    notifiedUnavailable = false
    val uid = runCatching { Shizuku.getUid() }.getOrDefault(-1)
    val version = runCatching { Shizuku.getVersion() }.getOrDefault(-1)
    val granted = hasPermission()
    Log.i(
      TAG,
      "Shizuku binder received (uid=$uid, version=$version, hasPermission=$granted, monitoringDesired=$monitoringDesired)",
    )
    if (granted) {
      workerHandler.post { bindUserServiceInternal() }
    }
    onStateChanged("available")
  }

  private val binderDeadListener = Shizuku.OnBinderDeadListener {
    workerHandler.removeCallbacks(bindWatchdogRunnable)
    workerHandler.removeCallbacks(pollRunnable)
    workerHandler.removeCallbacks(reconnectRunnable)
    val wasConnected = synchronized(stateLock) {
      val prev = serviceConnected || clipboardService != null
      clipboardService = null
      serviceConnected = false
      binding = false
      bindingStartedAtMs = 0L
      connectionLatch.countDown()
      prev
    }
    cachedHasPermission = false
    notifiedUnavailable = true
    Log.w(TAG, "Shizuku binder died (wasConnected=$wasConnected, monitoringDesired=$monitoringDesired)")
    onStateChanged("unavailable")
  }

  private val reconnectRunnable = Runnable {
    if (!monitoringDesired) return@Runnable
    if (clipboardService == null && hasPermission()) {
      Log.i(TAG, "Attempting scheduled Shizuku user service reconnect")
      bindUserServiceInternal()
    }
  }

  private val pollRunnable = object : Runnable {
    override fun run() {
      if (!shouldRunPollTick()) return
      if (!canReadAutomatically()) {
        scheduleNextPoll()
        return
      }
      val service = clipboardService
      if (service == null) {
        // Avoid spin-polling while disconnected or unauthorized; reconnect/binder listeners will resume.
        if (hasPermission()) {
          bindUserServiceInternal()
        }
        return
      }

      try {
        val stamp = service.primaryClipStamp.orEmpty()
        val shouldFetchFull = stamp.isEmpty() || stamp != lastStamp
        if (shouldFetchFull) {
          val json = service.primaryClipJson.orEmpty()
          if (stamp.isNotEmpty()) lastStamp = stamp
          if (json.isNotEmpty() && json != lastSnapshotJson) {
            lastSnapshotJson = json
            lastClipChangeElapsedMs = SystemClock.elapsedRealtime()
            dispatchSnapshot(service, json)
          }
        }
      } catch (_: DeadObjectException) {
        Log.w(TAG, "Shizuku user service binder died during poll; rebinding")
        synchronized(stateLock) {
          clipboardService = null
          serviceConnected = false
          binding = false
          bindingStartedAtMs = 0L
        }
        onStateChanged("disconnected")
        if (hasPermission()) {
          scheduleReconnect()
        }
        return
      } catch (error: Exception) {
        Log.w(TAG, "Shizuku poll error: ${error.javaClass.simpleName}")
      }

      scheduleNextPoll()
    }
  }

  @Synchronized
  fun registerListeners() {
    if (listenersRegistered) return
    listenersRegistered = true
    try {
      Shizuku.addRequestPermissionResultListener(permissionListener)
      Shizuku.addBinderReceivedListenerSticky(binderReceivedListener)
      Shizuku.addBinderDeadListener(binderDeadListener)
      Log.i(TAG, "Registered Shizuku listeners (binderAvailable=${isAvailable()})")
    } catch (error: Exception) {
      Log.w(TAG, "Failed to register Shizuku listeners: ${error.javaClass.simpleName}")
    }
  }

  fun isAvailable(): Boolean = try {
    Shizuku.pingBinder()
  } catch (_: Exception) {
    false
  }

  fun hasPermission(): Boolean {
    val granted = try {
      isAvailable() && Shizuku.checkSelfPermission() == PackageManager.PERMISSION_GRANTED
    } catch (_: Exception) {
      false
    }
    cachedHasPermission = granted
    return granted
  }

  fun isBackgroundClipboardRestricted(): Boolean {
    val restricted = try {
      val developmentMiui =
        Build.MANUFACTURER.equals("Xiaomi", ignoreCase = true) &&
          Build.VERSION.INCREMENTAL.endsWith(".DEV", ignoreCase = true)
      if (!developmentMiui) {
        false
      } else {
        Settings.Secure.getInt(
          appContext.contentResolver,
          "mi_lab_ai_clipboard_enable",
          1,
        ) == 1
      }
    } catch (_: Exception) {
      false
    }
    cachedBgRestricted = restricted
    return restricted
  }

  fun requestPermission(): Boolean {
    return try {
      if (!isAvailable() || Shizuku.isPreV11()) {
        Log.w(TAG, "Cannot request Shizuku permission (binderAvailable=${isAvailable()})")
        return false
      }
      Log.i(TAG, "Requesting Shizuku permission")
      Shizuku.requestPermission(REQUEST_CODE_PERMISSION)
      true
    } catch (error: Exception) {
      Log.w(TAG, "requestPermission failed: ${error.javaClass.simpleName}")
      false
    }
  }

  fun openShizukuAppOrGuide(): Boolean {
    val appIntent = Intent(Intent.ACTION_MAIN).apply {
      addCategory(Intent.CATEGORY_LAUNCHER)
      setClassName(SHIZUKU_PACKAGE, SHIZUKU_LAUNCHER_ACTIVITY)
      addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    try {
      appContext.startActivity(appIntent)
      return true
    } catch (_: Exception) {
    }
    val webIntent = Intent(Intent.ACTION_VIEW, Uri.parse(SHIZUKU_SETUP_URL)).apply {
      addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    return try {
      appContext.startActivity(webIntent)
      true
    } catch (_: Exception) {
      false
    }
  }

  fun setForegroundState(inForeground: Boolean) {
    appInForeground = inForeground
    workerHandler.post { reconcilePollLoop(immediate = false) }
  }

  fun setScreenInteractive(interactive: Boolean) {
    val becameInteractive = !screenInteractive && interactive
    screenInteractive = interactive
    if (becameInteractive) {
      lastClipChangeElapsedMs = SystemClock.elapsedRealtime()
    }
    workerHandler.post { reconcilePollLoop(immediate = becameInteractive) }
  }

  fun startMonitoring() {
    registerListeners()
    val wasMonitoring = monitoringDesired
    monitoringDesired = true
    workerHandler.post {
      val restricted = isBackgroundClipboardRestricted()
      val available = isAvailable()
      val granted = hasPermission()
      if (!wasMonitoring || !available || !granted) {
        Log.i(
          TAG,
          "startMonitoring (binderAvailable=$available, hasPermission=$granted, bgRestricted=$restricted, screenInteractive=$screenInteractive, inForeground=$appInForeground, connected=$serviceConnected)",
        )
      }
      if (!available) {
        if (!notifiedUnavailable) {
          notifiedUnavailable = true
          Log.w(TAG, "Shizuku binder unavailable when starting monitoring; waiting for binder delivery")
          onStateChanged("unavailable")
        }
        return@post
      }
      notifiedUnavailable = false
      val service = ensureConnectedInternal()
      if (service != null) {
        seedBaselineFromService(service)
      }
      reconcilePollLoop(immediate = false)
    }
  }

  fun stopMonitoring() {
    val wasMonitoring = monitoringDesired
    monitoringDesired = false
    notifiedUnavailable = false
    if (wasMonitoring) {
      Log.i(TAG, "Stopping Shizuku monitoring")
    }
    workerHandler.post {
      workerHandler.removeCallbacks(pollRunnable)
      workerHandler.removeCallbacks(reconnectRunnable)
      workerHandler.removeCallbacks(bindWatchdogRunnable)
      lastStamp = ""
      lastSnapshotJson = ""
    }
  }

  fun writeTextSync(
    text: String,
    allowWrite: ((String?) -> Boolean)?,
    onWritten: (String?) -> Unit,
  ): Boolean {
    if (!hasPermission()) return false
    val latch = CountDownLatch(1)
    var ok = false
    workerHandler.post {
      try {
        val service = ensureConnectedInternal() ?: return@post
        val expected = if (allowWrite == null || !canReadAutomatically()) null else service.primaryClipVersion
        if (allowWrite != null && !allowWrite(expected)) return@post
        val result = service.setPrimaryClipText(text, expected) ?: return@post
        if (result == CLIPBOARD_WRITE_CONFLICT) {
          allowWrite?.invoke(null)
          return@post
        }
        lastWrittenVersion = result.takeIf { it.isNotEmpty() }
        onWritten(lastWrittenVersion)
        ok = true
      } catch (_: DeadObjectException) {
        synchronized(stateLock) {
          clipboardService = null
          serviceConnected = false
        }
      } catch (_: Exception) {
      } finally {
        latch.countDown()
      }
    }
    try {
      latch.await(CONNECT_WAIT_SECONDS + 1, TimeUnit.SECONDS)
    } catch (_: InterruptedException) {
    }
    return ok
  }

  fun writeImageUriSync(
    contentUri: Uri,
    mimeType: String,
    allowWrite: ((String?) -> Boolean)?,
    onWritten: (String?) -> Unit,
  ): Boolean {
    if (!hasPermission()) return false
    val latch = CountDownLatch(1)
    var ok = false
    workerHandler.post {
      try {
        val service = ensureConnectedInternal() ?: return@post
        val expected = if (allowWrite == null || !canReadAutomatically()) null else service.primaryClipVersion
        if (allowWrite != null && !allowWrite(expected)) return@post
        val result = service.setPrimaryClipUri(contentUri.toString(), mimeType, expected) ?: return@post
        if (result == CLIPBOARD_WRITE_CONFLICT) {
          allowWrite?.invoke(null)
          return@post
        }
        lastWrittenVersion = result.takeIf { it.isNotEmpty() }
        onWritten(lastWrittenVersion)
        ok = true
      } catch (_: DeadObjectException) {
        synchronized(stateLock) {
          clipboardService = null
          serviceConnected = false
        }
      } catch (_: Exception) {
      } finally {
        latch.countDown()
      }
    }
    try {
      latch.await(CONNECT_WAIT_SECONDS + 1, TimeUnit.SECONDS)
    } catch (_: InterruptedException) {
    }
    return ok
  }

  fun resolveBackgroundClipboardRestrictionSync(): Boolean {
    if (!hasPermission()) return false
    val latch = CountDownLatch(1)
    var ok = false
    workerHandler.post {
      try {
        ok = ensureConnectedInternal()?.resolveBackgroundClipboardRestriction() == true
      } catch (_: Exception) {
      } finally {
        latch.countDown()
      }
    }
    try {
      latch.await(CONNECT_WAIT_SECONDS + 1, TimeUnit.SECONDS)
    } catch (_: InterruptedException) {
    }
    return ok
  }

  fun shutdown() {
    stopMonitoring()
    workerHandler.post { unbindUserServiceInternal() }
    if (listenersRegistered) {
      listenersRegistered = false
      try {
        Shizuku.removeRequestPermissionResultListener(permissionListener)
        Shizuku.removeBinderReceivedListener(binderReceivedListener)
        Shizuku.removeBinderDeadListener(binderDeadListener)
      } catch (_: Exception) {
      }
    }
  }

  private fun shouldRunPollTick(): Boolean =
    monitoringDesired && screenInteractive && !appInForeground

  fun isMonitoringActive(): Boolean =
    shouldRunPollTick() &&
      !cachedBgRestricted &&
      cachedHasPermission &&
      serviceConnected

  private fun currentPollIntervalMs(): Long {
    val idleMs = SystemClock.elapsedRealtime() - lastClipChangeElapsedMs
    return if (idleMs >= IDLE_BACKOFF_AFTER_MS) IDLE_POLL_INTERVAL_MS else ACTIVE_POLL_INTERVAL_MS
  }

  private fun reconcilePollLoop(immediate: Boolean) {
    workerHandler.removeCallbacks(pollRunnable)
    if (!shouldRunPollTick()) return
    if (clipboardService == null) {
      if (hasPermission()) {
        bindUserServiceInternal()
      }
      return
    }
    workerHandler.postDelayed(pollRunnable, if (immediate) 150L else currentPollIntervalMs())
  }

  private fun scheduleNextPoll() {
    if (shouldRunPollTick() && clipboardService != null) {
      workerHandler.postDelayed(pollRunnable, currentPollIntervalMs())
    }
  }

  private fun scheduleReconnect() {
    val delay = synchronized(stateLock) {
      val current = reconnectBackoffMs
      reconnectBackoffMs = (reconnectBackoffMs * 2).coerceAtMost(MAX_RECONNECT_BACKOFF_MS)
      current
    }
    Log.i(TAG, "Scheduling Shizuku user service reconnect in ${delay}ms")
    workerHandler.removeCallbacks(reconnectRunnable)
    workerHandler.postDelayed(reconnectRunnable, delay)
  }

  private fun bindUserServiceInternal() {
    val shouldBind = synchronized(stateLock) {
      if (clipboardService != null || !hasPermission()) return
      val now = SystemClock.elapsedRealtime()
      if (binding) {
        if (now - bindingStartedAtMs < BIND_STALE_TIMEOUT_MS) {
          return
        }
        Log.w(TAG, "Shizuku bindUserService timed out after ${now - bindingStartedAtMs}ms; resetting")
        binding = false
        try {
          Shizuku.unbindUserService(userServiceArgs, serviceConnection, true)
        } catch (_: Exception) {
        }
      }
      binding = true
      bindingStartedAtMs = now
      connectionLatch = CountDownLatch(1)
      true
    }
    if (!shouldBind) return
    Log.i(TAG, "Binding ClipboardUserService (version=8)")
    workerHandler.removeCallbacks(bindWatchdogRunnable)
    workerHandler.postDelayed(bindWatchdogRunnable, BIND_STALE_TIMEOUT_MS)
    try {
      Shizuku.bindUserService(userServiceArgs, serviceConnection)
    } catch (error: Exception) {
      workerHandler.removeCallbacks(bindWatchdogRunnable)
      Log.w(TAG, "Shizuku bindUserService failed: ${error.javaClass.simpleName}")
      synchronized(stateLock) {
        binding = false
        bindingStartedAtMs = 0L
        connectionLatch.countDown()
      }
      if (monitoringDesired && hasPermission()) scheduleReconnect()
    }
  }

  private fun ensureConnectedInternal(): IClipboardUserService? {
    clipboardService?.let { return it }
    if (!hasPermission()) return null
    bindUserServiceInternal()
    val latch = synchronized(stateLock) { connectionLatch }
    try {
      latch.await(CONNECT_WAIT_SECONDS, TimeUnit.SECONDS)
    } catch (_: InterruptedException) {
    }
    return clipboardService
  }

  private fun unbindUserServiceInternal() {
    workerHandler.removeCallbacks(bindWatchdogRunnable)
    val active = synchronized(stateLock) {
      val wasBound = clipboardService != null || binding
      clipboardService = null
      serviceConnected = false
      binding = false
      bindingStartedAtMs = 0L
      wasBound
    }
    if (!active) return
    Log.i(TAG, "Unbinding ClipboardUserService")
    try {
      Shizuku.unbindUserService(userServiceArgs, serviceConnection, true)
    } catch (_: Exception) {
    }
  }

  private fun seedBaselineFromService(service: IClipboardUserService?) {
    if (service == null || !canReadAutomatically()) return
    try {
      lastStamp = service.primaryClipStamp.orEmpty()
      lastSnapshotJson = service.primaryClipJson.orEmpty()
    } catch (_: Exception) {
    }
  }

  private fun dispatchSnapshot(service: IClipboardUserService, json: String) {
    val obj = try {
      JSONObject(json)
    } catch (_: Exception) {
      return
    }
    val version = obj.optString("version").takeIf { it.isNotEmpty() }
    if (version != null && version == lastWrittenVersion) return
    val type = obj.optString("type", "")
    Log.d(TAG, "Captured background clipboard via Shizuku (type=$type)")
    when (type) {
      "text" -> {
        val text = obj.optString("content", "")
        val html = obj.optString("html", "")
        if (text.isNotEmpty() && !text.trim().startsWith("unic-pair:")) {
          onBackgroundClipCaptured(AndroidClipSnapshot.Text(text, html, version))
        }
      }
      "image" -> {
        val listed = obj.optJSONArray("mimeTypes") ?: JSONArray().put(obj.optString("mimeType", ""))
        val mimes = (0 until listed.length()).map { listed.optString(it) }
          .filter { it.startsWith("image/", ignoreCase = true) }
        if (mimes.isEmpty()) return
        val mime = mimes.first().lowercase()
        val ext = when {
          mime.contains("jpeg") || mime.contains("jpg") -> "jpg"
          mime.contains("gif") -> "gif"
          mime.contains("webp") -> "webp"
          mime.contains("heic") -> "heic"
          mime.contains("heif") -> "heif"
          mime.contains("tiff") -> "tiff"
          else -> "png"
        }
        val dir = File(appContext.cacheDir, "unic-shizuku-clip").apply { mkdirs() }
        val dest = File(dir, "clip_${UUID.randomUUID()}.$ext")
        val copyStatus = try {
          ParcelFileDescriptor.open(
            dest,
            ParcelFileDescriptor.MODE_CREATE or ParcelFileDescriptor.MODE_TRUNCATE or
              ParcelFileDescriptor.MODE_READ_WRITE,
          ).use { pfd ->
            service.copyPrimaryClipToFile(pfd, version.orEmpty())
          }
        } catch (error: Exception) {
          Log.w(TAG, "Shizuku copyPrimaryClipToFile threw ${error.javaClass.simpleName}")
          "unavailable"
        }
        if (copyStatus == "ok" && dest.length() > 0L) {
          Log.d(TAG, "Staged background image via Shizuku (bytes=${dest.length()}, mime=$mime)")
          onBackgroundClipCaptured(AndroidClipSnapshot.StagedImageFile(dest, mimes, version))
        } else {
          Log.w(TAG, "Shizuku background image stage failed (status=$copyStatus, bytes=${dest.length()})")
          runCatching { dest.delete() }
          val failure = when (copyStatus) {
            "permission_denied", "source_changed", "limit_exceeded", "unsupported", "unavailable" -> copyStatus
            else -> "unavailable"
          }
          Log.w(TAG, "Image capture failed: $failure")
          onStateChanged("capture_failed:$failure")
        }
      }
    }
  }
}
