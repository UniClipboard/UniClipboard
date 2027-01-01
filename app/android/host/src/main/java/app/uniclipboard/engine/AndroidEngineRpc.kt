package app.uniclipboard.engine

import android.app.usage.StorageStatsManager
import android.content.Context
import android.content.ContentResolver
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.system.Os
import android.system.OsConstants
import androidx.core.net.toUri
import mobile.CancelToken
import mobile.Engine
import mobile.FileDescriptorResolver
import mobile.FileOpener
import mobile.FileStream
import mobile.ImagePreviewEncoder
import mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.UUID
import java.security.MessageDigest

/** Engine operations used by the Android UI without loading the Go binding there. */
@Suppress("UNUSED_PARAMETER") // The original UI calls pass null for these cancellation tokens.
internal class AndroidEngineClient(private val invoke: (String, JSONArray) -> String) {
  private fun call(method: String, vararg args: Any?): String =
    invoke(method, bridgeArgs(*args))

  private fun command(method: String, vararg args: Any) {
    call(method, *args)
  }

  val nativeSyncStatus: String get() = call("getNativeSyncStatus")
  fun setCapture(value: Boolean) = command("setAutomaticCapture", value)
  fun setApply(value: Boolean) = command("setAutoApplyReceived", value)
  fun setSmsCapture(enabled: Boolean) = call("setSmsCodeAutoCaptureEnabled", enabled).toBooleanStrict()
  fun resolveRestriction() = call("resolveBackgroundClipboardRestriction").toBooleanStrict()
  fun requestShizuku() = call("requestShizukuPermission").toBooleanStrict()
  fun openShizuku() = call("openShizukuAppOrGuide").toBooleanStrict()
  fun configureBackground(patch: String) = call("updateBackgroundSyncConfig", patch)

  val state: String get() = call("getState")
  val capabilities: String get() = call("getCapabilities")
  val telemetryState: String get() = call("getTelemetryState")
  val diagnosticLogLevelState: String get() = call("getDiagnosticLogLevelState")
  val fileCacheState: String get() = call("getFileCacheState")
  fun prepareHistorySave(id: String): String = call("prepareHistorySave", id)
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

  fun importText(text: String, html: String, observationKey: String, sendSessionID: String? = null): String =
    call("importText", text, html, observationKey, sendSessionID)

  fun importFileSource(
    name: String, mime: String, uri: String, size: Long, version: String, requireNonEmpty: Boolean,
    sendSessionID: String? = null, documentPicker: Boolean = false,
  ): String = call("importFileSource", name, mime, uri, size, version, sendSessionID, requireNonEmpty, documentPicker)

  fun releaseContent(leaseID: String) = command("releaseContent", leaseID)
  fun commitContent(requestJSON: String, sendSessionID: String? = null): String =
    call("commitContent", requestJSON, sendSessionID)

  fun commitSharedItem(path: String, deviceIDsJSON: String): String =
    call("commitSharedItem", path, deviceIDsJSON)

  fun resendHistoryItem(requestJSON: String, sendSessionID: String?): String =
    call("resendHistoryItem", requestJSON, sendSessionID)

  fun clearHistoryPreviews() = command("clearHistoryPreviews")
  fun reconcileHistoryPreviews() = command("reconcileHistoryPreviews")
  fun refreshRelay() = command("refreshRelay")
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

  // Only a random token crosses Binder. Neither the display name nor the caller supplies a path.
  fun <T> withPreviewSource(context: Context, historyID: String, decode: (File) -> T): T {
    val token = UUID.randomUUID()
    val file = previewSource(context, token)
    return try {
      command("stagePreviewSource", historyID, token.toString())
      decode(file)
    } finally {
      file.delete()
    }
  }

  fun updateHistoryItem(requestJSON: String): String = call("updateHistoryItem", requestJSON)
  fun deleteHistoryItem(historyID: String, expectedRevision: String) =
    command("deleteHistoryItem", historyID, expectedRevision)

