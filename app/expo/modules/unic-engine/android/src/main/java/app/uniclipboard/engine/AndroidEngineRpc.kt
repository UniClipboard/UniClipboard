package app.uniclipboard.engine

import android.content.Context
import android.net.Uri
import mobile.Engine
import mobile.FileOpener
import mobile.FileStream
import org.json.JSONArray
import java.io.File

/** Engine operations used by the Android UI without loading the Go binding there. */
@Suppress("UNUSED_PARAMETER") // The original UI calls pass null for these cancellation tokens.
internal class AndroidEngineClient(private val invoke: (String, JSONArray) -> String) {
  private fun call(method: String, vararg args: Any): String =
    invoke(method, JSONArray(args.toList()))

  private fun command(method: String, vararg args: Any) {
    call(method, *args)
  }

  val state: String get() = call("getState")
  val capabilities: String get() = call("getCapabilities")
  val telemetryState: String get() = call("getTelemetryState")
  val diagnosticLogLevelState: String get() = call("getDiagnosticLogLevelState")
  val fileCacheState: String get() = call("getFileCacheState")
  val pairingCode: String get() = call("getPairingCode")

  fun setTelemetryEnabled(enabled: Boolean): String = call("setTelemetryEnabled", enabled)
  fun exportRecentDiagnosticLogs(): String = call("exportRecentDiagnosticLogs")
  fun recordException(payloadJSON: String) = command("recordException", payloadJSON)
  fun setLocalLogLevelOverride(level: String, seconds: Long, reset: Boolean): String =
    call("setLocalLogLevelOverride", level, seconds, reset)

  fun exportDiagnosticArchive(metaJSON: String): String = call("exportDiagnosticArchive", metaJSON)
  fun updateSettings(requestJSON: String): String = call("updateSettings", requestJSON)
  fun getCloudStatus(): String = call("getCloudStatus")
  fun getCloudRelayUsage(): String = call("getCloudRelayUsage")
  fun finishCloudLogin(requestJSON: String): String = call("finishCloudLogin", requestJSON)
  fun ensureCloudRelay(): String = call("ensureCloudRelay")
  fun logoutCloud(): String = call("logoutCloud")
  fun deleteCloudAccount(): String = call("deleteCloudAccount")

  fun importText(text: String, html: String, observationKey: String): String =
    call("importText", text, html, observationKey)

  fun importImage(path: String): String = call("importImage", path)
  fun importFileSource(name: String, mime: String, uri: String, size: Long, version: String): String =
    call("importFileSource", name, mime, uri, size, version)

  fun releaseContent(leaseID: String) = command("releaseContent", leaseID)
  fun commitContent(token: Nothing?, requestJSON: String): String =
    call("commitContent", requestJSON)

  fun commitSharedItem(path: String, deviceIDsJSON: String): String =
    call("commitSharedItem", path, deviceIDsJSON)

  fun resendHistoryItem(token: Nothing?, requestJSON: String): String =
    call("resendHistoryItem", requestJSON)

  fun clearHistoryPreviews() = command("clearHistoryPreviews")
  fun reconcileHistoryPreviews() = command("reconcileHistoryPreviews")
  fun refreshRelay() = command("refreshRelay")
  fun requestDERPTransition(rollback: Boolean) = command("requestDERPTransition", rollback)
  fun exportDERPRecovery(peerID: String, fingerprint: String): String = call("exportDERPRecovery", peerID, fingerprint)
  fun joinDERPRecovery(ticket: String, fingerprint: String) = command("joinDERPRecovery", ticket, fingerprint)
  fun historyFileMetadata(historyID: String): String = call("historyFileMetadata", historyID)
  fun listHistoryFolder(historyID: String, limit: Long): String =
    call("listHistoryFolder", historyID, limit)

  fun stageHistoryExport(historyID: String, imagesOnly: Boolean): String =
    call("stageHistoryExport", historyID, imagesOnly)

  fun listHistory(requestJSON: String): String = call("listHistory", requestJSON)
  fun getHistoryItem(historyID: String): String = call("getHistoryItem", historyID)
  fun readHistoryTextPreview(historyID: String, maxBytes: Long): String =
    call("readHistoryTextPreview", historyID, maxBytes)

  fun readHistoryFullText(historyID: String, maxBytes: Long): String =
    call("readHistoryFullText", historyID, maxBytes)

  fun exportHistoryImagePreview(historyID: String): String =
    call("exportHistoryImagePreview", historyID)

