package app.uniclipboard.engine

import android.Manifest
import android.app.KeyguardManager
import android.content.BroadcastReceiver
import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentResolver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Bitmap
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.OpenableColumns
import android.system.Os
import android.util.Log
import androidx.core.content.FileProvider
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.launch
import mobile.AndroidNetworkInterfaces
import mobile.CancelToken
import mobile.Engine
import mobile.HostSink
import mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.Inet4Address
import java.net.NetworkInterface
import java.net.SocketException
import java.security.MessageDigest
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

internal interface UnicEngineUiListener {
  fun onEngineEvent(eventJSON: String)
  fun onEngineResync(reason: String)
  fun onBackgroundSyncStateChanged(reason: String)
}


/**
 * Process-scoped owner of the in-process Go Engine, network callbacks, system clipboard observer,
 * and all three Android background clipboard access modes (`overlay-polling`, `overlay-event`,
 * `shizuku`).
 *
 * Ownership model:
 * - Retained by the UI ([UnicEngineModule]) while mounted AND by [BackgroundSyncService] while
 *   running.
 * - Destroying the Activity or JS bridge detaches the UI listener without stopping
 *   [BackgroundSyncService] or shutting down the Go Engine.
 * - System `START_STICKY` or `BOOT_COMPLETED` recovery can bootstrap the Go Engine natively via
 *   [ensureHeadlessEngineStarted] without requiring JS to be alive.
 */
internal object UnicEngineHost {
  private const val TAG = "UnicEngineHost"

  private data class ManualImageRead(val version: String, val fingerprint: String)

  private class ClipboardCaptureFailure(val code: String, message: String) :
    IllegalStateException(JSONObject().put("code", code).put("message", message).toString())

  val engineExecutor = Executors.newSingleThreadExecutor { runnable ->
    Thread(runnable, "unic-engine-worker").apply { isDaemon = true }
  }
  val engineDispatcher = engineExecutor.asCoroutineDispatcher()
  val engineScope = CoroutineScope(SupervisorJob() + engineDispatcher)
  private val mainHandler = Handler(Looper.getMainLooper())