  fun listHistoryTags(): String = call("listHistoryTags")
  fun searchHistory(token: Nothing?, requestJSON: String): String = call("searchHistory", requestJSON)
  fun countHistorySearches(token: Nothing?, requestJSON: String): String =
    call("countHistorySearches", requestJSON)

  fun externalAccess(command: String): String = call("externalAccess", command)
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
  fun nearby(requestJSON: String): String = call("nearby", requestJSON)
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

internal fun systemPreviewMime(name: String): String? = when (name.substringAfterLast('.', "").lowercase()) {
  "gif" -> "image/gif"
  "webp" -> "image/webp"
  "bmp" -> "image/bmp"
  "avif" -> "image/avif"
  else -> null
}

private fun previewSource(context: Context, token: UUID) = File(context.cacheDir, "preview-$token.tmp")

// Local image files only. Recheck the leased part before copying, even after a metadata hit.
private fun stagePreviewSource(context: Context, engine: Engine, historyID: String, token: UUID) {
  val handle = JSONObject(engine.retainHistoryContent(historyID))
  val lease = handle.getString("lease_id")
  try {
    val parts = handle.getJSONObject("content").getJSONArray("parts")
    require(parts.length() == 1)
    val part = parts.getJSONObject(0)
    require(part.getString("kind") == "file" && systemPreviewMime(part.getString("name")) != null)
    val size = part.getLong("size")
    require(size in 1L..(32L shl 20))
    check(engine.exportPartToFile(lease, part.getString("id"), previewSource(context, token).path) == size)
  } finally {
    engine.releaseContent(lease)
  }
}

/** Explicit dispatch for the private Android Engine transport. */
internal object AndroidEngineRpc {
  fun invoke(
    context: Context, engine: Engine, method: String, args: JSONArray, sendToken: CancelToken? = null,
  ): String =
    when (method) {
      "getState" -> engine.state
      "getCapabilities" -> engine.capabilities
      "getTelemetryState" -> engine.telemetryState
      "getDiagnosticLogLevelState" -> engine.diagnosticLogLevelState
      "getFileCacheState" -> storageUsage(context, engine)
      "prepareHistorySave" -> engine.prepareHistorySave(args.getString(0))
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
      "importFileSource" -> importFileSource(context, engine, args)
      "releaseContent" -> command { engine.releaseContent(args.getString(0)) }
      "commitContent" -> engine.commitContent(sendToken, sendRequest(args, sendToken))
      "commitSharedItem" -> engine.commitSharedItem(args.getString(0), args.getString(1))
      "resendHistoryItem" -> engine.resendHistoryItem(sendToken, sendRequest(args, sendToken))
      "clearHistoryPreviews" -> command { engine.clearHistoryPreviews() }
      "reconcileHistoryPreviews" -> command { engine.reconcileHistoryPreviews() }
      "refreshRelay" -> command { engine.refreshRelay() }
      "historyFileMetadata" -> engine.historyFileMetadata(args.getString(0))
      "listHistoryFolder" -> engine.listHistoryFolder(args.getString(0), args.getLong(1))
      "stageHistoryExport" -> engine.stageHistoryExport(args.getString(0), args.getBoolean(1))
      "listHistory" -> engine.listHistory(args.getString(0))
      "getHistoryItem" -> engine.getHistoryItem(args.getString(0))
      "readHistoryTextPreview" -> engine.readHistoryTextPreview(args.getString(0), args.getLong(1))
      "readHistoryFullText" -> engine.readHistoryFullText(args.getString(0), args.getLong(1))
      "stagePreviewSource" -> command {
        stagePreviewSource(context, engine, args.getString(0), UUID.fromString(args.getString(1)))
      }
      "exportHistoryImagePreview" -> {
        val historyID = args.getString(0)
        engine.exportHistoryImagePreviewWithEncoder(historyID, AndroidHeifPreviewEncoder)
      }
      "updateHistoryItem" -> engine.updateHistoryItem(args.getString(0))
      "deleteHistoryItem" -> command {
        engine.deleteHistoryItem(args.getString(0), args.getString(1))
      }
      "listHistoryTags" -> engine.listHistoryTags()
      "searchHistory" -> engine.searchHistory(null, args.getString(0))
      "countHistorySearches" -> engine.countHistorySearches(null, args.getString(0))
      "externalAccess" -> engine.externalAccess(args.getString(0))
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
      "nearby" -> engine.nearby(args.getString(0))
      "approveDevice" -> engine.approveDevice(args.getString(0))
      "renameDevice" -> engine.renameDevice(args.getString(0))
      "setBindingSync" -> engine.setBindingSync(args.getString(0))
      "unpairDevice" -> command { engine.unpairDevice(args.getString(0), args.getLong(1)) }
      "listCandidates" -> engine.listCandidates()
      "pairCandidate" -> engine.pairCandidate(args.getString(0))
      "ignoreCandidate" -> command { engine.ignoreCandidate(args.getString(0), args.getBoolean(1)) }
      else -> throw IllegalArgumentException("unknown Android Engine method")
    }