  fun updateHistoryItem(requestJSON: String): String = call("updateHistoryItem", requestJSON)
  fun deleteHistoryItem(historyID: String, expectedRevision: String) =
    command("deleteHistoryItem", historyID, expectedRevision)

  fun listHistoryTags(): String = call("listHistoryTags")
  fun searchHistory(token: Nothing?, requestJSON: String): String = call("searchHistory", requestJSON)
  fun countHistorySearches(token: Nothing?, requestJSON: String): String =
    call("countHistorySearches", requestJSON)

  fun listReceived(): String = call("listReceived")
  fun dismissReceived(receiptID: String) = command("dismissReceived", receiptID)
  fun listActions(): String = call("listActions")
  fun runAction(token: Nothing?, requestJSON: String): String = call("runAction", requestJSON)

  fun createPairingCode(token: Nothing?): String = call("createPairingCode")
  fun cancelPairingCode() = command("cancelPairingCode")
  fun exportPairingTicket(token: Nothing?): String = call("exportPairingTicket")
  fun joinByCode(token: Nothing?, requestJSON: String): String = call("joinByCode", requestJSON)
  fun joinByTicket(token: Nothing?, requestJSON: String): String = call("joinByTicket", requestJSON)
  fun getOperation(operationID: String): String = call("getOperation", operationID)
  fun listDevices(): String = call("listDevices")
  fun approveDevice(requestJSON: String): String = call("approveDevice", requestJSON)
  fun renameDevice(requestJSON: String): String = call("renameDevice", requestJSON)
  fun setBindingSync(requestJSON: String): String = call("setBindingSync", requestJSON)
  fun unpairDevice(deviceID: String, expectedRevision: Long) =
    command("unpairDevice", deviceID, expectedRevision)

  fun listCandidates(): String = call("listCandidates")
  fun pairCandidate(requestJSON: String): String = call("pairCandidate", requestJSON)
  fun ignoreCandidate(deviceID: String, ignored: Boolean) =
    command("ignoreCandidate", deviceID, ignored)
}