  private val androidNetworkInterfaces = AndroidNetworkInterfaces {
    val byName = LinkedHashMap<String, JSONObject>()
    val interfaces = try {
      NetworkInterface.getNetworkInterfaces()?.toList().orEmpty()
    } catch (_: Exception) {
      emptyList()
    }
    for (iface in interfaces) {
      val name = runCatching { iface.name }.getOrNull()?.trim().orEmpty()
      if (name.isEmpty()) continue
      val addresses = runCatching {
        iface.interfaceAddresses.mapNotNull { address ->
          val host = address.address?.hostAddress?.substringBefore('%') ?: return@mapNotNull null
          val prefix = address.networkPrefixLength.toInt().let { p ->
            if (p in 0..128) p else if (address.address is Inet4Address) 32 else 128
          }
          "$host/$prefix"
        }
      }.getOrDefault(emptyList())
      val up = runCatching { iface.isUp }.getOrDefault(addresses.isNotEmpty())
      val loopback = runCatching { iface.isLoopback }.getOrDefault(name == "lo")
      val mtu = runCatching { iface.mtu }.getOrDefault(1500).let { if (it > 0) it else 1500 }
      val index = runCatching { iface.index }.getOrDefault(0)
      byName[name] = JSONObject()
        .put("name", name)
        .put("index", index)
        .put("mtu", mtu)
        .put("up", up)
        .put("loopback", loopback)
        .put("addresses", JSONArray(addresses))
    }
    // Supplement from ConnectivityManager.LinkProperties because Android 11+ SELinux
    // can restrict NetworkInterface queries (e.g. getMTU/isUp) for app UIDs.
    val cm = appContext?.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
    if (cm != null) {
      @Suppress("DEPRECATION")
      val networks = runCatching { cm.allNetworks.toList() }.getOrDefault(emptyList())
      for (network in networks) {
        val lp = runCatching { cm.getLinkProperties(network) }.getOrNull() ?: continue
        val name = lp.interfaceName?.trim().orEmpty()
        if (name.isEmpty()) continue
        val lpAddrs = lp.linkAddresses.mapNotNull { la ->
          val host = la.address?.hostAddress?.substringBefore('%') ?: return@mapNotNull null
          "$host/${la.prefixLength}"
        }
        if (lpAddrs.isEmpty()) continue
        val existing = byName[name]
        val existingAddrs = existing?.optJSONArray("addresses")
        if (existing == null || existingAddrs == null || existingAddrs.length() == 0) {
          val mtu = lp.mtu
          byName[name] = JSONObject()
            .put("name", name)
            .put("index", existing?.optInt("index", 0) ?: 0)
            .put("mtu", if (mtu > 0) mtu else 1500)
            .put("up", true)
            .put("loopback", false)
            .put("addresses", JSONArray(lpAddrs))
        }
        val caps = runCatching { cm.getNetworkCapabilities(network) }.getOrNull()
        if (caps != null && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
          (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))
        ) {
          val link = byName.getValue(name)
          if (link.optInt("index") <= 0) {
            link.put("index", runCatching { Os.if_nametoindex(name) }.getOrDefault(0))
          }
          link.put("lan_addresses", JSONArray(lpAddrs))
        }
      }
    }
    val snapshot = JSONArray()
    for (entry in byName.values) {
      snapshot.put(entry)
    }
    snapshot.toString()
  }

  @Volatile private var appContext: Context? = null
  @Volatile private var uiListener: UnicEngineUiListener? = null
  @Volatile private var uiAttached: Boolean = false
  @Volatile private var serviceRetained: Boolean = false
  @Volatile var isForeground: Boolean = false
    private set
  @Volatile internal var isEngineSuspended: Boolean = false
    private set
  @Volatile private var hasActivityWindowFocus: Boolean = false

  @Volatile var engine: Engine? = null
    private set

  @Volatile private var overlayController: OverlayClipboardController? = null
  @Volatile private var shizukuController: ShizukuClipboardController? = null
  @Volatile private var resourceCollector: AndroidResourcePowerCollector? = null

  private var networkCallback: ConnectivityManager.NetworkCallback? = null
  private var connectivityManager: ConnectivityManager? = null
  @Volatile private var lastDefaultRouteSignature: String = ""
  private var clipboardManager: ClipboardManager? = null
  private var clipListener: ClipboardManager.OnPrimaryClipChangedListener? = null
  private var screenReceiver: BroadcastReceiver? = null
  private val screenStateLock = Any()

  internal val observation = ClipboardObservation()
  private var lastClipboardWarningAt = 0L
  private var lastClipboardWarning = ""
  private var backgroundFailures = 0
  private var lastObservedFingerprint: String? = null
  private var lastManualImageRead: ManualImageRead? = null
  private var lastAppliedFingerprint: String? = null
  @Volatile private var observedClipboardVersion: String? = null
    set(value) {
      if (value == field) return
      field = value
      if (value != null) appContext?.let { BackgroundSyncPrefs.rememberGeneration(it, value) }
    }
  private var localClipboardChanged = false
  private val shareLock = Any()
  @Volatile private var shareSessionActive = false
  private var stagingShares = 0
  private var baselineAfterShare = false
  private var shareEndedAtMs = 0L
  private var shareReceipts = emptySet<String>()
  @Volatile private var foregroundClipboardNeedsSync = true
  @Volatile private var foregroundClipboardReadRetryUsed = false
  @Volatile private var foregroundClipboardReadRetryPending = false
  // A focus handoff or clipboard notification invalidates an in-flight file conversion,
  // even when both clipboard reads return null.
  private val clipboardChangeGeneration = AtomicLong()
  private val foregroundClipboardReadRetryToken = AtomicLong()
  @Volatile private var failedForegroundClipboardVersion: String? = null
  @Volatile private var foregroundFocusProvider: (() -> Boolean)? = null
  private var resolvedDataDir: String? = null
  private var resolvedCacheDir: String? = null
  private var bgDrainJob: kotlinx.coroutines.Job? = null
  private val heapTrim = SuspendedHeapTrim(engineScope, android.os.SystemClock::elapsedRealtime, Mobile::freeOSMemory)

  @Synchronized
  private fun ensureInitialized(context: Context): Context {
    val app = context.applicationContext
    if (appContext == null) {
      appContext = app
    }
    if (resourceCollector == null) {
      // Android app processes lack a writable default SQLite temp directory.
      Os.setenv("SQLITE_TMPDIR", app.cacheDir.absolutePath, true)
      val collector = AndroidResourcePowerCollector(app)
      resourceCollector = collector
      Mobile.registerHostResourceProvider(collector)
    }
    if (overlayController == null) {
      overlayController = OverlayClipboardController(
        appContext = app,
        canReadAutomatically = { !shareSessionActive },
        observation = observation,
        onBackgroundClipCaptured = { snapshot, generation -> handleBackgroundClipCaptured(app, snapshot, generation) },
        onMonitorStateChanged = {
          onBackgroundMonitorStateChanged(app)
        },
      )
    }
    if (BackgroundSyncPrefs.clipboardAccessMethod(app) == ClipboardAccessMethod.SHIZUKU) {
      shizuku(app)
    }
    SmsCodeReceiver.registerDynamic(app)
    return app
  }

  @Synchronized
  private fun shizuku(app: Context): ShizukuClipboardController =
    shizukuController ?: ShizukuClipboardController(
      appContext = app,
      canReadAutomatically = { !shareSessionActive },
      observation = observation,
      onBackgroundClipCaptured = { snapshot, generation -> handleBackgroundClipCaptured(app, snapshot, generation) },
      onCaptureFailure = { generation ->
        engineScope.launch {
          if (canAcceptBackgroundRead(app, generation) &&
            BackgroundSyncPrefs.clipboardAccessMethod(app) == ClipboardAccessMethod.SHIZUKU
          ) recordBackgroundFailure(app)
        }
      },
      onStateChanged = { state ->
        if (state == "available" || state == "connected") {
          RestartNotifier.cancelShizukuUnavailable(app)
        } else if (state == "unavailable" &&
          !isForeground &&
          isBackgroundSyncPermittedNow(app) &&
          BackgroundSyncPrefs.clipboardAccessMethod(app) == ClipboardAccessMethod.SHIZUKU
        ) {
          RestartNotifier.showShizukuUnavailable(app)
        }
        resourceCollector?.recordStateSnapshot()
        engineScope.launch {
          // The controller already owns retry scheduling after a failed bind.
          if (state != "binding-failed") reconcileBackgroundMonitors(app)
          refreshHostCapabilities(app)
        }
        notifyBackgroundSyncStateChanged(app, "shizuku:$state")
      },
    ).also {
      shizukuController = it
      it.setForegroundState(isForeground)
      synchronized(screenStateLock) {
        it.setScreenInteractive(isScreenInteractive(app))
      }
      it.registerListeners()
    }

  @Synchronized
  fun attachUi(context: Context, listener: UnicEngineUiListener) {
    val app = ensureInitialized(context)
    uiAttached = true
    uiListener = listener
    // Re-register Shizuku listeners if previously unbound.
    shizukuController?.registerListeners()
    engineScope.launch {
      reconcileBackgroundMonitors(app)
    }
  }

  @Synchronized
  fun detachUi(listener: UnicEngineUiListener) {
    if (uiListener !== listener) return
    uiListener = null
    uiAttached = false
    foregroundFocusProvider = null
    hasActivityWindowFocus = false
    isForeground = false
    synchronized(shareLock) { stagingShares = 0 }
    val app = appContext ?: return
    overlayController?.setForegroundState(false)
    shizukuController?.setForegroundState(false)
    resourceCollector?.recordStateSnapshot()
    engineScope.launch {
      if (!uiAttached) setShareSessionActive(false)
      if (!serviceRetained && !BackgroundSyncService.running && !shouldKeepAliveWithoutService(app)) {
        shutdownEngineInternal()
      } else {
        reconcileRuntimeState(app)
        reconcileBackgroundMonitors(app)
        refreshHostCapabilities(app)
      }
    }
  }

  fun retainForService(context: Context) {
    val app = ensureInitialized(context)
    serviceRetained = true
    engineScope.launch {
      reconcileRuntimeState(app)
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
    }
  }

  fun releaseForService(context: Context) {
    val app = ensureInitialized(context)
    serviceRetained = false
    engineScope.launch {
      if (!uiAttached && !shouldKeepAliveWithoutService(app)) {
        shutdownEngineInternal()
      } else {
        reconcileRuntimeState(app)
        reconcileBackgroundMonitors(app)
        refreshHostCapabilities(app)
      }
    }
  }

  fun onServiceRunningChanged(context: Context, running: Boolean) {
    resourceCollector?.recordStateSnapshot()
    val rawApp = appContext ?: context.applicationContext
    if (appContext == null) {
      appContext = rawApp
    }
    engineScope.launch {
      val app = ensureInitialized(rawApp)
      resourceCollector?.onStateTransition(engine)
      reconcileRuntimeState(app)
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
    }
    notifyBackgroundSyncStateChanged(rawApp, if (running) "service_started" else "service_stopped")
  }

  fun notifyBackgroundSyncStateChanged(context: Context, reason: String) {
    if (appContext == null) {
      appContext = context.applicationContext
    }
    uiListener?.onBackgroundSyncStateChanged(reason)
  }

  fun onActivityEntersForeground(context: Context, hasFocusProvider: () -> Boolean) {
    if (!isForeground && BackgroundSyncPrefs.excludeFromRecents(context)) {
      BackgroundSyncRecents.apply(context, null, true)
    }
    foregroundFocusProvider = hasFocusProvider
    if (!isForeground) resetForegroundClipboardReadRetry()
    foregroundClipboardNeedsSync = true
    isForeground = true
    overlayController?.setForegroundState(true)
    shizukuController?.setForegroundState(true)
    resourceCollector?.recordStateSnapshot()
    val rawApp = appContext ?: context.applicationContext
    if (appContext == null) {
      appContext = rawApp
    }
    RestartNotifier.cancelShizukuUnavailable(rawApp)

    if (BackgroundSyncPrefs.isEffectivelyEnabled(rawApp) && BackgroundSyncPrefs.foregroundNotification(rawApp)) {
      runCatching { BackgroundSyncService.start(rawApp) }
    }

    engineScope.launch {
      val app = ensureInitialized(rawApp)
      val eng = engine ?: return@launch
      refreshHostCapabilities(app)
      localClipboardChanged = false
      reconcileRuntimeState(app)
      if (!shareSessionActive && !isEngineSuspended) {
        syncForegroundClipboard(app, eng, hasFocusProvider)
      }
      resourceCollector?.onStateTransition(eng)
      reconcileBackgroundMonitors(app)
    }

    mainHandler.postDelayed({
      engineScope.launch {
        val app = ensureInitialized(rawApp)
        val eng = engine ?: return@launch
        if (!isForeground) return@launch
        syncForegroundClipboard(app, eng, hasFocusProvider)
      }
    }, 150L)
  }

  fun onActivityWindowFocusGained(context: Context, hasFocusProvider: () -> Boolean) {
    clipboardChangeGeneration.incrementAndGet()
    if (!isForeground || !foregroundClipboardNeedsSync) return
    resetForegroundClipboardReadRetry()
    engineScope.launch {
      val app = ensureInitialized(context)
      val eng = engine ?: return@launch
      if (isForeground && foregroundClipboardNeedsSync) {
        syncForegroundClipboard(app, eng, hasFocusProvider)
      }
    }
  }

  private fun resetForegroundClipboardReadRetry() {
    foregroundClipboardReadRetryToken.incrementAndGet()
    foregroundClipboardReadRetryUsed = false
    foregroundClipboardReadRetryPending = false
  }

  fun onActivityEntersBackground(context: Context) {
    clipboardChangeGeneration.incrementAndGet()
    isForeground = false
    hasActivityWindowFocus = false
    overlayController?.setForegroundState(false)
    shizukuController?.setForegroundState(false)
    resourceCollector?.recordStateSnapshot()
    val rawApp = appContext ?: context.applicationContext
    if (appContext == null) {
      appContext = rawApp
    }
    engineScope.launch {
      val app = ensureInitialized(rawApp)
      val eng = engine ?: return@launch
      resourceCollector?.onStateTransition(eng)
      reconcileRuntimeState(app)
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
    }
  }

  /**
   * Initializes or attaches to the singleton Go Engine. Must be called on [engineScope].
   */
  fun initializeEngine(
    context: Context,
    dataDir: String,
    cacheDir: String,
    deviceName: String?,
    derpMapUrl: String? = null,
    hasFocusProvider: () -> Boolean,
  ): String {
    if (!isForeground && BackgroundSyncPrefs.excludeFromRecents(context)) {
      BackgroundSyncRecents.apply(context, null, true)
    }
    foregroundFocusProvider = hasFocusProvider
    val app = ensureInitialized(context)
    resolvedDataDir = dataDir
    resolvedCacheDir = cacheDir
    val resolvedName = deviceName?.trim()?.takeIf { it.isNotEmpty() }
      ?: BackgroundSyncPrefs.deviceName(app)
      ?: (Build.MODEL ?: "Android")
    BackgroundSyncPrefs.setDeviceName(app, resolvedName)

    engine?.let { existing ->
      reconcileRuntimeState(app)
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
      if (isForeground) {
        mainHandler.postDelayed({
          engineScope.launch {
            val eng = engine ?: return@launch
            if (isForeground) {
              syncForegroundClipboard(app, eng, hasFocusProvider)
            }
          }
        }, 150L)
      }
      return existing.state
    }

    val snapshot = startNewEngineInternal(app, dataDir, cacheDir, resolvedName, derpMapUrl)
    if (BackgroundSyncPrefs.isEffectivelyEnabled(app) && BackgroundSyncPrefs.foregroundNotification(app)) {
      runCatching { BackgroundSyncService.start(app) }
    }
    if (isForeground) {
      mainHandler.postDelayed({
        engineScope.launch {
          val eng = engine ?: return@launch
          if (isForeground) {
            syncForegroundClipboard(app, eng, hasFocusProvider)
          }
        }
      }, 150L)
    }
    return engine?.state?.ifEmpty { snapshot } ?: snapshot
  }

  /**
   * Bootstraps the Go Engine natively without any UI/JS runtime (for `START_STICKY` or
   * `BOOT_COMPLETED` recovery) when first-install setup is already complete.
   */
  fun ensureHeadlessEngineStarted(context: Context) {
    val app = ensureInitialized(context)
    engineScope.launch { startHeadlessEngine(app) }
  }

  private fun startHeadlessEngine(app: Context): Engine? {
    engine?.let {
      reconcileRuntimeState(app)
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
      return it
    }
    val dataDir = resolvedDataDir ?: File(app.filesDir, "unic-v2").apply { mkdirs() }.canonicalPath
    val cacheDir = resolvedCacheDir ?: File(app.cacheDir, "unic-cache").apply { mkdirs() }.canonicalPath
    val defaultV1 = File(app.filesDir, "UniClipboard").let {
      try { it.canonicalPath } catch (_: Exception) { it.absolutePath }
    }
    val setupComplete = try {
      val setup = Mobile.openSetupFlow(dataDir, defaultV1)
      JSONObject(setup.state).optBoolean("complete", false)
    } catch (error: Exception) {
      Log.w(TAG, "Headless setup check failed: ${error.javaClass.simpleName}")
      false
    }
    if (!setupComplete) {
      Log.i(TAG, "Setup incomplete; skipping headless engine startup")
      return null
    }

    val name = BackgroundSyncPrefs.deviceName(app) ?: (Build.MODEL ?: "Android")
    return try {
      startNewEngineInternal(app, dataDir, cacheDir, name)
      Log.i(TAG, "Headless Go Engine started successfully")
      engine
    } catch (error: Exception) {
      Log.e(TAG, "Failed to start headless Go Engine", error)
      null
    }
  }

  /** Called on [engineScope] so the broadcast and UI share one native Engine instance. */
  fun captureSmsCode(context: Context, code: String, cancel: CancelToken, isPending: () -> Boolean) {
    val app = context.applicationContext
    if (!isSmsCapturePermitted(app)) return
    val eng = engine ?: startHeadlessEngine(ensureInitialized(app)) ?: return
    if (!isPending() || !isSmsCapturePermitted(app) || isEngineSuspended) return
    val request = JSONObject()
      .put("request_id", UUID.randomUUID().toString())
      .put("text", code)
    eng.commitAutomaticText(cancel, request.toString())
  }

  private fun isSmsCapturePermitted(app: Context): Boolean =
    SmsCodeCaptureSetting.isEnabled(app) &&
      BackgroundSyncPrefs.automaticCapture(app) &&
      (isForeground || (isBackgroundSyncPermittedNow(app) && BackgroundSyncPrefs.backgroundUpload(app)))

  /**
   * Explicitly shuts down Engine and stops background sync (used when entering later v1 migration).
   */
  fun shutdownForMigrationOrExplicitStop(context: Context) {
    val app = ensureInitialized(context)
    BackgroundSyncService.stop(app, ServiceStopRecord.POLICY)
    shutdownEngineInternal()
  }

  private fun resolveAndroidDeviceKind(app: Context): String {
    val config = app.resources?.configuration ?: return "unknown"
    val uiModeType = config.uiMode and Configuration.UI_MODE_TYPE_MASK
    if (uiModeType != Configuration.UI_MODE_TYPE_NORMAL) {
      return "unknown"
    }
    val swDp = config.smallestScreenWidthDp
    return when {
      swDp >= 600 -> "tablet"
      swDp > 0 -> "phone"
      else -> "unknown"
    }
  }

  private fun startNewEngineInternal(
    app: Context,
    dataDir: String,
    cacheDir: String,
    deviceName: String,
    derpMapUrl: String? = null,
  ): String {
    val cfg = JSONObject()
      .put("data_dir", dataDir)
      .put("cache_dir", cacheDir)
      .put("device_name", deviceName)
    if (!derpMapUrl.isNullOrBlank()) {
      cfg.put("derp_map_url", derpMapUrl)
    }
    cfg
      .put(
        "device_info",
        JSONObject()
          .put("kind", resolveAndroidDeviceKind(app))
          .put("os", "android"),
      )
      .put(
        "host_capabilities",
        JSONObject()
          .put("auto_lan_review_v1", isForeground)
          .put("read_formats", JSONArray(listOf("text/plain", "text/html", "image/png", "image/jpeg", "image/tiff")))
          .put("write_formats", JSONArray(listOf("text/plain", "text/html", "image/png")))
          .put("read_files", true)
          .put("write_files", true)
          .put("observe", computeObserveCapability(app))
          .put("apply", computeApplyCapability(app)),
      )
    Mobile.registerAndroidNetworkInterfaces(androidNetworkInterfaces)
    Mobile.registerLANBrowser(LANBrowserHost(app))
    syncAndroidDefaultRoute(app)
    cfg.put("foreground", isForeground)
    val eng = Mobile.newEngineWithFileResolver(cfg.toString(), AndroidFileDescriptorResolver(app))
    resourceCollector?.onEngineStarted()
    resourceCollector?.let { eng.setHostResourceProvider(it) }
    val sink = object : HostSink {
      override fun clipboardAvailable(): Boolean = UnicEngineHost.clipboardAvailable()
      override fun dispatchClipboard(request: mobile.ClipboardRequest) = UnicEngineHost.dispatchClipboard(request)

      override fun onEvent(eventJSON: String?) {
        if (eventJSON == null) return
        uiListener?.onEngineEvent(eventJSON)
        handleNativeEngineEvent(app, eventJSON)
      }

      override fun onResyncRequired(reason: String?) {
        uiListener?.onEngineResync(reason ?: "overflow")
      }
    }
    val snapshot = eng.subscribeHost(sink)
    engine = eng
    observation.reset()

    val deferActiveForForegroundClip = isForeground && !shareSessionActive && foregroundClipboardNeedsSync
    if (deferActiveForForegroundClip) {
      isEngineSuspended = true
      runCatching { eng.setRuntimeState("suspended") }
    } else {
      reconcileRuntimeState(app)
    }
    eng.start(null)
    if (deferActiveForForegroundClip) {
      val provider = foregroundFocusProvider
      if (provider != null) {
        val deadline = System.currentTimeMillis() + 800L
        while (isForeground && !shareSessionActive && foregroundClipboardNeedsSync && System.currentTimeMillis() < deadline) {
          syncForegroundClipboard(app, eng, provider)
          if (!foregroundClipboardNeedsSync) break
          try {
            Thread.sleep(25L)
          } catch (_: InterruptedException) {
            break
          }
        }
      }
      reconcileRuntimeState(app)
    }
    startNetworkMonitor(app)
    startClipboardListener(app)
    startScreenReceiver(app)
    updateScreenInteractiveState(app)
    reconcileBackgroundMonitors(app)
    refreshHostCapabilities(app)
    return snapshot
  }

  private fun shutdownEngineInternal() {
    heapTrim.cancel()
    appContext?.let(::clearBackgroundFailures)
    overlayController?.stopAll()
    shizukuController?.stopMonitoring()
    stopScreenReceiver()
    stopClipboardListener()
    stopNetworkMonitor()
    bgDrainJob?.cancel()
    bgDrainJob = null
    observation.reset()
    observedClipboardVersion = null
    lastAppliedFingerprint = null
    lastObservedFingerprint = null
    lastManualImageRead = null
    failedForegroundClipboardVersion = null
    isEngineSuspended = false
    engine?.let {
      try {
        it.flushResourceSample()
      } catch (_: Exception) {
      }
      try {
        it.close(null)
      } catch (_: Exception) {
      }
      engine = null
    }
    resourceCollector?.resetOnSuspension()
  }

  // ---------------------------------------------------------------------------
  // Background sync configuration & permissions
  // ---------------------------------------------------------------------------

  fun isIgnoringBatteryOptimizations(context: Context): Boolean {
    val pm = context.applicationContext.getSystemService(Context.POWER_SERVICE) as? PowerManager
      ?: return false
    return pm.isIgnoringBatteryOptimizations(context.packageName)
  }

  fun requestShizukuPermission(context: Context): Boolean {
    return shizuku(ensureInitialized(context)).requestPermission()
  }

  fun openShizukuAppOrGuide(context: Context): Boolean {
    return shizuku(ensureInitialized(context)).openShizukuAppOrGuide()
  }

  fun resolveBackgroundClipboardRestriction(context: Context): Boolean {
    val app = ensureInitialized(context)
    val ok = shizuku(app).resolveBackgroundClipboardRestrictionSync()
    engineScope.launch {
      reconcileBackgroundMonitors(app)
      refreshHostCapabilities(app)
    }
    notifyBackgroundSyncStateChanged(app, "restriction_resolved")
    return ok
  }

  fun setAutomaticCapture(context: Context, enabled: Boolean) {
    val app = ensureInitialized(context)
    BackgroundSyncPrefs.setAutomaticCapture(app, enabled)
    reconcileBackgroundMonitors(app)
    refreshHostCapabilities(app)
  }

  fun setAutoApplyReceived(context: Context, enabled: Boolean) {
    val app = ensureInitialized(context)
    BackgroundSyncPrefs.setAutoApplyReceived(app, enabled)
  }

  fun getBackgroundSyncStatusJSON(context: Context): String {
    val app = ensureInitialized(context)
    val method = BackgroundSyncPrefs.clipboardAccessMethod(app)
    val auth = buildAuthorizationState(app, method)
    val notifGranted = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
      app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    } else {
      true
    }
    val json = JSONObject()
      .put("enabled", BackgroundSyncPrefs.enabled(app))
      .put("temp_disabled", BackgroundSyncPrefs.tempDisabled)
      .put("running", BackgroundSyncService.running)
      .put("foreground_notification", BackgroundSyncPrefs.foregroundNotification(app))
      .put("background_download", BackgroundSyncPrefs.backgroundDownload(app))
      .put("background_upload", BackgroundSyncPrefs.backgroundUpload(app))
      .put("network", BackgroundSyncPrefs.network(app).wireValue)
      .put("clipboard_access_method", method.wireValue)
      .put("exclude_from_recents", BackgroundSyncPrefs.excludeFromRecents(app))
      .put("ignoring_battery_optimizations", isIgnoringBatteryOptimizations(app))
      .put("notification_permission_granted", notifGranted)
      .put("application_id", app.packageName)
      .put("authorization", auth)
    ServiceStopRecord.lastReason(app)?.let { json.put("last_stop_reason", it) }
    ServiceStopRecord.lastAt(app)?.let { json.put("last_stop_at", it) }
    return json.toString()
  }

  fun updateBackgroundSyncConfig(context: Context, patchJSON: String): String {
    val app = ensureInitialized(context)
    val patch = JSONObject(patchJSON)

    if (patch.has("enabled")) {
      val enabled = patch.getBoolean("enabled")
      BackgroundSyncPrefs.setEnabled(app, enabled)
      if (!enabled) {
        BackgroundSyncPrefs.tempDisabled = false
      }
    }
    if (patch.has("temp_disabled")) {
      BackgroundSyncPrefs.tempDisabled = patch.getBoolean("temp_disabled")
    }
    if (patch.has("foreground_notification")) {
      BackgroundSyncPrefs.setForegroundNotification(app, patch.getBoolean("foreground_notification"))
    }
    if (patch.has("background_download")) {
      BackgroundSyncPrefs.setBackgroundDownload(app, patch.getBoolean("background_download"))
    }
    if (patch.has("background_upload")) {
      BackgroundSyncPrefs.setBackgroundUpload(app, patch.getBoolean("background_upload"))
    }
    if (patch.has("network")) {
      BackgroundSyncPrefs.setNetwork(app, BackgroundSyncNetwork.fromWire(patch.optString("network")))
    }
    if (patch.has("clipboard_access_method")) {
      BackgroundSyncPrefs.setClipboardAccessMethod(
        app,
        ClipboardAccessMethod.fromWire(patch.optString("clipboard_access_method")),
      )
    }
    if (patch.has("exclude_from_recents")) {
      val hidden = patch.getBoolean("exclude_from_recents")
      BackgroundSyncPrefs.setExcludeFromRecents(app, hidden)
      BackgroundSyncRecents.apply(app, null, hidden)
    }

    val shouldRunService =
      BackgroundSyncPrefs.isEffectivelyEnabled(app) && BackgroundSyncPrefs.foregroundNotification(app)
    if (shouldRunService) {
      BackgroundSyncService.start(app)
    } else if (BackgroundSyncService.running) {
      val reason = when {
        !BackgroundSyncPrefs.enabled(app) -> ServiceStopRecord.USER_STOP
        BackgroundSyncPrefs.tempDisabled -> ServiceStopRecord.USER_PAUSE
        else -> ServiceStopRecord.POLICY
      }
      BackgroundSyncService.stop(app, reason)
    }

    reconcileRuntimeState(app)
    reconcileBackgroundMonitors(app)
    refreshHostCapabilities(app)
    notifyBackgroundSyncStateChanged(app, "config_updated")
    return getBackgroundSyncStatusJSON(app)
  }

  private fun buildAuthorizationState(app: Context, method: ClipboardAccessMethod): JSONObject {
    val obj = JSONObject()
    when (method) {
      ClipboardAccessMethod.OVERLAY_POLLING -> {
        val granted = overlayController?.hasOverlayPermission() == true
        obj.put("status", if (granted) "ready" else "unauthorized")
        obj.put("monitoring_status", "ready")
      }
      ClipboardAccessMethod.OVERLAY_EVENT -> {
        val overlayGranted = overlayController?.hasOverlayPermission() == true
        val logsGranted = overlayController?.hasReadLogsPermission() == true
        obj.put("status", if (overlayGranted) "ready" else "unauthorized")
        obj.put("monitoring_status", if (logsGranted) "ready" else "setup-required")
        if (!logsGranted) {
          obj.put("setup_command", "adb -d shell pm grant ${app.packageName} android.permission.READ_LOGS")
        }
      }
      ClipboardAccessMethod.SHIZUKU -> {
        val shizuku = shizuku(app)
        val restricted = shizuku.isBackgroundClipboardRestricted()
        val available = shizuku.isAvailable()
        val authorized = shizuku.hasPermission()
        when {
          restricted -> {
            obj.put("status", "incompatible")
            obj.put("monitoring_status", "setup-required")
          }
          !available -> {
            obj.put("status", "unavailable")
            obj.put("monitoring_status", "setup-required")
            obj.put("setup_url", "https://shizuku.rikka.app/guide/setup/")
          }
          else -> {
            obj.put("status", if (authorized) "ready" else "unauthorized")
            obj.put("monitoring_status", if (authorized) shizuku.monitoringStatus() else "setup-required")
          }
        }
      }
    }
    return obj
  }

  // ---------------------------------------------------------------------------
  // Runtime state, capabilities & background monitor reconciliation
  // ---------------------------------------------------------------------------

  private fun shouldKeepAliveWithoutService(app: Context): Boolean =
    BackgroundSyncPrefs.isEffectivelyEnabled(app) && !BackgroundSyncPrefs.foregroundNotification(app)

  private fun isBackgroundSyncPermittedNow(app: Context): Boolean {
    if (!BackgroundSyncPrefs.isEffectivelyEnabled(app)) return false
    val activeCarrier = BackgroundSyncService.running || !BackgroundSyncPrefs.foregroundNotification(app)
    if (!activeCarrier) return false
    if (BackgroundSyncPrefs.network(app) == BackgroundSyncNetwork.WIFI && !isOnWifiNetwork(app)) {
      return false
    }
    return true
  }

  private fun isOnWifiNetwork(app: Context): Boolean {
    val cm = app.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return true
    val active = cm.activeNetwork ?: return false
    val caps = cm.getNetworkCapabilities(active) ?: return false
    return caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
      caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
  }

  private fun reconcileRuntimeState(app: Context) {
    val eng = engine ?: return
    val desired = if (isForeground || isBackgroundSyncPermittedNow(app)) "active" else "suspended"
    if (desired == "active") {
      heapTrim.cancel()
      bgDrainJob?.cancel()
      bgDrainJob = null
      try {
        eng.setRuntimeState("active")
        if (isEngineSuspended && observation.epoch.isEmpty()) {
          observation.resume(System.currentTimeMillis())
        }
        isEngineSuspended = false
      } catch (error: Exception) {
        clipboardWarning("resume", error)
      }
      resourceCollector?.recordStateSnapshot()
      resourceCollector?.onStateTransition(eng)
      return
    }
    if (runCatching { eng.hasActiveSends() }.getOrDefault(false)) {
      if (bgDrainJob?.isActive == true) return
      bgDrainJob = engineScope.launch {
        val deadlineMs = System.currentTimeMillis() + 25_000L
        while (System.currentTimeMillis() < deadlineMs) {
          if (isForeground || isBackgroundSyncPermittedNow(app)) {
            return@launch
          }
          val active = runCatching { engine?.hasActiveSends() == true }.getOrDefault(false)
          if (!active) break
          kotlinx.coroutines.delay(350L)
        }
        if (!isForeground && !isBackgroundSyncPermittedNow(app)) {
          engine?.let { suspendInBackground(app, it) }
        }
      }
      return
    }
    bgDrainJob?.cancel()
    bgDrainJob = null
    suspendInBackground(app, eng)
  }

  private fun suspendInBackground(app: Context, eng: Engine) {
    val entering = !isEngineSuspended
    try {
      eng.setRuntimeState("suspended")
      if (entering) {
        observation.reset(
          backgroundSending = BackgroundSyncPrefs.enabled(app) &&
            BackgroundSyncPrefs.backgroundUpload(app) && BackgroundSyncPrefs.automaticCapture(app),
        )
        failedForegroundClipboardVersion = null
        isEngineSuspended = true
      }
      if (entering) heapTrim.schedule {
        // A send can outlive the drain deadline. Also skip receives and unknown phases.
        engine === eng && isEngineSuspended && !isForeground && !isBackgroundSyncPermittedNow(app) &&
          runCatching { allOperationsDone(eng.listOperations()) }.getOrDefault(false) && !isForeground
      }
    } catch (error: Exception) {
      heapTrim.cancel()
      clipboardWarning("suspend", error)
    }
    resourceCollector?.recordStateSnapshot()
    resourceCollector?.onStateTransition(eng)
  }

  private fun isMethodReadyForRead(app: Context, method: ClipboardAccessMethod): Boolean {
    return when (method) {
      ClipboardAccessMethod.OVERLAY_POLLING -> overlayController?.hasOverlayPermission() == true
      ClipboardAccessMethod.OVERLAY_EVENT ->
        overlayController?.hasOverlayPermission() == true &&
          overlayController?.hasReadLogsPermission() == true
      ClipboardAccessMethod.SHIZUKU ->
        shizukuController?.isBackgroundClipboardRestricted() != true &&
          shizukuController?.hasPermission() == true
    }
  }

  private fun isMethodReadyForWrite(app: Context, method: ClipboardAccessMethod): Boolean {
    return when (method) {
      ClipboardAccessMethod.OVERLAY_POLLING,
      ClipboardAccessMethod.OVERLAY_EVENT -> overlayController?.hasOverlayPermission() == true
      ClipboardAccessMethod.SHIZUKU ->
        shizukuController?.isBackgroundClipboardRestricted() != true &&
          shizukuController?.hasPermission() == true
    }
  }

  private fun canApplyInBackground(app: Context): Boolean {
    if (!isBackgroundSyncPermittedNow(app)) return false
    if (!BackgroundSyncPrefs.backgroundDownload(app)) return false
    return isMethodReadyForWrite(app, BackgroundSyncPrefs.clipboardAccessMethod(app))
  }

  private fun computeObserveCapability(app: Context): String {
    if (isForeground) {
      return if (hasActivityWindowFocus) "available" else "unavailable"
    }
    if (!isBackgroundSyncPermittedNow(app) || !BackgroundSyncPrefs.backgroundUpload(app)) {
      return "unavailable"
    }
    return if (isMethodReadyForRead(app, BackgroundSyncPrefs.clipboardAccessMethod(app))) {
      "available"
    } else {
      "permission_required"
    }
  }

  private fun computeApplyCapability(app: Context): String {
    if (isForeground) return "available"
    if (!isBackgroundSyncPermittedNow(app) || !BackgroundSyncPrefs.backgroundDownload(app)) {
      return "unavailable"
    }
    return if (isMethodReadyForWrite(app, BackgroundSyncPrefs.clipboardAccessMethod(app))) {
      "available"
    } else {
      "permission_required"
    }
  }

  fun refreshHostCapabilities(context: Context) {
    val app = ensureInitialized(context)
    val eng = engine ?: return
    val caps = JSONObject()
      .put("foreground", isForeground)
      .put("auto_lan_review_v1", isForeground)
      .put("read_formats", JSONArray(listOf("text/plain", "text/html", "image/png", "image/jpeg", "image/tiff")))
      .put("write_formats", JSONArray(listOf("text/plain", "text/html", "image/png")))
      .put("read_files", true)
      .put("write_files", true)
      .put("observe", computeObserveCapability(app))
      .put("apply", computeApplyCapability(app))
    try {
      eng.updateHostCapabilities(caps.toString())
    } catch (_: Exception) {
    }
  }

  private fun canAcceptBackgroundRead(app: Context, generation: Long): Boolean =
    generation == observation.generation && !isForeground && !shareSessionActive &&
      engine != null && !isEngineSuspended && isBackgroundSyncPermittedNow(app) &&
      BackgroundSyncPrefs.backgroundUpload(app) && BackgroundSyncPrefs.automaticCapture(app)

  private fun reconcileBackgroundMonitors(app: Context) {
    val overlay = overlayController ?: return
    val active = engine != null && !isEngineSuspended && isBackgroundSyncPermittedNow(app)
    val shouldMonitor = active && BackgroundSyncPrefs.backgroundUpload(app) &&
      BackgroundSyncPrefs.automaticCapture(app)
    if (!shouldMonitor) {
      if (!active || !BackgroundSyncPrefs.backgroundDownload(app)) clearBackgroundFailures(app)
      overlay.stopAll()
      shizukuController?.stopMonitoring()
      RestartNotifier.cancelShizukuUnavailable(app)
      resourceCollector?.recordStateSnapshot()
      resourceCollector?.onStateTransition(engine)
      return
    }

    when (BackgroundSyncPrefs.clipboardAccessMethod(app)) {
      ClipboardAccessMethod.OVERLAY_POLLING -> {
        shizukuController?.stopMonitoring()
        RestartNotifier.cancelShizukuUnavailable(app)
        overlay.stopEventMonitor()
        overlay.startPolling()
      }
      ClipboardAccessMethod.OVERLAY_EVENT -> {
        shizukuController?.stopMonitoring()
        RestartNotifier.cancelShizukuUnavailable(app)
        overlay.stopPolling()
        overlay.startEventMonitor()
      }
      ClipboardAccessMethod.SHIZUKU -> {
        overlay.stopAll()
        shizuku(app).startMonitoring()
      }
    }
    resourceCollector?.recordStateSnapshot()
    resourceCollector?.onStateTransition(engine)
  }

  internal fun onBackgroundMonitorStateChanged(context: Context) {
    resourceCollector?.recordStateSnapshot()
    val rawApp = appContext ?: context.applicationContext
    if (appContext == null) {
      appContext = rawApp
    }
    engineScope.launch {
      ensureInitialized(rawApp)
      resourceCollector?.onStateTransition(engine)
    }
  }

  internal fun activeBackgroundMode(): String? {
    if (isForeground || isEngineSuspended) return null
    if (overlayController?.isPollingActive() == true) return "overlay_polling"
    if (overlayController?.isEventMonitorActive() == true) return "overlay_event"
    if (shizukuController?.isMonitoringActive() == true) return "shizuku"
    if (BackgroundSyncService.running) return "fgs_idle"
    return null
  }

  // ---------------------------------------------------------------------------
  // System clipboard observation, staging & background auto-apply
  // ---------------------------------------------------------------------------

  fun beginIncomingShare() = synchronized(shareLock) {
    stagingShares++
    shareSessionActive = true
  }

  fun finishIncomingShare() = synchronized(shareLock) {
    stagingShares = (stagingShares - 1).coerceAtLeast(0)
    Unit
  }

  fun setShareSessionActive(active: Boolean) {
    if (active) {
      synchronized(shareLock) { shareSessionActive = true }
      return
    }
    if (!shareSessionActive) return
    val received = runCatching { engine?.let { JSONArray(it.listReceived()) } }.getOrNull()
    val receipts = received?.let { list ->
      (0 until list.length()).mapNotNull { list.optJSONObject(it)?.optString("receipt_id") }.toSet()
    }.orEmpty()
    synchronized(shareLock) {
      if (stagingShares != 0) return
      shareReceipts = receipts
      baselineAfterShare = true
      shareEndedAtMs = System.currentTimeMillis()
      foregroundClipboardNeedsSync = true
      shareSessionActive = false
    }
    val app = appContext ?: return
    val eng = engine ?: return
    val hasFocus = foregroundFocusProvider ?: return
    if (isForeground) syncForegroundClipboard(app, eng, hasFocus)
  }

  fun markSelfAppliedText(text: String) {
    val fp = "text:${sha256Hex(text.toByteArray(Charsets.UTF_8))}"
    lastAppliedFingerprint = fp
    lastObservedFingerprint = fp
    overlayController?.suppressLogcatBriefly()
  }

  fun observeCurrentForegroundClipboard(context: Context, explicit: Boolean, sendToken: CancelToken?): String {
    val app = ensureInitialized(context)
    val eng = engine ?: throw IllegalStateException("engine is not initialized")
    if (!explicit && shareSessionActive) return "{\"skipped\":true,\"reason\":\"share_session\"}"
    if (!explicit && foregroundClipboardNeedsSync) {
      foregroundFocusProvider?.let { syncForegroundClipboard(app, eng, it) }
      return "{\"skipped\":true,\"reason\":\"baseline\"}"
    }
    val (snapshot, version) = if (explicit) {
      readClipboardSource { readAndroidClipboard(app, explicit = true) }
    } else {
      readAndroidClipboard(app)
    }
    val result = observeClipSnapshot(app, eng, snapshot, explicit = explicit, sendToken = sendToken)
    rememberClipboardRead(snapshot, version, result)
    return result
  }

  internal fun handleBackgroundClipCaptured(app: Context, snapshot: AndroidClipSnapshot, generation: Long) {
    engineScope.launch {
      try {
        val eng = engine ?: return@launch
        if (!canAcceptBackgroundRead(app, generation)) return@launch
        val copiedAt = snapshot.copiedAtMs
        if (baselineAfterShare && copiedAt > 0 && copiedAt <= shareEndedAtMs) return@launch
        val result = observeClipSnapshot(
          app, eng, snapshot, explicit = false, baselineOnly = baselineAfterShare && copiedAt <= 0,
        )
        if (rememberClipboardRead(snapshot, snapshot.version, result)) {
          baselineAfterShare = false
          clearBackgroundFailures(app)
        }
      } catch (error: Exception) {
        val code = clipboardWarning(if (error is ClipboardCaptureFailure) "capture" else "observe", error)
        recordBackgroundFailure(app)
        notifyBackgroundSyncStateChanged(app, "capture_failed:$code")
      } finally {
        if (snapshot is AndroidClipSnapshot.StagedImageFile) {
          runCatching { snapshot.file.delete() }
        }
      }
    }
  }

  private fun observeClipSnapshot(
    ctx: Context,
    eng: Engine,
    snap: AndroidClipSnapshot,
    explicit: Boolean,
    baselineOnly: Boolean = false,
    sendToken: CancelToken? = null,
  ): String {
    if (!explicit && shareSessionActive) return "{\"skipped\":true,\"reason\":\"share_session\"}"
    if (snap is AndroidClipSnapshot.Empty) {
      return "{\"skipped\":true,\"reason\":\"empty_or_unsupported\"}"
    }
    val originalImage = if (explicit && !baselineOnly) snap as? AndroidClipSnapshot.ImageUri else null
    // A queued foreground callback can read the URI already observed by a manual upload.
    val previousManualImageFingerprint = lastManualImageRead?.takeIf {
      !explicit && !baselineOnly && isForeground && snap is AndroidClipSnapshot.ImageUri &&
        snap.version == it.version && observedClipboardVersion == it.version
    }?.fingerprint
    val staged = stageAndroidClipboardSnapshot(eng, ctx, snap)
      ?: return "{\"skipped\":true,\"reason\":\"empty_or_unsupported\"}"
    val (fp, leaseID) = staged
    try {
      if (originalImage != null) {
        val version = originalImage.version
        val currentVersion = foregroundClipboardVersion(ctx)
        if (version == null || currentVersion != version) {
          return "{\"skipped\":true,\"reason\":\"stale\"}"
        }
      }
      val image = snap is AndroidClipSnapshot.ImageUri || snap is AndroidClipSnapshot.StagedImageFile
      val copyID = if (image) snap.version?.let(::imageCopyId) else null
      val freshImage = image && (explicit || (copyID != null && snap.version != observedClipboardVersion))
      if (!explicit && shareSessionActive) return "{\"skipped\":true,\"reason\":\"share_session\"}"
      if (baselineOnly || (!explicit && (observation.requiresBaseline(snap.copiedAtMs, snap.version, fp) ||
          alreadyObservedBeforeRestart(ctx, snap.version)))) {
        setObservationBaseline(eng, leaseID)
        lastObservedFingerprint = fp
        return "{\"skipped\":true,\"reason\":\"baseline\"}"
      }
      if (!freshImage && fp == lastAppliedFingerprint) {
        return "{\"skipped\":true,\"reason\":\"self_applied\"}"
      }
      if (!explicit && !freshImage && (fp == lastObservedFingerprint || fp == previousManualImageFingerprint)) {
        return "{\"skipped\":true,\"reason\":\"unchanged\"}"
      }
      val res = observeChange(eng, leaseID, copyID, snap.version, fp, explicit, sendToken)
      lastObservedFingerprint = fp
      lastManualImageRead = originalImage?.version?.let { ManualImageRead(it, fp) }
      localClipboardChanged = true
      return res
    } finally {
      try { eng.releaseContent(leaseID) } catch (_: Exception) {}
    }
  }

  // A persisted generation can suppress recapture. Only a live read may authorize a write.
  private fun alreadyObservedBeforeRestart(ctx: Context, version: String?): Boolean =
    observedClipboardVersion == null && version != null && BackgroundSyncPrefs.observedGeneration(ctx, version)

  private fun syncForegroundClipboard(
    ctx: Context,
    eng: Engine,
    hasFocusProvider: () -> Boolean,
    retryNullRead: Boolean = false,
  ) {
    val hasFocus = onMainSync { hasFocusProvider() }
    hasActivityWindowFocus = hasFocus
    refreshHostCapabilities(ctx)
    if (!hasFocus || shareSessionActive || !foregroundClipboardNeedsSync) return
    if (!retryNullRead && (foregroundClipboardReadRetryUsed || foregroundClipboardReadRetryPending)) return
    val (snap, version) = readAndroidClipboard(ctx)
    if (snap is AndroidClipSnapshot.Empty && version == null) {
      // Android also returns null when the OS denies a read during focus handoff.
      // Keep this observation pending; make one delayed attempt per focus or clipboard event.
      if (!foregroundClipboardReadRetryUsed) {
        foregroundClipboardReadRetryUsed = true
        foregroundClipboardReadRetryPending = true
        val retryToken = foregroundClipboardReadRetryToken.get()
        mainHandler.postDelayed({
          engineScope.launch {
            if (retryToken == foregroundClipboardReadRetryToken.get()) {
              foregroundClipboardReadRetryPending = false
              if (isForeground && foregroundClipboardNeedsSync) {
                syncForegroundClipboard(ctx, eng, hasFocusProvider, retryNullRead = true)
              }
            }
          }
        }, 500L)
      }
      return
    }
    resetForegroundClipboardReadRetry()
    if (version != failedForegroundClipboardVersion) failedForegroundClipboardVersion = null
    if (version != null && version == failedForegroundClipboardVersion) return
    val previous = observedClipboardVersion
    if (previous != version && (previous != null || snap !is AndroidClipSnapshot.Empty)) {
      localClipboardChanged = true
    }
    if (!BackgroundSyncPrefs.automaticCapture(ctx)) {
      val readable = version == EMPTY_CLIPBOARD_VERSION || (version != null && snap !is AndroidClipSnapshot.Empty)
      if (!readable) return
      if (version == EMPTY_CLIPBOARD_VERSION || (baselineAfterShare && snap.copiedAtMs <= shareEndedAtMs)) {
        observedClipboardVersion = version
      }
      baselineAfterShare = false
      foregroundClipboardNeedsSync = baselineAfterShare
      return
    }

    if (snap is AndroidClipSnapshot.Empty) {
      if (version == EMPTY_CLIPBOARD_VERSION) {
        try {
          ensureEmptyObservationBaseline(eng)
        } catch (error: Exception) {
          clipboardWarning("baseline", error)
          return
        }
        observedClipboardVersion = version
      }
      baselineAfterShare = false
      foregroundClipboardNeedsSync = false
      return
    }
    val staged = try {
      stageAndroidClipboardSnapshot(eng, ctx, snap)
    } catch (_: Exception) {
      null
    } ?: run {
      failedForegroundClipboardVersion = version
      return
    }
    val (fp, leaseID) = staged
    try {
      if (shareSessionActive) return
      val imageId = if (snap is AndroidClipSnapshot.ImageUri) version?.let(::imageCopyId) else null
      val changedWhileAway = (version == null || version != previous) &&
        (imageId != null || (fp != lastObservedFingerprint && fp != lastAppliedFingerprint))
      val predatesShareExit = baselineAfterShare && snap.copiedAtMs <= shareEndedAtMs
      if (changedWhileAway && !predatesShareExit && !observation.requiresBaseline(snap.copiedAtMs, version, fp) &&
        !alreadyObservedBeforeRestart(ctx, version)) {
        observeChange(eng, leaseID, imageId, version, fp)
      } else if (observation.epoch.isEmpty() || observation.uncertain || baselineAfterShare) {
        setObservationBaseline(eng, leaseID)
      }
      lastObservedFingerprint = fp
      observedClipboardVersion = version
      baselineAfterShare = false
      foregroundClipboardNeedsSync = false
    } catch (error: Exception) {
      clipboardWarning("foreground_observe", error)
      if (!observation.uncertain && version != null && observedClipboardVersion == version) {
        baselineAfterShare = false
        foregroundClipboardNeedsSync = false
      } else {
        failedForegroundClipboardVersion = version
      }
    } finally {
      try { eng.releaseContent(leaseID) } catch (_: Exception) {}
    }
  }

  private fun handleNativeEngineEvent(app: Context, eventJSON: String) {
    val kind = try {
      JSONObject(eventJSON).optString("kind", "")
    } catch (_: Exception) {
      return
    }
    if (kind != "received") return
    if (isForeground || shareSessionActive || baselineAfterShare) return
    if (!BackgroundSyncPrefs.autoApplyReceived(app)) return
    if (!canApplyInBackground(app)) return

    engineScope.launch {
      val eng = engine ?: return@launch
      if (isForeground || shareSessionActive || baselineAfterShare) return@launch
      tryAutoApplyLatestReceivedInBackground(app, eng)
    }
  }

  private fun tryAutoApplyLatestReceivedInBackground(app: Context, eng: Engine) {
    try {
      val list = JSONArray(eng.listReceived())
      val candidate = (0 until list.length()).asSequence().mapNotNull(list::optJSONObject).firstOrNull {
        !it.optBoolean("auto_apply_superseded")
      }
      if (candidate?.optString("apply_state") != "available") return
      val receiptID = candidate.optString("receipt_id")
      if (receiptID.isEmpty()) return
      val result = applyReceivedToClipboard(app, receiptID, automatic = true)
      if (JSONObject(result).optBoolean("applied")) clearBackgroundFailures(app)
    } catch (error: Exception) {
      when (clipboardWarning("auto_apply", error)) {
        "conflict", "resource_expired", "cancelled" -> Unit
        else -> recordBackgroundFailure(app)
      }
    }
  }

  fun applyReceivedToClipboard(context: Context, receiptID: String, automatic: Boolean): String {
    val app = ensureInitialized(context)
    val eng = engine ?: throw IllegalStateException("engine is not initialized")
    if (automatic && (shareSessionActive || receiptID in shareReceipts)) {
      return "{\"applied\":false}"
    }
    if (automatic && isForeground && foregroundClipboardNeedsSync) {
      foregroundFocusProvider?.let { syncForegroundClipboard(app, eng, it) }
    }
    val list = JSONArray(eng.listReceived())
    var entry: JSONObject? = null
    for (i in 0 until list.length()) {
      val cand = list.optJSONObject(i)
      if (cand != null && cand.optString("receipt_id") == receiptID) {
        entry = cand
        break
      }
    }
    val item = entry ?: throw NoSuchElementException("received item not found")
    val parts = item.getJSONObject("content").getJSONArray("parts")
    val catchup = item.optString("delivery_mode") == "catchup"

    if (!observation.prepareApply(automatic, isEngineSuspended) { setObservationBaseline(eng) }) {
      return "{\"applied\":false}"
    }
    val expectedEpoch = observation.epoch
    val expectedSeq = observation.sequence.toString()
    val beginReq = JSONObject()
      .put("receipt_id", receiptID)
      .put("expected_epoch", expectedEpoch)
      .put("expected_sequence", expectedSeq)
      .put("automatic", automatic)
    val ticketJSON = eng.beginApply(beginReq.toString())
    val ticket = JSONObject(ticketJSON)
    val token = ticket.getString("token")
    val leaseID = ticket.getString("lease_id")

    val canWrite = AtomicBoolean(true)
    var reported = false
    try {
      var applied = false
      var deferred = false
      val startedInForeground = isForeground
      val allowWrite: ((String?) -> Boolean)? = if (automatic) { version ->
        val allowed = canWrite.get() && version != null && version == observedClipboardVersion &&
          !shareSessionActive && receiptID !in shareReceipts &&
          !baselineAfterShare && !(catchup && localClipboardChanged) &&
          isForeground == startedInForeground && (!startedInForeground ||
            (!foregroundClipboardNeedsSync && foregroundFocusProvider?.invoke() == true))
        deferred = !allowed
        allowed
      } else null
      var imgPart: JSONObject? = null
      var txtPart: JSONObject? = null
      for (i in 0 until parts.length()) {
        val p = parts.optJSONObject(i) ?: continue
        if (p.optString("kind") != "representation") continue
        val mime = p.optString("mime", "").lowercase()
        if (imgPart == null && mime.startsWith("image/")) {
          imgPart = p
        } else if (txtPart == null && (mime == "text/plain" || mime == "text/html")) {
          txtPart = p
        }
      }

      if (imgPart != null) {
        val partID = imgPart.optString("id", "")
        val mime = imgPart.optString("mime", "")
        if (!ticket.optBoolean("derive_png") && !mime.equals("image/png", ignoreCase = true)) {
          reportApplyFailure(eng, token, "unsupported")
          reported = true
          throw UnsupportedOperationException("received image MIME cannot be applied to clipboard")
        }
        val cacheRoot = resolvedCacheDir ?: File(app.cacheDir, "unic-cache").apply { mkdirs() }.canonicalPath
        val clipDir = File(cacheRoot, "clipboard").apply { mkdirs() }
        val destFile = File(clipDir, "clip-recv-${UUID.randomUUID()}.png")
        if (ticket.optBoolean("derive_png")) {
          eng.deriveClipboardPNG(ticketJSON, destFile.canonicalPath)
        } else {
          eng.exportPartToFile(leaseID, partID, destFile.canonicalPath)
        }
        val appliedFp = fileImageFingerprint(destFile)
        applied = writeImageToClipboardAware(app, destFile, allowWrite)
        if (applied && observedClipboardVersion != null) {
          lastAppliedFingerprint = appliedFp
          lastObservedFingerprint = appliedFp
        }
        // A write can time out after Android took ownership of the URI.
        cleanupOldClipboardFiles(clipDir)
      } else if (txtPart != null) {
        val partID = txtPart.optString("id", "")
        val previewJSON = eng.readLeasedText(leaseID, partID, 4194304L)
        val text = JSONObject(previewJSON).optString("text", "")
        if (text.isNotEmpty()) {
          val appliedFp = "text:${sha256Hex(text.toByteArray(Charsets.UTF_8))}"
          applied = writeTextToClipboardAware(app, text, allowWrite)
          if (applied && observedClipboardVersion != null) {
            lastAppliedFingerprint = appliedFp
            lastObservedFingerprint = appliedFp
          }
        }
      }

      if (applied && observedClipboardVersion == null) {
        reportUnverifiedClipboardWrite(app, eng, token)
        reported = true
        return "{\"applied\":false}"
      }

      if (!applied) {
        if (deferred) {
          reportApplyFailure(eng, token, "conflict", outcome = "deferred")
          reported = true
          if (isForeground && !shareSessionActive && !baselineAfterShare) {
            foregroundClipboardNeedsSync = true
            foregroundFocusProvider?.let { syncForegroundClipboard(app, eng, it) }
          }
          return "{\"applied\":false}"
        }
        reportApplyFailure(eng, token, if (!isForeground) "permission_denied" else "unsupported")
        reported = true
        throw UnsupportedOperationException("received content cannot be applied to clipboard")
      }

      reportVerifiedWrite(eng, token, leaseID, imgPart != null)
      reported = true
      return "{\"applied\":true}"
    } finally {
      canWrite.set(false)
      if (!reported) {
        reportApplyFailure(eng, token, "internal")
      }
      try { eng.releaseContent(leaseID) } catch (_: Exception) {}
    }
  }

  private fun foregroundClipboardVersion(ctx: Context): String? = runCatching {
    onMainSync {
      val clipboard = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
      if (clipboard == null || !clipboardAvailable() || foregroundFocusProvider?.invoke() != true) return@onMainSync null
      val clip = clipboard.primaryClip
      if (clip == null && clipboard.hasPrimaryClip()) null else androidClipboardVersion(clip)
    }
  }.getOrNull()

  fun applyHistoryToClipboard(context: Context, historyID: String): String {
    val app = ensureInitialized(context)
    val eng = engine ?: throw IllegalStateException("engine is not initialized")
    val kind = JSONObject(eng.getHistoryItem(historyID)).getString("kind")
    if (observation.uncertain) setObservationBaseline(eng)
    val fileImage = kind == "files"
    val generation = clipboardChangeGeneration.get()
    val before = if (fileImage) {
      ensureEmptyObservationBaseline(eng)
      foregroundClipboardVersion(app) ?: return "{\"applied\":false}"
    } else null
    val expectedEpoch = observation.epoch
    val expectedSeq = observation.sequence.toString()
    val ticketJSON = if (fileImage) {
      eng.beginCopyFileImage(historyID, expectedEpoch, expectedSeq)
    } else {
      eng.beginApplyHistory(historyID, expectedEpoch, expectedSeq, true)
    }
    val ticket = JSONObject(ticketJSON)
    val token = ticket.getString("token")
    val leaseID = ticket.getString("lease_id")

    var pngLease: String? = null
    var reported = false
    try {
      var applied = false
      var appliedFingerprint: String? = null
      val image = kind == "image" || fileImage
      if (image) {
        val cacheRoot = resolvedCacheDir ?: File(app.cacheDir, "unic-cache").apply { mkdirs() }.canonicalPath
        val clipDir = File(cacheRoot, "clipboard").apply { mkdirs() }
        val tmpFile = File(clipDir, "clip-${UUID.randomUUID()}.png")
        if (fileImage) {
          // The verified FileProvider URI serves the same PNG as this lease.
          val staged = JSONObject(eng.prepareFileImage(ticketJSON, tmpFile.canonicalPath))
          pngLease = staged.getString("lease_id")
          appliedFingerprint = staged.getString("fingerprint")
          // File copies require the active window. Never route them through the overlay.
          overlayController?.suppressLogcatBriefly()
          val uri = FileProvider.getUriForFile(app, "${app.packageName}.unic.fileprovider", tmpFile)
          val clip = ClipData.newUri(app.contentResolver, "Unic", uri)
          applied = writeForegroundClipboard(app, clip) { version ->
            clipboardAvailable() && foregroundFocusProvider?.invoke() == true &&
              clipboardChangeGeneration.get() == generation && version == before
          }
          if (!applied) {
            tmpFile.delete()
            reportApplyFailure(eng, token, "conflict", outcome = "deferred")
            reported = true
            return "{\"applied\":false}"
          }
        } else {
          if (ticket.optBoolean("derive_png")) {
            eng.deriveClipboardPNG(ticketJSON, tmpFile.canonicalPath)
          } else {
            val expObj = JSONObject(eng.exportHistoryPartToFile(historyID, "image/png", tmpFile.canonicalPath))
            if (expObj.optJSONObject("part")?.optString("mime") != "image/png") {
              tmpFile.delete()
              reportApplyFailure(eng, token, "unsupported")
              reported = true
              throw UnsupportedOperationException("history image MIME cannot be applied to clipboard")
            }
          }
          appliedFingerprint = fileImageFingerprint(tmpFile)
          applied = writeImageToClipboardAware(app, tmpFile)
        }
        cleanupOldClipboardFiles(clipDir)
      } else {
        val previewJSON = eng.readHistoryFullText(historyID, 4194304L)
        val text = JSONObject(previewJSON).optString("text", "")
        if (text.isNotEmpty()) {
          appliedFingerprint = "text:${sha256Hex(text.toByteArray(Charsets.UTF_8))}"
          applied = writeTextToClipboardAware(app, text)
        }
      }

      if (!applied) {
        reportApplyFailure(eng, token, if (!isForeground) "permission_denied" else "unsupported")
        reported = true
        throw UnsupportedOperationException("clipboard content could not be applied")
      }

      if (observedClipboardVersion == null) {
        reportUnverifiedClipboardWrite(app, eng, token)
        reported = true
        return "{\"applied\":false}"
      }
      lastAppliedFingerprint = appliedFingerprint
      lastObservedFingerprint = appliedFingerprint

      reportVerifiedWrite(eng, token, pngLease ?: leaseID, image)
      reported = true
      return "{\"applied\":true}"
    } finally {
      if (!reported) {
        reportApplyFailure(eng, token, "internal")
      }
      pngLease?.let { try { eng.releaseContent(it) } catch (_: Exception) {} }
      try { eng.releaseContent(leaseID) } catch (_: Exception) {}
    }
  }

  private fun clipboardAvailable(): Boolean = isForeground && hasActivityWindowFocus

  private fun dispatchClipboard(request: mobile.ClipboardRequest) {
    engineScope.launch {
      val app = appContext
      val eng = engine
      if (request.active() && app != null && eng != null && clipboardAvailable() &&
        runCatching { externalClipboard(app, eng, request) }.getOrDefault(false)
      ) return@launch
      request.complete("", "", "", null)
    }
  }

  private fun externalClipboard(app: Context, eng: Engine, request: mobile.ClipboardRequest): Boolean {
    if (!onMainSync { foregroundFocusProvider?.invoke() == true } || shareSessionActive) return false
    if (request.lease().isEmpty()) {
      val (snapshot, version) = readAndroidClipboard(app, explicit = true)
      if (version == null) return false
      when (snapshot) {
        is AndroidClipSnapshot.Text -> request.complete(version, snapshot.text, snapshot.html, null)
        is AndroidClipSnapshot.ImageUri -> {
          val limit = 16 * 1024 * 1024
          val png = app.contentResolver.openInputStream(snapshot.uri)?.use { input ->
            val out = java.io.ByteArrayOutputStream()
            val buffer = ByteArray(65536)
            while (request.active()) {
              val count = input.read(buffer)
              if (count < 0) break
              if (out.size() + count > limit) return false
              out.write(buffer, 0, count)
            }
            out.toByteArray()
          } ?: return false
          if (png.size < 8 || !png.copyOf(8).contentEquals(byteArrayOf(-119,80,78,71,13,10,26,10))) return false
          request.complete(version, "", "", png)
        }
        else -> request.complete(version, "", "", null)
      }
      return true
    }
    val allow: (String?) -> Boolean = { request.active() && isForeground && foregroundFocusProvider?.invoke() == true }
    val data = request.payload()
    val fingerprint = if (request.format() == "image/png") {
      val dir = File(resolvedCacheDir ?: File(app.cacheDir, "unic-cache").canonicalPath, "clipboard").apply { mkdirs() }
      val file = File(dir, "clip-${UUID.randomUUID()}.png")
      file.writeBytes(data)
      val uri = FileProvider.getUriForFile(app, "${app.packageName}.unic.fileprovider", file)
      if (!writeForegroundClipboard(app, ClipData.newUri(app.contentResolver, "Unic", uri), allow)) {
        file.delete()
        return false
      }
      cleanupOldClipboardFiles(dir)
      fileImageFingerprint(file)
    } else {
      if (!writeForegroundClipboard(app, ClipData.newPlainText("Unic", String(data, Charsets.UTF_8)), allow)) return false
      "text:${sha256Hex(data)}"
    }
    val version = observedClipboardVersion ?: return false
    lastAppliedFingerprint = fingerprint
    lastObservedFingerprint = fingerprint
    setObservationBaseline(eng, request.lease())
    request.complete(version, "", "", null)
    return true
  }

  private fun writeTextToClipboardAware(
    app: Context,
    text: String,
    allowWrite: ((String?) -> Boolean)? = null,
  ): Boolean {
    overlayController?.suppressLogcatBriefly()
    if (!isForeground) {
      val method = BackgroundSyncPrefs.clipboardAccessMethod(app)
      if (method == ClipboardAccessMethod.SHIZUKU && shizukuController?.hasPermission() == true) {
        if (shizukuController?.writeTextSync(text, allowWrite, ::rememberClipboardWrite) == true) return true
      } else if (overlayController?.hasOverlayPermission() == true) {
        if (overlayController?.writeTextSync(text, allowWrite, ::rememberClipboardWrite) == true) return true
      }
      return false
    }
    val clip = ClipData.newPlainText("Unic", text)
    return writeForegroundClipboard(app, clip, allowWrite)
  }

  private fun writeImageToClipboardAware(
    app: Context,
    destFile: File,
    allowWrite: ((String?) -> Boolean)? = null,
  ): Boolean {
    overlayController?.suppressLogcatBriefly()
    val contentUri = FileProvider.getUriForFile(app, "${app.packageName}.unic.fileprovider", destFile)
    if (!isForeground) {
      if (overlayController?.hasOverlayPermission() == true) {
        return overlayController?.writeImageUriSync(contentUri, allowWrite, ::rememberClipboardWrite) == true
      }
      return false
    }
    val clip = ClipData.newUri(app.contentResolver, "Unic", contentUri)
    return writeForegroundClipboard(app, clip, allowWrite)
  }

  private fun writeForegroundClipboard(app: Context, clip: ClipData, allowWrite: ((String?) -> Boolean)?): Boolean =
    onMainSync {
      val cm = app.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return@onMainSync false
      val writeId = clip.markClipboardWrite()
      if (allowWrite != null) {
        val version = runCatching {
          val current = cm.primaryClip
          if (current == null && cm.hasPrimaryClip()) null else androidClipboardVersion(current)
        }.getOrNull()
        if (!allowWrite(version)) return@onMainSync false
      }
      cm.setPrimaryClip(clip)
      rememberClipboardWrite(runCatching { verifiedClipboardWriteVersion(cm.primaryClip, writeId) }.getOrNull())
      true
    }

  private fun rememberClipboardWrite(version: String?) {
    observedClipboardVersion = version
  }

  private fun reportUnverifiedClipboardWrite(app: Context, eng: Engine, token: String) {
    reportApplyFailure(eng, token, "conflict", outcome = "deferred")
    lastAppliedFingerprint = null
    lastObservedFingerprint = null
    foregroundClipboardNeedsSync = true
    if (isForeground) foregroundFocusProvider?.let { syncForegroundClipboard(app, eng, it) }
  }

  // ---------------------------------------------------------------------------
  // Monitors: Network, PrimaryClipListener, Screen state
  // ---------------------------------------------------------------------------

  private fun syncAndroidDefaultRoute(app: Context): Boolean {
    val cm = app.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return false
    var bestScore = -1
    var bestIfName = ""
    var bestGateway = ""
    var bestAddrs = ""
    @Suppress("DEPRECATION")
    val candidates = runCatching { cm.allNetworks.toList() }.getOrDefault(emptyList())
    for (network in candidates) {
      val caps = runCatching { cm.getNetworkCapabilities(network) }.getOrNull() ?: continue
      if (!caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) continue
      if (caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) continue
      val lp = runCatching { cm.getLinkProperties(network) }.getOrNull() ?: continue
      val ifName = lp.interfaceName?.trim().orEmpty()
      if (ifName.isEmpty()) continue
      val score = when {
        caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> 30
        caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> 20
        caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> 10
        else -> 1
      }
      if (score <= bestScore) continue
      bestScore = score
      bestIfName = ifName
      bestGateway = lp.routes
        .firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }
        ?.gateway?.hostAddress.orEmpty()
      bestAddrs = lp.linkAddresses
        .mapNotNull { it.address?.hostAddress?.substringBefore('%') }
        .sorted()
        .joinToString(",")
    }
    runCatching { Mobile.updateAndroidDefaultRoute(bestIfName, bestGateway) }
    val sig = "$bestIfName|$bestGateway|$bestAddrs"
    val changed = sig != lastDefaultRouteSignature
    lastDefaultRouteSignature = sig
    return changed
  }

  private fun startNetworkMonitor(app: Context) {
    if (networkCallback != null) return
    val cm = app.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
    val cb = object : ConnectivityManager.NetworkCallback() {
      override fun onAvailable(network: Network) {
        engineScope.launch {
          syncAndroidDefaultRoute(app)
          reconcileRuntimeState(app)
          reconcileBackgroundMonitors(app)
          refreshHostCapabilities(app)
          try { engine?.notifyNetworkChanged() } catch (_: Exception) {}
        }
      }

      override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
        engineScope.launch {
          val routeChanged = syncAndroidDefaultRoute(app)
          reconcileRuntimeState(app)
          reconcileBackgroundMonitors(app)
          refreshHostCapabilities(app)
          if (routeChanged) {
            try { engine?.notifyNetworkChanged() } catch (_: Exception) {}
          }
        }
      }

      override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
        engineScope.launch {
          val routeChanged = syncAndroidDefaultRoute(app)
          reconcileRuntimeState(app)
          reconcileBackgroundMonitors(app)
          refreshHostCapabilities(app)
          if (routeChanged) {
            try { engine?.notifyNetworkChanged() } catch (_: Exception) {}
          }
        }
      }

      override fun onLost(network: Network) {
        engineScope.launch {
          syncAndroidDefaultRoute(app)
          reconcileRuntimeState(app)
          reconcileBackgroundMonitors(app)
          refreshHostCapabilities(app)
          try { engine?.notifyNetworkChanged() } catch (_: Exception) {}
        }
      }
    }
    try {
      cm.registerDefaultNetworkCallback(cb)
      connectivityManager = cm
      networkCallback = cb
    } catch (_: Exception) {
    }
  }

  private fun stopNetworkMonitor() {
    val cb = networkCallback ?: return
    val cm = connectivityManager
    networkCallback = null
    connectivityManager = null
    try {
      cm?.unregisterNetworkCallback(cb)
    } catch (_: Exception) {
    }
  }

  private fun startClipboardListener(app: Context) {
    if (clipListener != null) return
    mainHandler.post {
      if (clipListener != null) return@post
      val cm = app.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return@post
      val listener = ClipboardManager.OnPrimaryClipChangedListener {
        clipboardChangeGeneration.incrementAndGet()
        if (shareSessionActive) return@OnPrimaryClipChangedListener
        if (!isForeground) {
          // While backgrounded, attempting to inspect primaryClip is what prompts Android's
          // ClipboardService to log the denial line for our package when `overlay-event` is active.
          if (BackgroundSyncPrefs.clipboardAccessMethod(app) == ClipboardAccessMethod.OVERLAY_EVENT) {
            runCatching { cm.primaryClip }
          }
          return@OnPrimaryClipChangedListener
        }
        resetForegroundClipboardReadRetry()
        engineScope.launch {
          val eng = engine ?: return@launch
          if (!isForeground || shareSessionActive) return@launch
          if (BackgroundSyncPrefs.automaticCapture(app)) {
            try {
              if (foregroundClipboardNeedsSync) {
                foregroundFocusProvider?.let { syncForegroundClipboard(app, eng, it) }
              } else {
                if (!onMainSync { foregroundFocusProvider?.invoke() == true }) return@launch
                val (snapshot, version) = readAndroidClipboard(app)
                val result = observeClipSnapshot(app, eng, snapshot, explicit = false)
                rememberClipboardRead(snapshot, version, result)
              }
            } catch (_: Exception) {
            }
          }
        }
      }
      cm.addPrimaryClipChangedListener(listener)
      clipboardManager = cm
      clipListener = listener
    }
  }

  private fun stopClipboardListener() {
    val listener = clipListener ?: return
    val cm = clipboardManager
    clipListener = null
    clipboardManager = null
    mainHandler.post {
      try {
        cm?.removePrimaryClipChangedListener(listener)
      } catch (_: Exception) {
      }
    }
  }

  private fun startScreenReceiver(app: Context) {
    if (screenReceiver != null) return
    val receiver = object : BroadcastReceiver() {
      override fun onReceive(context: Context, intent: Intent) {
        // The engine worker may be waiting for overlay focus during unlock.
        when (intent.action) {
          Intent.ACTION_SCREEN_OFF -> updateScreenInteractiveState(app, screenOff = true)
          Intent.ACTION_SCREEN_ON, Intent.ACTION_USER_PRESENT -> updateScreenInteractiveState(app)
        }
      }
    }
    val filter = IntentFilter().apply {
      addAction(Intent.ACTION_SCREEN_OFF)
      addAction(Intent.ACTION_SCREEN_ON)
      addAction(Intent.ACTION_USER_PRESENT)
    }
    try {
      if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
        // SystemUI can send USER_PRESENT from a different UID than the system server.
        // Keep this exported filter limited to these three protected broadcasts.
        app.registerReceiver(receiver, filter, Context.RECEIVER_EXPORTED)
      } else {
        @Suppress("UnspecifiedRegisterReceiverFlag")
        app.registerReceiver(receiver, filter)
      }
      screenReceiver = receiver
    } catch (_: Exception) {
    }
  }

  private fun stopScreenReceiver() {
    val receiver = screenReceiver ?: return
    screenReceiver = null
    try {
      appContext?.unregisterReceiver(receiver)
    } catch (_: Exception) {
    }
  }

  private fun updateScreenInteractiveState(app: Context, screenOff: Boolean = false) {
    // Startup runs on the engine worker and can overlap a screen-off broadcast.
    synchronized(screenStateLock) {
      val interactive = !screenOff && isScreenInteractive(app)
      overlayController?.setScreenInteractive(interactive)
      shizukuController?.setScreenInteractive(interactive)
      resourceCollector?.recordStateSnapshot(screenState = if (interactive) "on" else "off")
    }
    engineScope.launch {
      resourceCollector?.onStateTransition(engine)
    }
  }

  private fun isScreenInteractive(app: Context): Boolean {
    val pm = app.getSystemService(Context.POWER_SERVICE) as? PowerManager
    val km = app.getSystemService(Context.KEYGUARD_SERVICE) as? KeyguardManager
    return (pm?.isInteractive ?: true) && (km?.isKeyguardLocked != true)
  }

  // ---------------------------------------------------------------------------
  // Clipboard reading, staging & utilities
  // ---------------------------------------------------------------------------

  private fun recordBackgroundFailure(app: Context) {
    if (backgroundFailures >= 3) return
    backgroundFailures++
    if (backgroundFailures == 3) RestartNotifier.showClipboardFailure(app)
  }

  private fun clearBackgroundFailures(app: Context) {
    if (backgroundFailures >= 3) RestartNotifier.cancelClipboardFailure(app)
    backgroundFailures = 0
  }

  private fun clipboardWarning(stage: String, error: Exception): String {
    val raw = (error as? ClipboardCaptureFailure)?.code
      ?: runCatching { JSONObject(error.message.orEmpty()).optString("code") }.getOrNull()
    val code = when (raw) {
      "invalid_argument", "invalid_state", "conflict", "suspended", "unavailable",
      "permission_denied", "resource_expired", "limit_exceeded", "resource_exhausted",
      "timeout", "cancelled", "source_changed", "unsupported", "internal" -> raw
      else -> "unknown"
    }
    val warning = "$stage:$code"
    val now = android.os.SystemClock.elapsedRealtime()
    if (warning != lastClipboardWarning || now - lastClipboardWarningAt >= 60_000L) {
      Log.w(TAG, "Clipboard $warning")
      lastClipboardWarning = warning
      lastClipboardWarningAt = now
    }
    return code
  }

  private fun observeChange(
    eng: Engine, leaseID: String, copyID: String?, version: String?, fingerprint: String,
    explicit: Boolean = false, sendToken: CancelToken? = null,
  ): String {
    ensureEmptyObservationBaseline(eng)
    return advanceObservation(eng, leaseID, version ?: fingerprint, {
      lastObservedFingerprint = fingerprint
      observedClipboardVersion = version
      localClipboardChanged = true
    }) { next ->
      val request = JSONObject()
        .put("epoch", observation.epoch)
        .put("sequence", next.toString())
        .put("mode", "change")
        .put("lease_id", leaseID)
      if (explicit) request.put("user_initiated", true)
      if (copyID != null) request.put("copy_id", copyID)
      if (sendToken == null) eng.observeClipboard(request.toString())
      else eng.observeClipboardWithToken(sendToken, request.toString())
    }
  }

  internal fun <Result> advanceObservation(
    eng: Engine, leaseID: String, copy: String? = null, recovered: () -> Unit = {}, submit: (Long) -> Result,
  ): Result = try {
    observation.advance(copy, submit)
  } catch (error: Exception) {
    try {
      setObservationBaseline(eng, leaseID)
      recovered()
    } catch (failure: Exception) {
      clipboardWarning("baseline", failure)
    }
    throw error
  }

  private fun reportVerifiedWrite(eng: Engine, token: String, leaseID: String, image: Boolean) {
    val payload = JSONObject().put("token", token).put("outcome", "applied").put("epoch", observation.epoch)
    if (observation.epoch.isEmpty()) {
      eng.reportApplyResult(payload.put("sequence", "0").toString())
      return
    }
    payload.put("baseline_lease_id", leaseID)
    if (image) observedClipboardVersion?.let { payload.put("copy_id", imageCopyId(it)) }
    advanceObservation(eng, leaseID) { next ->
      eng.reportApplyResult(payload.put("sequence", next.toString()).toString())
    }
  }

  private fun ensureEmptyObservationBaseline(eng: Engine) {
    if (observation.epoch.isNotEmpty() && !observation.uncertain) return
    setObservationBaseline(eng)
  }

  private fun setObservationBaseline(eng: Engine, leaseID: String? = null) {
    val newEpoch = "android-${UUID.randomUUID().toString().take(12)}"
    val req = JSONObject()
      .put("epoch", newEpoch)
      .put("sequence", "1")
      .put("mode", "baseline")
      .put("lease_id", leaseID)
    observation.baseline(newEpoch) { eng.observeClipboard(req.toString()) }
  }

  private fun rememberClipboardRead(snapshot: AndroidClipSnapshot, version: String?, result: String): Boolean {
    if (version == null) return false
    val reason = JSONObject(result).optString("reason")
    if (reason == "stale") return false
    if (version == EMPTY_CLIPBOARD_VERSION ||
      (snapshot !is AndroidClipSnapshot.Empty && reason != "empty_or_unsupported" && reason != "share_session")
    ) {
      if (observedClipboardVersion != version) localClipboardChanged = true
      observedClipboardVersion = version
      return true
    }
    return false
  }

  private fun readAndroidClipboard(ctx: Context, explicit: Boolean = false): Pair<AndroidClipSnapshot, String?> {
    return onMainSync {
      val cm = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
        ?: return@onMainSync AndroidClipSnapshot.Empty to null
      val clip = try {
        cm.primaryClip
      } catch (error: Exception) {
        if (explicit) throw error
        return@onMainSync AndroidClipSnapshot.Empty to null
      }
      // A null read can mean either an empty clipboard or an OS focus denial.
      // Do not advance the foreground observation baseline without ClipData.
      val version = clip?.let(::androidClipboardVersion)
      if (clip == null || clip.itemCount <= 0) return@onMainSync AndroidClipSnapshot.Empty to version
      val item = clip.getItemAt(0)
      val uri = item.uri
      if (uri != null) {
        val advertisedMimes = (0 until clip.description.mimeTypeCount)
          .map { index -> clip.description.getMimeType(index) }
        val providerMime = if (clip.itemCount == 1 && uri.scheme == ContentResolver.SCHEME_CONTENT &&
          advertisedMimes.none { it.startsWith("image/", ignoreCase = true) }
        ) runCatching { ctx.contentResolver.getType(uri) }.getOrNull() else null
        val mimes = advertisedMimes.plus(providerMime.orEmpty())
          .filter { it.startsWith("image/", ignoreCase = true) }
        if (mimes.isNotEmpty()) {
          return@onMainSync AndroidClipSnapshot.ImageUri(uri, mimes, version) to version
        }
      }
      val text = item.coerceToText(ctx)?.toString()
      if (!text.isNullOrEmpty() && !text.trim().startsWith("unic-pair:")) {
        return@onMainSync AndroidClipSnapshot.Text(text, item.htmlText ?: "", version) to version
      }
      AndroidClipSnapshot.Empty to version
    }
  }

  private fun stageAndroidClipboardSnapshot(
    eng: Engine,
    ctx: Context,
    snap: AndroidClipSnapshot,
  ): Pair<String, String>? {
    return when (snap) {
      is AndroidClipSnapshot.Empty -> null
      is AndroidClipSnapshot.Text -> {
        val fp = "text:${sha256Hex(snap.text.toByteArray(Charsets.UTF_8))}"
        val handleJSON = eng.importText(snap.text, snap.html, "android-cb:$fp")
        val leaseID = JSONObject(handleJSON).optString("lease_id", "")
        if (leaseID.isEmpty()) null else Pair(fp, leaseID)
      }
      is AndroidClipSnapshot.StagedImageFile -> {
        if (!snap.file.exists() || snap.file.length() <= 0L) {
          throw clipboardSourceError("unavailable", "clipboard image is unavailable")
        }
        val digest = MessageDigest.getInstance("SHA-256")
        stageClipboardImage(eng, snap.mimes, AndroidContentFileOpener(
          ctx, Uri.fromFile(snap.file), snap.file.length(), "staged:${snap.file.length()}",
          digest,
        ), digest)
      }
      is AndroidClipSnapshot.ImageUri -> {
        if (snap.uri.scheme != ContentResolver.SCHEME_CONTENT) {
          throw clipboardSourceError("invalid_argument", "invalid clipboard image source")
        }
        val size = runCatching { clipboardImageFileMetadata(ctx, snap.uri).second }.getOrNull()
          ?.takeIf { it >= 0L } ?: runCatching {
            ctx.contentResolver.openAssetFileDescriptor(snap.uri, "r")?.use { it.length }
          }.getOrNull()?.takeIf { it >= 0L } ?: -1L
        val digest = MessageDigest.getInstance("SHA-256")
        stageClipboardImage(eng, snap.mimes, AndroidContentFileOpener(
          ctx, snap.uri, size, "size:$size;uri:${snap.uri.hashCode()}",
          digest,
        ), digest)
      }
    }
  }

  private fun stageClipboardImage(
    eng: Engine,
    mimes: List<String>,
    opener: AndroidContentFileOpener,
    digest: MessageDigest,
  ): Pair<String, String> {
    val offers = JSONArray().apply { mimes.forEach { put(JSONObject().put("token", it)) } }
    val request = JSONObject()
      .put("offers", offers)
      .put("supported", JSONArray(listOf("image/png", "image/jpeg", "image/tiff", "image/webp", "image/gif", "image/heic", "image/heif")))
      .put("owner_ordered", false)
    val decision = JSONObject(Mobile.decideImageCapture(request.toString()))
    if (decision.optString("action") != "read_encoded") {
      throw clipboardSourceError(decision.optString("code", "unsupported"), "unsupported clipboard image")
    }
    val mime = decision.getString("mime")
    val maxBytes = decision.getLong("max_bytes")
    val imported = try {
      eng.importRepresentationSource(mime, "", maxBytes, opener)
    } catch (error: Exception) {
      val reported = runCatching { JSONObject(error.message.orEmpty()).optString("code") }.getOrNull()
      val code = when (reported) {
        "invalid_argument", "limit_exceeded", "permission_denied", "unsupported",
        "unavailable", "source_changed" -> reported
        else -> "unavailable"
      }
      throw clipboardSourceError(code, "cannot import clipboard image")
    }
    val leaseID = JSONObject(imported).optString("lease_id")
    if (leaseID.isEmpty()) throw clipboardSourceError("unavailable", "cannot import clipboard image")
    return digest.imageFingerprint() to leaseID
  }

  private fun clipboardImageFileMetadata(ctx: Context, uri: Uri): Pair<String?, Long?> {
    val columns = arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
    return ctx.contentResolver.query(uri, columns, null, null, null)?.use { cursor ->
      if (!cursor.moveToFirst()) return@use null to null
      val nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
      val sizeIndex = cursor.getColumnIndex(OpenableColumns.SIZE)
      val name = if (nameIndex >= 0 && !cursor.isNull(nameIndex)) cursor.getString(nameIndex) else null
      val size = if (sizeIndex >= 0 && !cursor.isNull(sizeIndex)) cursor.getLong(sizeIndex) else null
      name to size
    } ?: (null to null)
  }

  private inline fun <T> readClipboardSource(read: () -> T): T = try {
    read()
  } catch (_: SecurityException) {
    throw clipboardSourceError("permission_denied", "cannot read clipboard content")
  } catch (_: Exception) {
    throw clipboardSourceError("unavailable", "cannot read clipboard content")
  }

  private fun clipboardSourceError(code: String, message: String): ClipboardCaptureFailure =
    ClipboardCaptureFailure(code, message)

  private fun MessageDigest.imageFingerprint(): String =
    "img:" + digest().joinToString("") { "%02x".format(it) }

  private fun fileImageFingerprint(file: File): String {
    val digest = MessageDigest.getInstance("SHA-256")
    file.inputStream().use { input ->
      val buffer = ByteArray(64 * 1024)
      while (true) {
        val count = input.read(buffer)
        if (count < 0) break
        if (count > 0) digest.update(buffer, 0, count)
      }
    }
    return digest.imageFingerprint()
  }

  private fun reportApplyFailure(eng: Engine, token: String, errorCode: String, outcome: String = "failed") {
    try {
      val payload = JSONObject()
        .put("token", token)
        .put("outcome", outcome)
        .put("error_code", errorCode)
      eng.reportApplyResult(payload.toString())
    } catch (_: Exception) {
    }
  }

  private fun cleanupOldClipboardFiles(dir: File) {
    val files = dir.listFiles()?.sortedByDescending { it.lastModified() } ?: return
    if (files.size <= 5) return
    for (f in files.drop(5)) {
      try { f.delete() } catch (_: Exception) {}
    }
  }

  private fun imageExtensionForMime(mime: String?): String {
    return when (mime?.lowercase()) {
      "image/png" -> "png"
      "image/jpeg", "image/jpg" -> "jpg"
      "image/tiff" -> "tiff"
      "image/webp" -> "webp"
      "image/gif" -> "gif"
      "image/heic" -> "heic"
      "image/heif" -> "heif"
      else -> throw UnsupportedOperationException("unsupported clipboard image MIME")
    }
  }

  private fun <T> onMainSync(block: () -> T): T {
    if (Looper.myLooper() == Looper.getMainLooper()) {
      return block()
    }
    val latch = CountDownLatch(1)
    var value: T? = null
    var failure: Throwable? = null
    mainHandler.post {
      try {
        value = block()
      } catch (t: Throwable) {
        failure = t
      } finally {
        latch.countDown()
      }
    }
    latch.await()
    failure?.let { throw it }
    @Suppress("UNCHECKED_CAST")
    return value as T
  }
}
