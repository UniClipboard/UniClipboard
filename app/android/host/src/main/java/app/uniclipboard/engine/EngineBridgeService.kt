package app.uniclipboard.engine

import android.app.Service
import android.content.Intent
import android.os.Binder
import android.os.IBinder
import android.os.Process
import android.os.RemoteException
import kotlinx.coroutines.runBlocking
import mobile.CancelToken
import mobile.MigrationProgressSink
import mobile.MigrationSession
import mobile.Mobile
import mobile.SecretProvider
import org.json.JSONArray
import org.json.JSONObject
import java.io.FileDescriptor
import java.io.PrintWriter
import java.util.UUID

/** Binds the visible UI to the Engine owner without changing the foreground service lifetime. */
class EngineBridgeService : Service() {
  @Volatile private var client: IEngineUi? = null
  @Volatile private var migrationCancel: CancelToken? = null
  private var clientDeath: IBinder.DeathRecipient? = null
  private val reports = AndroidSupportReports()
  private var migration: MigrationSession? = null
  private val sendSessions = mutableMapOf<String, CancelToken>()

  // The development shell can check networking while another Activity covers the UI.
  override fun dump(fd: FileDescriptor, writer: PrintWriter, args: Array<out String>) {
    if (packageName != DEVELOPMENT_PACKAGE) return super.dump(fd, writer, args)
    val runtime = runCatching { JSONObject(UnicEngineHost.engine?.state ?: return).getString("runtime") }
      .getOrNull() ?: return
    writer.println("unic.runtime=$runtime")
  }

  private val listener = object : UnicEngineUiListener {
    override fun onEngineEvent(eventJSON: String) {
      emit {
        if (eventJSON.length <= EngineBridgePayload.INLINE_CHARS) it.event(eventJSON)
        else it.resync("overflow")
      }
    }

    override fun onEngineResync(reason: String) = emit { it.resync(reason) }
    override fun onBackgroundSyncStateChanged(reason: String) = emit { it.backgroundChanged(reason) }
  }

  private inline fun emit(send: (IEngineUi) -> Unit) {
    val ui = client ?: return
    try {
      send(ui)
    } catch (_: RemoteException) {
      detachClient(ui.asBinder())
    }
  }

  private fun hasWindowFocus(): Boolean = try {
    client?.hasWindowFocus() == true
  } catch (_: RemoteException) {
    false
  }

  @Synchronized
  private fun attachClient(ui: IEngineUi, shareSessionActive: Boolean) {
    val binder = ui.asBinder()
    if (client?.asBinder() == binder) return
    client?.asBinder()?.let(::detachClient)
    val death = IBinder.DeathRecipient { detachClient(binder) }
    binder.linkToDeath(death, 0)
    clientDeath = death
    client = ui
    if (shareSessionActive) UnicEngineHost.setShareSessionActive(true)
    UnicEngineHost.attachUi(applicationContext, listener)
  }

  @Synchronized
  private fun detachClient(binder: IBinder) {
    if (client?.asBinder() != binder) return
    clientDeath?.let { binder.unlinkToDeath(it, 0) }
    clientDeath = null
    client = null
    reports.close()
    migrationCancel?.cancel()
    sendSessions.values.forEach { it.cancel() }
    sendSessions.clear()
    UnicEngineHost.detachUi(listener)
  }

  private val bridge = object : IEngineBridge.Stub() {
    override fun attach(ui: IEngineUi, shareSessionActive: Boolean) {
      checkCaller()
      attachClient(ui, shareSessionActive)
    }

    override fun detach(ui: IEngineUi) {
      checkCaller()
      detachClient(ui.asBinder())
    }

    override fun call(ui: IEngineUi, method: String, input: EngineBridgePayload): EngineBridgePayload = try {
      checkCaller()
      checkClient(ui)
      val args = JSONArray(input.text())
      val result = when (method) {
        "openReports" -> synchronized(this@EngineBridgeService) {
          checkClient(ui)
          reports.open(applicationContext, args.getString(0))
        }
        "closeReports" -> effect { reports.close(args.getString(0)) }
        "reportAction" -> reports.run(args.getString(0), args.getString(1), args.getLong(2))
        // A submission may still occupy the engine dispatcher when the sheet closes.
        "beginSendSession" -> beginSendSession(ui)
        "cancelSendSession" -> effect { cancelSendSession(ui, args.getString(0)) }
        "cancelSetupMigration" -> {
          migrationCancel?.cancel()
          ""
        }
        // These Engine methods snapshot their state before doing network I/O.
        "getCloudStatus", "getCloudRelayUsage" -> invokeEngine(method, args)
        else -> runBlocking(UnicEngineHost.engineDispatcher) {
          checkClient(ui)
          dispatch(method, args, sendToken(ui, method, args))
        }
      }
      EngineBridgePayload.create(applicationContext, result)
    } catch (error: Exception) {
      EngineBridgePayload.create(applicationContext, error.message ?: "engine operation failed", failure = true)
    } finally {
      runCatching { input.close() }
    }
  }