/** Explicit dispatch for the private Android Engine transport. */
internal object AndroidEngineRpc {
  fun invoke(context: Context, engine: Engine, method: String, args: JSONArray): String =
    when (method) {
      "getState" -> engine.state
      "getCapabilities" -> engine.capabilities
      "getTelemetryState" -> engine.telemetryState
      "getDiagnosticLogLevelState" -> engine.diagnosticLogLevelState
      "getFileCacheState" -> engine.fileCacheState
      "getPairingCode" -> engine.pairingCode
      "setTelemetryEnabled" -> engine.setTelemetryEnabled(args.getBoolean(0))
      "exportRecentDiagnosticLogs" -> engine.exportRecentDiagnosticLogs()
      "recordException" -> command { engine.recordException(args.getString(0)) }
      "setLocalLogLevelOverride" ->
        engine.setLocalLogLevelOverride(args.getString(0), args.getLong(1), args.getBoolean(2))
      "exportDiagnosticArchive" -> engine.exportDiagnosticArchive(args.getString(0))
      "updateSettings" -> engine.updateSettings(args.getString(0))
      "getCloudStatus" -> engine.getCloudStatus()
      "getCloudRelayUsage" -> engine.getCloudRelayUsage()
      "finishCloudLogin" -> engine.finishCloudLogin(args.getString(0))
      "ensureCloudRelay" -> engine.ensureCloudRelay()
      "logoutCloud" -> engine.logoutCloud()
      "deleteCloudAccount" -> engine.deleteCloudAccount()
      "importText" -> engine.importText(args.getString(0), args.getString(1), args.getString(2))
      "importImage" -> importImage(context, engine, args.getString(0))
      "importFileSource" -> {
        val opener = AndroidContentFileOpener(
          context,
          Uri.parse(args.getString(2)),
          args.getLong(3),
          args.getString(4),
        )
        engine.importFileSource(args.getString(0), args.getString(1), true, opener)
      }
      "releaseContent" -> command { engine.releaseContent(args.getString(0)) }
      "commitContent" -> engine.commitContent(null, args.getString(0))
      "commitSharedItem" -> engine.commitSharedItem(args.getString(0), args.getString(1))
      "resendHistoryItem" -> engine.resendHistoryItem(null, args.getString(0))
      "clearHistoryPreviews" -> command { engine.clearHistoryPreviews() }
      "reconcileHistoryPreviews" -> command { engine.reconcileHistoryPreviews() }
      "refreshRelay" -> command { engine.refreshRelay() }
      "requestDERPTransition" -> command { engine.requestDERPTransition(args.getBoolean(0)) }
      "exportDERPRecovery" -> engine.exportDERPRecovery(args.getString(0), args.getString(1))
      "joinDERPRecovery" -> command { engine.joinDERPRecovery(args.getString(0), args.getString(1)) }
      "historyFileMetadata" -> engine.historyFileMetadata(args.getString(0))
      "listHistoryFolder" -> engine.listHistoryFolder(args.getString(0), args.getLong(1))
      "stageHistoryExport" -> engine.stageHistoryExport(args.getString(0), args.getBoolean(1))
      "listHistory" -> engine.listHistory(args.getString(0))
      "getHistoryItem" -> engine.getHistoryItem(args.getString(0))
      "readHistoryTextPreview" -> engine.readHistoryTextPreview(args.getString(0), args.getLong(1))
      "readHistoryFullText" -> engine.readHistoryFullText(args.getString(0), args.getLong(1))
      "exportHistoryImagePreview" -> engine.exportHistoryImagePreview(args.getString(0))
      "updateHistoryItem" -> engine.updateHistoryItem(args.getString(0))
      "deleteHistoryItem" -> command {
        engine.deleteHistoryItem(args.getString(0), args.getString(1))
      }
      "listHistoryTags" -> engine.listHistoryTags()
      "searchHistory" -> engine.searchHistory(null, args.getString(0))
      "countHistorySearches" -> engine.countHistorySearches(null, args.getString(0))
      "listReceived" -> engine.listReceived()
      "dismissReceived" -> command { engine.dismissReceived(args.getString(0)) }
      "listActions" -> engine.listActions()
      "runAction" -> engine.runAction(null, args.getString(0))
      "createPairingCode" -> engine.createPairingCode(null)
      "cancelPairingCode" -> command { engine.cancelPairingCode() }
      "exportPairingTicket" -> engine.exportPairingTicket(null)
      "joinByCode" -> engine.joinByCode(null, args.getString(0))
      "joinByTicket" -> engine.joinByTicket(null, args.getString(0))
      "getOperation" -> engine.getOperation(args.getString(0))
      "listDevices" -> engine.listDevices()
      "approveDevice" -> engine.approveDevice(args.getString(0))
      "renameDevice" -> engine.renameDevice(args.getString(0))
      "setBindingSync" -> engine.setBindingSync(args.getString(0))
      "unpairDevice" -> command { engine.unpairDevice(args.getString(0), args.getLong(1)) }
      "listCandidates" -> engine.listCandidates()
      "pairCandidate" -> engine.pairCandidate(args.getString(0))
      "ignoreCandidate" -> command { engine.ignoreCandidate(args.getString(0), args.getBoolean(1)) }
      else -> throw IllegalArgumentException("unknown Android Engine method")
    }

  private inline fun command(action: () -> Unit): String {
    action()
    return ""
  }

  private fun importImage(context: Context, engine: Engine, path: String): String {
    val image = File(path).canonicalFile
    val cachePrefix = context.cacheDir.canonicalPath + File.separator
    require(image.path.startsWith(cachePrefix) && image.isFile) { "image staging file is invalid" }
    return engine.importBytes("image/png", "", image.readBytes())
  }
}

/** Reads app-granted content URIs directly in the Engine owner process. */
internal class AndroidContentFileOpener(
  private val context: Context,
  private val uri: Uri,
  private val fileSize: Long,
  private val fileVersion: String,
) : FileOpener {
  override fun open(): FileStream {
    val stream = context.contentResolver.openInputStream(uri)
      ?: throw IllegalStateException("cannot open content uri")
    return object : FileStream {
      @Volatile private var closed = false

      override fun readChunk(maxBytes: Long): ByteArray {
        if (closed || maxBytes <= 0) return ByteArray(0)
        val size = maxBytes.coerceAtMost(262144).toInt()
        val buffer = ByteArray(size)
        val count = stream.read(buffer, 0, size)
        if (count <= 0) return ByteArray(0)
        return if (count == size) buffer else buffer.copyOf(count)
      }

      override fun close() {
        if (closed) return
        closed = true
        runCatching { stream.close() }
      }
    }
  }

  override fun size(): Long = fileSize

  override fun version(): String = fileVersion
}