  private fun storageUsage(context: Context, engine: Engine): String {
    val local = engine.storageUsage
    val info = context.applicationInfo
    val stats = try {
      context.getSystemService(StorageStatsManager::class.java)?.queryStatsForUid(info.storageUuid, info.uid)
    } catch (_: Exception) {
      null
    } ?: return local
    // Android includes cache in dataBytes. Keep the Engine's database and inbox breakdown.
    return JSONObject(local)
      .put("total_bytes", stats.appBytes + stats.dataBytes)
      .put("app_bytes", stats.appBytes)
      .put("cache_bytes", stats.cacheBytes)
      .toString()
  }

  private fun sendRequest(args: JSONArray, sendToken: CancelToken?): String {
    val request = args.getString(0)
    if (sendToken == null) return request
    return JSONObject(request).put("cancel_on_context", true).toString()
  }

  private inline fun command(action: () -> Unit): String {
    action()
    return ""
  }

  private fun importFileSource(context: Context, engine: Engine, args: JSONArray): String {
    val name = args.getString(0)
    val mime = args.getString(1)
    val uri = args.getString(2).toUri()
    val minimumSize = if (args.getBoolean(6)) 1L else 0L
    val size = args.getLong(3).takeIf { it >= minimumSize } ?: runCatching {
      context.contentResolver.openAssetFileDescriptor(uri, "r")?.use { it.length }
    }.getOrNull()?.takeIf { it >= minimumSize }
    val version = args.getString(4)
    if (size != null) {
      if (args.optBoolean(7) && needsLANReference(engine, size)) {
        val resolver = AndroidFileDescriptorResolver(context)
        if (resolver.retain(uri, size)) return engine.importFileReference(name, mime, size, uri.toString())
      }
      return engine.importFileSource(name, mime, true, AndroidContentFileOpener(context, uri, size, version))
    }

    // Some providers supply a stream with no length. Bound local staging by
    // the Engine's local file import limit.
    val maxBytes = Mobile.fileImportMaxBytes()
    val staged = try {
      File.createTempFile("unic-picked-file-", ".tmp", context.cacheDir)
    } catch (_: IOException) {
      throw fileImportError("unavailable", "cannot stage selected file")
    }
    try {
      try {
        val input = context.contentResolver.openInputStream(uri)
          ?: throw fileImportError("unavailable", "cannot read selected file")
        input.use { source ->
          staged.outputStream().use { output ->
            val buffer = ByteArray(64 * 1024)
            var remaining = maxBytes
            while (true) {
              val count = source.read(buffer)
              if (count < 0) break
              if (count == 0) throw IOException("selected file stream made no progress")
              if (count > remaining) {
                throw fileImportError("limit_exceeded", "selected file exceeds the import size limit")
              }
              output.write(buffer, 0, count)
              remaining -= count
            }
          }
        }
      } catch (_: SecurityException) {
        throw fileImportError("permission_denied", "cannot read selected file")
      } catch (_: IllegalArgumentException) {
        throw fileImportError("invalid_argument", "invalid selected file")
      } catch (_: IOException) {
        throw fileImportError("unavailable", "cannot stage selected file")
      }
      val stagedSize = staged.length()
      if (stagedSize < minimumSize) throw fileImportError("invalid_argument", "selected image is empty")
      return engine.importFileSource(
        name, mime, true, AndroidContentFileOpener(context, Uri.fromFile(staged), stagedSize, version),
      )
    } finally {
      staged.delete()
    }
  }