  override fun onBind(intent: Intent?): IBinder = bridge

  override fun onDestroy() {
    client?.asBinder()?.let(::detachClient)
    super.onDestroy()
  }

  private fun checkCaller() {
    if (Binder.getCallingUid() != Process.myUid()) throw SecurityException("engine bridge requires app UID")
  }

  private fun checkClient(ui: IEngineUi) {
    if (client?.asBinder() != ui.asBinder()) throw invalidState("engine client is detached")
  }

  private fun invalidState(message: String): IllegalStateException =
    IllegalStateException(JSONObject().put("code", "invalid_state").put("message", message).toString())

  @Synchronized
  private fun beginSendSession(ui: IEngineUi): String {
    checkClient(ui)
    val id = UUID.randomUUID().toString()
    sendSessions[id] = Mobile.newCancelToken()
    return id
  }

  private fun cancelSendSession(ui: IEngineUi, id: String) {
    val token = synchronized(this) {
      checkClient(ui)
      sendSessions.remove(id)
    }
    token?.cancel()
  }

  private fun sendToken(ui: IEngineUi, method: String, args: JSONArray): CancelToken? {
    val id = when (method) {
      "commitContent", "resendHistoryItem", "observeCurrentForegroundClipboard" -> args.nullableString(1)
      "importText" -> args.nullableString(3)
      "importFileSource" -> args.nullableString(5)
      else -> null
    } ?: return null
    return synchronized(this) {
      checkClient(ui)
      sendSessions[id] ?: throw IllegalStateException(
        JSONObject().put("code", "cancelled").put("message", "send session is closed").toString(),
      )
    }
  }

  private fun invokeEngine(method: String, args: JSONArray, sendToken: CancelToken? = null): String {
    val engine = UnicEngineHost.engine ?: throw invalidState("engine is not initialized")
    return AndroidEngineRpc.invoke(applicationContext, engine, method, args, sendToken)
  }

  private fun setup(args: JSONArray): MigrationSession = migration ?: Mobile.openSetupFlow(
    args.getString(0), args.getString(1)
  ).also {
    it.configureLegacyMobile(args.getString(2))
    UnicStartup.profileResolved(args.getString(0))
    migration = it
  }

  private fun dispatch(method: String, args: JSONArray, sendToken: CancelToken?): String {
    val app = applicationContext
    return when (method) {
      "foreground" -> effect {
        if (args.getBoolean(0)) UnicEngineHost.onActivityEntersForeground(app, ::hasWindowFocus)
        else {
          reports.close()
          UnicEngineHost.onActivityEntersBackground(app)
        }
      }
      "foregroundFocus" -> effect { UnicEngineHost.onActivityWindowFocusGained(app, ::hasWindowFocus) }
      "initialize" -> UnicEngineHost.initializeEngine(
        app, args.getString(0), args.getString(1), args.nullableString(2),
        args.nullableString(3), ::hasWindowFocus,
      )
      "shutdown" -> effect { UnicEngineHost.shutdownForMigrationOrExplicitStop(app) }
      "getBackgroundSyncEnabled" -> BackgroundSyncPrefs.isEffectivelyEnabled(app).toString()
      "nativeClipboardDefaults" -> effect { BackgroundSyncPrefs.initializeNativeDefaults(app) }
      "getNativeSyncStatus" -> JSONObject(UnicEngineHost.getBackgroundSyncStatusJSON(app))
        .put("sms_permission", app.checkSelfPermission(android.Manifest.permission.RECEIVE_SMS) ==
          android.content.pm.PackageManager.PERMISSION_GRANTED)
        .put("sms_enabled", SmsCodeCaptureSetting.isEnabled(app))
        .put("automatic_capture", BackgroundSyncPrefs.automaticCapture(app))
        .put("auto_apply_received", BackgroundSyncPrefs.autoApplyReceived(app))
        .toString()
      "getBackgroundSyncStatus" -> UnicEngineHost.getBackgroundSyncStatusJSON(app)
      "updateBackgroundSyncConfig" -> UnicEngineHost.updateBackgroundSyncConfig(app, args.getString(0))
      "requestShizukuPermission" -> UnicEngineHost.requestShizukuPermission(app).toString()
      "openShizukuAppOrGuide" -> UnicEngineHost.openShizukuAppOrGuide(app).toString()
      "resolveBackgroundClipboardRestriction" -> UnicEngineHost.resolveBackgroundClipboardRestriction(app).toString()
      "setAutomaticCapture" -> effect { UnicEngineHost.setAutomaticCapture(app, args.getBoolean(0)) }
      "setAutoApplyReceived" -> effect { UnicEngineHost.setAutoApplyReceived(app, args.getBoolean(0)) }
      "getSmsCodeAutoCaptureEnabled" -> SmsCodeCaptureSetting.isEnabled(app).toString()
      "setSmsCodeAutoCaptureEnabled" -> SmsCodeCaptureSetting.setEnabled(app, args.getBoolean(0)).toString()
      "markSelfAppliedText" -> effect {
        if (UnicEngineHost.engine == null) throw invalidState("engine is not initialized")
        UnicEngineHost.markSelfAppliedText(args.getString(0))
      }
      "applyReceivedToClipboard" ->
        UnicEngineHost.applyReceivedToClipboard(app, args.getString(0), automatic = args.getBoolean(1))
      "applyHistoryToClipboard" -> UnicEngineHost.applyHistoryToClipboard(app, args.getString(0))
      "beginIncomingShare" -> effect { UnicEngineHost.beginIncomingShare() }
      "finishIncomingShare" -> effect { UnicEngineHost.finishIncomingShare() }
      "setShareSessionActive" -> effect { UnicEngineHost.setShareSessionActive(args.getBoolean(0)) }
      "observeCurrentForegroundClipboard" ->
        UnicEngineHost.observeCurrentForegroundClipboard(app, args.getBoolean(0), sendToken)
      "setupState" -> setup(args).state
      "detectSetupSource" -> setup(args).detectSource(args.getString(3))
      "selectSetupSource" -> setup(args).selectSource(args.getString(3))
      "beginLaterMigration" -> effect {
        UnicEngineHost.shutdownForMigrationOrExplicitStop(app)
        setup(args).beginLaterMigration()
      }
      "runSetupMigration" -> runMigration(setup(args), args.nullableString(3))
      "markSetupComplete" -> effect { setup(args).markComplete() }
      "startupEntry" -> effect { UnicStartup.beginUiActivity(args.getString(0), args.getLong(1)) }
      "startupForeground" -> effect { UnicStartup.didEnterForeground() }
      "startupResume" -> effect { UnicStartup.resumeFocusedHome() }
      "startupKind" -> effect { UnicStartup.kind(args.getString(0)) }
      "startupPhase" -> effect { UnicStartup.phase(args.getString(0)) }
      "startupFinish" -> effect { UnicStartup.finish(args.getString(0)) }
      "startupBackground" -> effect { UnicStartup.cancelOnBackground() }
      else -> invokeEngine(method, args, sendToken)
    }
  }

  private fun runMigration(session: MigrationSession, passphrase: String?): String {
    val token = Mobile.newCancelToken()
    migrationCancel = token
    val secret = passphrase?.takeIf { it.isNotEmpty() }?.toByteArray()
    try {
      return session.run(token, secret, object : SecretProvider {
        override fun readSecret(service: String?, account: String?): ByteArray {
          error("v1 secret must be entered via passphrase on android")
        }
      }, MigrationProgressSink { stage, processed, total ->
        emit { it.migrationProgress(stage.orEmpty(), processed, total) }
      })
    } finally {
      secret?.fill(0)
      migrationCancel = null
    }
  }

  private inline fun effect(block: () -> Unit): String {
    block()
    return ""
  }

  private fun JSONArray.nullableString(index: Int): String? = if (isNull(index)) null else getString(index)
}