  private fun fileImportError(code: String, message: String): IllegalStateException =
    IllegalStateException(JSONObject().put("code", code).put("message", message).toString())

  private fun needsLANReference(engine: Engine, size: Long): Boolean {
    val sync = JSONObject(engine.state).getJSONObject("settings").getJSONObject("value").getJSONObject("sync")
    val limit = sync.getLong("cross_network_file_max_bytes")
    return sync.getJSONObject("lan_direct").getBoolean("enabled") && (limit == 0L || size > limit)
  }
}

/** Decodes just the preview in the Engine owner process. */
private object AndroidHeifPreviewEncoder : ImagePreviewEncoder {
  override fun encodeImagePreview(sourcePath: String, destinationPath: String, maxEdge: Long) {
    require(maxEdge in 1L..Int.MAX_VALUE.toLong()) { "invalid image preview size" }
    val bitmap = ImageDecoder.decodeBitmap(ImageDecoder.createSource(File(sourcePath))) { decoder, info, _ ->
      require(info.mimeType == "image/heif" || info.mimeType == "image/heic") { "invalid HEIF image" }
      val width = info.size.width
      val height = info.size.height
      require(width > 0 && height > 0) { "invalid HEIF image dimensions" }
      val longest = maxOf(width, height)
      if (longest > maxEdge) {
        decoder.setTargetSize(
          maxOf(1, (width * maxEdge / longest).toInt()),
          maxOf(1, (height * maxEdge / longest).toInt()),
        )
      }
      decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
    }
    try {
      File(destinationPath).outputStream().use { output ->
        if (!bitmap.compress(Bitmap.CompressFormat.PNG, 100, output)) {
          throw IOException("cannot encode HEIF preview")
        }
      }
    } finally {
      bitmap.recycle()
    }
  }
}

/** Reads app-granted content URIs directly in the Engine owner process. */
internal class AndroidContentFileOpener(
  private val context: Context,
  private val uri: Uri,
  private val fileSize: Long,
  private val fileVersion: String,
  private val digest: MessageDigest? = null,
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
        if (count < 0) return ByteArray(0)
        if (count == 0) throw IOException("content stream made no progress")
        digest?.update(buffer, 0, count)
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

/** Reopens durable SAF selections in the Engine owner process. */
internal class AndroidFileDescriptorResolver(context: Context) : FileDescriptorResolver {
  private val resolver = context.applicationContext.contentResolver

  fun retain(uri: Uri, size: Long): Boolean = runCatching {
    if (uri.scheme != ContentResolver.SCHEME_CONTENT) return false
    openSeekable(uri).use { descriptor ->
      if (descriptor.statSize != size) return false
    }
    resolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION)
    hasReadGrant(uri)
  }.getOrDefault(false)

  override fun openFileDescriptor(reference: String): Long {
    val uri = reference.toUri()
    if (uri.scheme != ContentResolver.SCHEME_CONTENT || !hasReadGrant(uri)) {
      throw IOException("document read access is unavailable")
    }
    return openSeekable(uri).use { it.detachFd().toLong() }
  }

  private fun hasReadGrant(uri: Uri): Boolean =
    resolver.persistedUriPermissions.any { it.uri == uri && it.isReadPermission }

  private fun openSeekable(uri: Uri): ParcelFileDescriptor {
    val descriptor = resolver.openFileDescriptor(uri, "r") ?: throw IOException("document is unavailable")
    try {
      val file = descriptor.fileDescriptor
      if (!OsConstants.S_ISREG(Os.fstat(file).st_mode)) throw IOException("document is not a regular file")
      Os.lseek(file, 0, OsConstants.SEEK_SET)
      return descriptor
    } catch (error: Exception) {
      runCatching { descriptor.close() }
      throw error
    }
  }
}
