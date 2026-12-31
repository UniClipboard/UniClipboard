package app.uniclipboard.engine

import android.Manifest
import android.app.Activity
import android.app.usage.StorageStatsManager
import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentResolver
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.icu.text.BreakIterator
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.PersistableBundle
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.provider.Settings
import android.view.WindowManager
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import expo.modules.interfaces.permissions.PermissionsStatus
import expo.modules.kotlin.Promise
import expo.modules.kotlin.exception.CodedException
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import expo.modules.kotlin.functions.Queues
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.util.Locale
import java.util.UUID
import java.util.concurrent.CountDownLatch
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

private const val REQ_PICK_SETUP_FOLDER = 0x5501
private const val REQ_PICK_UPLOAD_FILE = 0x5502
private const val REQ_PICK_IMAGE = 0x5503
private const val REQ_SAVE_FILES = 0x5504
private const val REQ_SCAN_QR = 0x5505

class UnicEngineModule : Module() {
  private val engineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO.limitedParallelism(1))
  private val mainHandler = Handler(Looper.getMainLooper())

  private var stagedMigrationSource: File? = null
  private var stagedMigrationURI: Uri? = null
  private val incomingShare by lazy { IncomingShare(appContextOrThrow()) }
  private val coldShareCaptured = AtomicBoolean()
  @Volatile private var shareSessionActive = false
  @Volatile private var migrationRunning = false
  @Volatile private var updateRunning = false
  @Volatile private var foreground = false
  private var mainResumed = false
  private var bridge: EngineBridgeConnection? = null
  private var destroyed = false
  private val engineClient = AndroidEngineClient(::remote)
  private val pendingUiWork = AtomicInteger()
  private val updateScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
  private val appUpdateManager = AppUpdateManager()
  private val smoothnessMonitor = AndroidSmoothnessMonitor()

  private var pendingFolderPromise: Promise? = null
  private var pendingFile: FileRequest? = null

  private data class FileRequest(val promise: Promise, val deviceIdsJSON: String?, val sendSessionID: String?)
  private data class ImageRequest(val promise: Promise, val cameraFile: File? = null)
  private data class PickerCommit(val start: () -> Unit, val cancel: () -> Unit)
  private data class ExportFile(
    val source: File, val name: String, val mime: String, val input: FileInputStream? = null,
  )
  private class StagedExport(val directory: File, val files: List<ExportFile>) {
    fun close() {
      files.forEach { runCatching { it.input?.close() } }
      directory.deleteRecursively()
    }
  }
  private data class ExportRequest(
    val promise: Promise,
    val staged: StagedExport,
    val resultBuilder: ((Boolean) -> Any)? = null,
  )

  private var pendingPickerCommit: PickerCommit? = null
  private var pendingImage: ImageRequest? = null
  private var pendingQRScan: Promise? = null
  private var pendingExport: ExportRequest? = null

  private val uiListener = object : IEngineUi.Stub() {
    override fun hasWindowFocus(): Boolean = AndroidUiLifecycle.windowFocused

    override fun event(value: String) {
      runCatching { sendEvent("onEngineEvent", mapOf("event" to value)) }
    }

    override fun resync(reason: String) {
      runCatching { sendEvent("onEngineResync", mapOf("reason" to reason)) }
    }

    override fun backgroundChanged(reason: String) {
      engineScope.launch { runCatching { refreshBackgroundStatus() } }
      runCatching { sendEvent("onBackgroundSyncStateChanged", mapOf("reason" to reason)) }
    }

    override fun migrationProgress(stage: String, processed: Long, total: Long) {
      runCatching {
        sendEvent("onMigrationProgress", mapOf("stage" to stage, "processed" to processed, "total" to total))
      }
    }
  }

  private val visibilityListener: (Boolean) -> Unit = { visible ->
    foreground = visible
    engineScope.launch {
      runCatching {
        remote("foreground", visible)
        remote(if (visible) "startupForeground" else "startupBackground")
        if (visible) refreshBackgroundStatus()
      }
    }
  }

  private val focusGainedListener: () -> Unit = {
    if (foreground) engineScope.launch {
      runCatching { remote("foregroundFocus") }
    }
  }

  @Synchronized
  private fun connection(): EngineBridgeConnection {
    check(!destroyed) { "engine client is closed" }
    return bridge ?: EngineBridgeConnection(
      appContextOrThrow(), uiListener, { foreground }, { shareSessionActive },
    ) {
      AndroidUiLifecycle.setBackgroundServiceRunning(false)
      uiListener.resync("service_disconnected")
    }.also { bridge = it }
  }

  private fun remote(method: String, args: JSONArray): String = connection().call(method, args)

  private fun remote(method: String, vararg args: Any?): String = remote(method, bridgeArgs(*args))

  private fun setup(method: String, vararg args: Any?): String =
    remote(method, dataDirectoryPath(), defaultV1DirectoryPath(), legacyMobileConfigJSON(), *args)

  private fun refreshBackgroundStatus(): String =
    remote("getBackgroundSyncStatus").also(::applyBackgroundStatus)

  private fun applyBackgroundStatus(value: String) {
    val status = JSONObject(value)
    AndroidUiLifecycle.setBackgroundServiceRunning(status.optBoolean("running"))
    val exclude = status.optBoolean("exclude_from_recents")
    mainHandler.post {
      val activity = appContext.currentActivity ?: return@post
      BackgroundSyncRecents.apply(activity, activity, exclude)
    }
  }

  private fun startup(method: String, vararg args: Any?) {
    engineScope.launch { runCatching { remote(method, *args) } }
  }

  private fun formatGoError(err: Throwable): String {
    val raw = err.message ?: ""
    try {
      val obj = JSONObject(raw)
      val code = obj.optString("code", "internal")
      return "[unic:$code] $raw"
    } catch (_: Exception) {
      val fallback = JSONObject()
        .put("code", "internal")
        .put("message", "operation failed")
        .toString()
      return "[unic:internal] $fallback"
    }
  }

  private fun moduleException(err: Throwable): CodedException {
    return CodedException("UnicEngineError", formatGoError(err), err)
  }

  private fun rawCodeException(code: String, message: String): CodedException {
    val json = JSONObject().put("code", code).put("message", message).toString()
    return CodedException("UnicEngineError", "[unic:$code] $json", null)
  }

  private fun launchSystemSettings(action: String): Boolean {
    val activity = appContext.currentActivity ?: return false
    return runCatching {
      activity.startActivity(Intent(action, Uri.parse("package:${activity.packageName}")))
    }.isSuccess
  }

  private fun appContextOrThrow(): Context {
    return appContext.reactContext ?: throw rawCodeException("invalid_state", "react context unavailable")
  }

  private fun privateDerpMapOverride(): String? {
    val raw = launchOverride("UNIC_TAILCAT_DERP_MAP_URL")?.trim() ?: return null
    val uri = runCatching { java.net.URI(raw) }.getOrNull() ?: return null
    val scheme = uri.scheme?.lowercase() ?: return null
    if (scheme != "http" && scheme != "https") return null
    val host = uri.host?.lowercase() ?: return null
    val addr = runCatching { java.net.InetAddress.getByName(host) }.getOrNull()
    val allowed = host == "localhost" || (addr != null && (addr.isLoopbackAddress || addr.isSiteLocalAddress))
    return if (allowed) raw else null
  }

  private fun launchOverride(key: String): String? = mobileLaunchOverride(appContext.currentActivity, key)

  private fun resolveDir(envName: String, fallback: File): String {
    val override = launchOverride(envName)
    val dir = if (override != null) File(override) else fallback
    if (!dir.exists()) {
      dir.mkdirs()
    }
    return dir.canonicalPath
  }

  private fun dataDirectoryPath(): String {
    val ctx = appContextOrThrow()
    return resolveDir("UNIC_MOBILE_DATA_DIR", File(ctx.filesDir, "unic-v2"))
  }

  private fun cacheDirectoryPath(): String {
    val ctx = appContextOrThrow()
    return resolveDir("UNIC_MOBILE_CACHE_DIR", File(ctx.cacheDir, "unic-cache"))
  }

  private fun defaultV1DirectoryPath(): String {
    val override = launchOverride("UNIC_MOBILE_V1_DIR")
    if (override != null) {
      return try { File(override).canonicalPath } catch (_: Exception) { override }
    }
    val ctx = appContextOrThrow()
    val fallback = File(ctx.filesDir, "UniClipboard")
    return try { fallback.canonicalPath } catch (_: Exception) { fallback.absolutePath }
  }

  private fun legacyMobileConfigJSON(): String {
    val ctx = appContextOrThrow()
    ctx.getExternalFilesDir(null)
    val dbCandidates = org.json.JSONArray()
    val attachmentRoots = org.json.JSONArray()

    fun putPath(arr: org.json.JSONArray, file: File) {
      val path = try { file.canonicalPath } catch (_: Exception) { file.absolutePath }
      arr.put(path)
    }

    launchOverride("UNIC_MOBILE_LEGACY_DB")?.let { putPath(dbCandidates, File(it)) }
    putPath(dbCandidates, File(File(ctx.filesDir, "SQLite"), "uniclipboard.db"))
    putPath(dbCandidates, ctx.getDatabasePath("uniclipboard.db"))

    launchOverride("UNIC_MOBILE_LEGACY_ATTACHMENTS")?.split(File.pathSeparatorChar)?.forEach { segment ->
      val trimmed = segment.trim()
      if (trimmed.isNotEmpty()) putPath(attachmentRoots, File(trimmed))
    }
    putPath(attachmentRoots, File(ctx.filesDir, "clipboards"))
    putPath(attachmentRoots, File(ctx.cacheDir, "temp_files"))

    return JSONObject()
      .put("database_candidates", dbCandidates)
      .put("attachment_roots", attachmentRoots)
      .toString()
  }

  private fun requireEngine(): AndroidEngineClient = engineClient

  private fun setKeepScreenOn(enabled: Boolean) {
    val activity = appContext.currentActivity ?: return
    mainHandler.post {
      if (enabled) {
        activity.window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
      } else {
        activity.window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
      }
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

  private fun selectMigrationTree(uri: Uri): JSONObject {
    val context = appContextOrThrow()
    val staged = stageMigrationTree(context, uri, File(context.cacheDir, "unic-migration-source"))
    try {
      val result = JSONObject(setup("selectSetupSource", staged.canonicalPath))
      clearStagedMigrationSource()
      stagedMigrationSource = staged
      stagedMigrationURI = uri
      return result
    } finally {
      if (stagedMigrationSource != staged) staged.deleteRecursively()
    }
  }

  private fun clearStagedMigrationSource() {
    stagedMigrationSource?.deleteRecursively()
    stagedMigrationSource = null
  }

  private fun stageExport(id: String, save: Boolean = false): StagedExport {
    val engine = requireEngine()
    val payload = JSONObject(if (save) engine.prepareHistorySave(id) else engine.stageHistoryExport(id, false))
    val lease = payload.optString("lease_id")
    val files = mutableListOf<ExportFile>()
    val staged = StagedExport(File(payload.getString("directory")), files)
    try {
      val parts = payload.getJSONArray("files")
      for (i in 0 until parts.length()) {
        val file = parts.getJSONObject(i)
        val source = File(file.getString("path"))
        // Open before returning the lease. The descriptor survives unlink,
        // picker cancellation closes it, and process death needs no RPC.
        val direct = lease.isNotEmpty() && !source.startsWith(staged.directory)
        files.add(ExportFile(source, file.getString("name"), file.getString("mime"),
          if (direct) source.inputStream() else null))
      }
      return staged
    } catch (error: Exception) {
      staged.close()
      throw rawCodeException("source_changed", "cannot open export input")
    } finally {
      if (lease.isNotEmpty()) runCatching { engine.releaseContent(lease) }
    }
  }

  private fun commitPickedFile(
    uri: Uri,
    deviceIdsJson: String? = null,
    sendSessionID: String? = null,
    cameraFile: File? = null,
    requireNonEmpty: Boolean = false,
    documentPicker: Boolean = false,
  ): String {
    var displayName = cameraFile?.name
    var fileSize = cameraFile?.length() ?: -1L
    val mime: String
    if (cameraFile != null) {
      if (!cameraFile.isFile || fileSize <= 0) {
        throw rawCodeException("invalid_argument", "camera returned no image file")
      }
      mime = "image/jpeg"
    } else {
      if (uri.scheme != ContentResolver.SCHEME_CONTENT) {
        throw rawCodeException("invalid_argument", "invalid selected file")
      }
      val resolver = appContextOrThrow().contentResolver
      mime = try {
        resolver.getType(uri) ?: "application/octet-stream"
      } catch (_: SecurityException) {
        throw rawCodeException("permission_denied", "cannot read selected file")
      } catch (_: Exception) {
        "application/octet-stream"
      }
      try {
        val columns = arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        resolver.query(uri, columns, null, null, null)?.use { cursor ->
          if (cursor.moveToFirst()) {
            val nameIndex = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
            if (nameIndex >= 0) displayName = cursor.getString(nameIndex)
            val sizeIndex = cursor.getColumnIndex(OpenableColumns.SIZE)
            if (sizeIndex >= 0 && !cursor.isNull(sizeIndex)) fileSize = cursor.getLong(sizeIndex)
          }
        }
      } catch (_: SecurityException) {
        throw rawCodeException("permission_denied", "cannot read selected file")
      } catch (_: Exception) {
        // The provider can still grant a readable stream without size metadata.
      }
    }
    val providedName = displayName?.takeIf { it.isNotBlank() }
    val fallback = uri.lastPathSegment?.substringAfterLast('/')?.takeIf { it.isNotBlank() } ?: "file"
    val baseName = providedName ?: fallback
    val extension = when (mime) {
      "image/heic" -> "heic"
      "image/heif" -> "heif"
      "image/jpeg" -> "jpg"
      else -> MimeTypeMap.getSingleton().getExtensionFromMimeType(mime)
    }
    val name = if ((requireNonEmpty || providedName == null) && extension != null && File(baseName).extension.isEmpty()) {
      "$baseName.$extension"
    } else {
      baseName
    }
    val eng = requireEngine()
    val version = "size:$fileSize;uri:${uri.hashCode()}"
    val handle = JSONObject(eng.importFileSource(name, mime, uri.toString(), fileSize, version, requireNonEmpty, sendSessionID, documentPicker))
    val lease = handle.optString("lease_id")
    if (lease.isEmpty()) throw rawCodeException("internal", "invalid file handle")
    try {
      val request = JSONObject()
        .put("request_id", "mobile-file-${UUID.randomUUID()}")
        .put("lease_id", lease)
      if (!deviceIdsJson.isNullOrEmpty()) {
        val ids = JSONArray(deviceIdsJson)
        if (ids.length() > 0) request.put("device_ids", ids)
      }
      return JSONObject().put("cancelled", false)
        .put("submission", JSONObject(eng.commitContent(request.toString(), sendSessionID))).toString()
    } finally {
      runCatching { eng.releaseContent(lease) }
    }
  }

  private fun photoExportMime(file: ExportFile): String {
    if (file.mime.startsWith("image/") || file.mime.startsWith("video/")) return file.mime
    if (file.mime != "application/octet-stream" && file.mime.isNotEmpty()) {
      throw rawCodeException("unsupported", "file is not photo or video media")
    }

    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    if (file.input != null) BitmapFactory.decodeFileDescriptor(file.input.fd, null, bounds)
    else BitmapFactory.decodeFile(file.source.path, bounds)
    val imageMime = bounds.outMimeType
    if (bounds.outWidth > 0 && bounds.outHeight > 0 && imageMime?.startsWith("image/") == true) {
      return imageMime
    }

    val extension = file.name.substringAfterLast('.', "").lowercase()
    if (extension !in setOf("mp4", "mov", "m4v")) {
      throw rawCodeException("unsupported", "file is not photo or video media")
    }
    val retriever = MediaMetadataRetriever()
    try {
      if (file.input != null) retriever.setDataSource(file.input.fd)
      else retriever.setDataSource(file.source.path)
      if (retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_HAS_VIDEO) == "yes") {
        val detected = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_MIMETYPE)
        if (detected?.startsWith("video/") == true) return detected
        return if (extension == "mov") "video/quicktime" else "video/mp4"
      }
    } catch (_: RuntimeException) {
      // An unrecognized container is not a photo-library export.
    } finally {
      runCatching { retriever.release() }
    }
    throw rawCodeException("unsupported", "file is not photo or video media")
  }

  private fun savePhotos(staged: StagedExport) {
    val resolver = appContextOrThrow().contentResolver
    val inserted = mutableListOf<Uri>()
    try {
      for (file in staged.files) {
        val mediaMime = photoExportMime(file)
        val video = mediaMime.startsWith("video/")
        val row = ContentValues().apply {
          put(MediaStore.MediaColumns.DISPLAY_NAME, file.name)
          put(MediaStore.MediaColumns.MIME_TYPE, mediaMime)
          if (Build.VERSION.SDK_INT >= 29) {
            put(MediaStore.MediaColumns.RELATIVE_PATH, (if (video) Environment.DIRECTORY_MOVIES else Environment.DIRECTORY_PICTURES) + "/UniClipboard")
            put(MediaStore.MediaColumns.IS_PENDING, 1)
          }
        }
        val collection = if (video) MediaStore.Video.Media.EXTERNAL_CONTENT_URI else MediaStore.Images.Media.EXTERNAL_CONTENT_URI
        val uri = resolver.insert(collection, row)
          ?: throw rawCodeException("permission_denied", "cannot create photo")
        inserted.add(uri)
        writeExport(file, uri)
      }
      if (Build.VERSION.SDK_INT < 29) return
      for (uri in inserted) {
        val published = ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }
        if (resolver.update(uri, published, null, null) != 1) {
          throw rawCodeException("internal", "cannot publish photo")
        }
      }
    } catch (error: Exception) {
      inserted.forEach { uri -> runCatching { resolver.delete(uri, null, null) } }
      throw error
    }
  }

  private fun writeExport(file: ExportFile, uri: Uri) {
    val resolver = appContextOrThrow().contentResolver
    val stream = resolver.openOutputStream(uri, "wt")
      ?: throw rawCodeException("permission_denied", "cannot write destination")
    stream.use { output ->
      val input = file.input ?: file.source.inputStream()
      input.use {
        if (file.input != null) it.channel.position(0)
        it.copyTo(output)
      }
    }
  }

  private fun presentDocumentExport(
    staged: StagedExport,
    promise: Promise,
    resultBuilder: ((Boolean) -> Any)? = null,
  ) {
    mainHandler.post {
      val activity = appContext.currentActivity
      if (destroyed || activity == null || pendingExport != null) {
        staged.close()
        promise.reject(rawCodeException("invalid_state", "document picker unavailable"))
        return@post
      }
      try {
        val intent = if (staged.files.size == 1) {
          val file = staged.files.first()
          Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = file.mime
            putExtra(Intent.EXTRA_TITLE, file.name)
          }
        } else {
          Intent(Intent.ACTION_OPEN_DOCUMENT_TREE)
        }
        pendingExport = ExportRequest(promise, staged, resultBuilder)
        activity.startActivityForResult(intent, REQ_SAVE_FILES)
      } catch (error: Exception) {
        pendingExport = null
        staged.close()
        promise.reject(moduleException(error))
      }
    }
  }

  private fun writeDocumentExport(staged: StagedExport, destination: Uri) {
    val resolver = appContextOrThrow().contentResolver
    val written = mutableListOf<Uri>()
    try {
      if (staged.files.size == 1) {
        written.add(destination)
        writeExport(staged.files.first(), destination)
      } else {
        val directory = DocumentsContract.buildDocumentUriUsingTree(
          destination, DocumentsContract.getTreeDocumentId(destination)
        )
        for (file in staged.files) {
          val uri = DocumentsContract.createDocument(resolver, directory, file.mime, file.name)
            ?: throw rawCodeException("permission_denied", "cannot create document")
          written.add(uri)
          writeExport(file, uri)
        }
      }
    } catch (error: Exception) {
      written.forEach { uri -> runCatching { DocumentsContract.deleteDocument(resolver, uri) } }
      throw error
    }
  }

  private fun launchUiWork(onComplete: () -> Unit = {}, block: () -> Unit) {
    pendingUiWork.incrementAndGet()
    engineScope.launch { block() }.invokeOnCompletion {
      try {
        onComplete()
      } finally {
        pendingUiWork.decrementAndGet()
      }
    }
  }

  private inline fun <T> withUiWork(block: () -> T): T {
    pendingUiWork.incrementAndGet()
    try {
      return block()
    } finally {
      pendingUiWork.decrementAndGet()
    }
  }

  private fun stageIncomingShare(intent: Intent): Boolean {
    if (!incomingShare.stage(intent)) return false
    // The task retains its launch intent when Android recreates the Activity.
    onMainSync {
      intent.action = Intent.ACTION_MAIN
      intent.removeExtra(Intent.EXTRA_STREAM)
      intent.removeExtra(Intent.EXTRA_TEXT)
      intent.removeExtra(Intent.EXTRA_HTML_TEXT)
      intent.clipData = null
    }
    return true
  }

  private fun commitAfterResume(promise: Promise, cleanup: () -> Unit = {}, action: () -> Unit) {
    val commit = {
      launchUiWork(onComplete = cleanup) {
        try {
          action()
        } catch (error: Exception) {
          promise.reject(if (error is CodedException) error else moduleException(error))
        }
      }
    }
    if (mainResumed) {
      commit()
    } else {
      pendingPickerCommit?.cancel?.invoke()
      pendingPickerCommit = PickerCommit(commit) {
        cleanup()
        runCatching { promise.resolve("{\"cancelled\":true}") }
      }
    }
  }

  private fun takeColdIncomingShare(): Intent? = appContext.currentActivity?.intent?.takeIf {
    isShareIntent(it) && coldShareCaptured.compareAndSet(false, true)
  }

  private fun enqueueIncomingShare(intent: Intent) {
    if (!isShareIntent(intent)) return
    if (appContext.currentActivity?.intent === intent) coldShareCaptured.set(true)
    shareSessionActive = true
    launchUiWork { captureIncomingShare(intent) }
  }

  private fun captureIncomingShare(intent: Intent) {
    shareSessionActive = true
    val guarded = runCatching { remote("beginIncomingShare") }.isSuccess
    try {
      runCatching { stageIncomingShare(intent) }
    } finally {
      if (guarded) runCatching { remote("finishIncomingShare") }
      sendEvent("onIncomingShare", emptyMap<String, Any>())
    }
  }

  override fun definition() = ModuleDefinition {
    Name("UnicEngine")

    Events(
      "onEngineEvent",
      "onEngineResync",
      "onMigrationProgress",
      "onClipboardChanged",
      "onIncomingShare",
      "onBackgroundSyncStateChanged",
      "onUpdateDownloadProgress",
    )

    OnNewIntent { intent -> enqueueIncomingShare(intent) }

    AsyncFunction("listIncomingShares") { ->
      takeColdIncomingShare()?.let { withUiWork { captureIncomingShare(it) } }
      incomingShare.list().also {
        if (it != "[]") {
          shareSessionActive = true
          remote("setShareSessionActive", true)
        }
      }
    }.runOnQueue(engineScope)

    AsyncFunction("setShareSessionActive") { active: Boolean ->
      shareSessionActive = active
      remote("setShareSessionActive", active)
      Unit
    }.runOnQueue(engineScope)

    AsyncFunction("saveIncomingShare") { id: String ->
      try {
        val item = incomingShare.item(id) ?: throw rawCodeException("not_found", "shared item unavailable")
        val result = requireEngine().commitSharedItem(item.path, "")
        incomingShare.remove(id)
        result
      } catch (error: Throwable) {
        throw if (error is CodedException) error else moduleException(error)
      }
    }.runOnQueue(engineScope)

    OnCreate {
      AndroidUiLifecycle.setVisibilityListener(visibilityListener)
      AndroidUiLifecycle.setFocusGainedListener(focusGainedListener)
      AndroidUiLifecycle.setPendingWorkCheck(this@UnicEngineModule) {
        shareSessionActive || pendingUiWork.get() > 0 || migrationRunning || updateRunning ||
          pendingFolderPromise != null || pendingFile != null || pendingImage != null ||
          pendingExport != null || pendingPickerCommit != null
      }
      takeColdIncomingShare()?.let(::enqueueIncomingShare)
      engineScope.launch {
        runCatching {
          remote("startupEntry", dataDirectoryPath(), UnicStartup.uiEntryUptimeMs)
          File(appContextOrThrow().cacheDir, "unic-migration-source").deleteRecursively()
          refreshBackgroundStatus()
        }
      }
    }

    // ---- Background Sync & Clipboard Access Methods (Android) ----

    AsyncFunction("getSmsCodeAutoCaptureEnabled") { ->
      remote("getSmsCodeAutoCaptureEnabled").toBooleanStrict()
    }.runOnQueue(engineScope)

    AsyncFunction("setSmsCodeAutoCaptureEnabled") { enabled: Boolean ->
      remote("setSmsCodeAutoCaptureEnabled", enabled).toBooleanStrict()
    }.runOnQueue(engineScope)

    AsyncFunction("getBackgroundSyncEnabled") { ->
      remote("getBackgroundSyncEnabled").toBooleanStrict()
    }.runOnQueue(engineScope)

    AsyncFunction("setBackgroundSyncEnabled") { enabled: Boolean, promise: Promise ->
      val apply = {
        engineScope.launch {
          try {
            val patch = JSONObject()
              .put("enabled", enabled)
              .put("temp_disabled", false)
            applyBackgroundStatus(remote("updateBackgroundSyncConfig", patch.toString()))
            promise.resolve(enabled)
          } catch (error: Exception) {
            promise.reject(moduleException(error))
          }
        }
      }
      mainHandler.post {
        val permission = Manifest.permission.POST_NOTIFICATIONS
        val permissions = appContext.permissions
        if (enabled && Build.VERSION.SDK_INT >= 33 && permissions?.hasGrantedPermissions(permission) != true) {
          if (permissions == null) {
            promise.reject(rawCodeException("permission_denied", "notifications unavailable"))
          } else {
            permissions.askForPermissions({ result ->
              if (result[permission]?.status == PermissionsStatus.GRANTED) apply()
              else promise.reject(rawCodeException("permission_denied", "notification access denied"))
            }, permission)
          }
        } else {
          apply()
        }
      }
    }

    AsyncFunction("getBackgroundSyncStatus") { ->
      try {
        refreshBackgroundStatus()
      } catch (error: Throwable) {
        throw if (error is CodedException) error else moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("updateBackgroundSyncConfig") { patchJSON: String ->
      try {
        remote("updateBackgroundSyncConfig", patchJSON).also(::applyBackgroundStatus)
      } catch (error: Throwable) {
        throw if (error is CodedException) error else moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("requestIgnoreBatteryOptimizations") { ->
      launchSystemSettings(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS)
    }.runOnQueue(Queues.MAIN)

    AsyncFunction("requestOverlayPermission") { ->
      launchSystemSettings(Settings.ACTION_MANAGE_OVERLAY_PERMISSION)
    }.runOnQueue(Queues.MAIN)

    AsyncFunction("requestShizukuPermission") { ->
      AndroidUiLifecycle.holdForExternalUi()
      remote("requestShizukuPermission").toBooleanStrict()
    }.runOnQueue(engineScope)

    AsyncFunction("openShizukuAppOrGuide") { ->
      AndroidUiLifecycle.holdForExternalUi()
      remote("openShizukuAppOrGuide").toBooleanStrict()
    }.runOnQueue(engineScope)

    AsyncFunction("resolveBackgroundClipboardRestriction") { ->
      try {
        remote("resolveBackgroundClipboardRestriction").toBooleanStrict()
      } catch (error: Throwable) {
        throw if (error is CodedException) error else moduleException(error)
      }
    }.runOnQueue(engineScope)

    OnActivityEntersForeground {
      takeColdIncomingShare()?.let(::enqueueIncomingShare)
      mainResumed = true
      visibilityListener(true)
      val pickerCommit = pendingPickerCommit
      pendingPickerCommit = null
      pickerCommit?.start?.invoke()
    }

    OnActivityEntersBackground {
      mainResumed = false
    }

    OnDestroy {
      AndroidUiLifecycle.clearVisibilityListener(visibilityListener)
      AndroidUiLifecycle.clearFocusGainedListener(focusGainedListener)
      AndroidUiLifecycle.clearPendingWorkCheck(this@UnicEngineModule)
      appUpdateManager.cancelDownload()
      updateScope.cancel()
      engineScope.cancel()
      setKeepScreenOn(false)
      synchronized(this@UnicEngineModule) {
        destroyed = true
        bridge?.close()
        bridge = null
      }
      pendingImage?.cameraFile?.delete()
      pendingQRScan?.resolve(null)
      pendingQRScan = null
      pendingPickerCommit?.cancel?.invoke()
      pendingPickerCommit = null
      pendingExport?.staged?.close()
      pendingExport = null
    }

    OnActivityResult { _, payload ->
      when (payload.requestCode) {
        REQ_PICK_SETUP_FOLDER -> {
          val promise = pendingFolderPromise ?: return@OnActivityResult
          pendingFolderPromise = null
          if (payload.resultCode != Activity.RESULT_OK || payload.data?.data == null) {
            promise.resolve("{\"cancelled\":true}")
            return@OnActivityResult
          }
          val uri = payload.data!!.data!!
          launchUiWork {
            try {
              val selected = selectMigrationTree(uri)
              val response = JSONObject()
                .put("cancelled", false)
                .put("source", selected.optString("source"))
                .put("source_kind", selected.optString("source_kind"))
                .put("requires_unlock", selected.optBoolean("requires_unlock", false))
              promise.resolve(response.toString())
            } catch (_: InvalidMigrationTree) {
              promise.reject(rawCodeException("invalid_argument", "invalid v1 backup directory"))
            } catch (_: MigrationTreeTooLarge) {
              promise.reject(rawCodeException("too_large", "v1 backup exceeds the staging limit"))
            } catch (ce: CodedException) {
              promise.reject(ce)
            } catch (t: Throwable) {
              promise.reject(moduleException(t))
            }
          }
        }

        REQ_PICK_IMAGE -> {
          val request = pendingImage ?: return@OnActivityResult
          pendingImage = null
          if (payload.resultCode != Activity.RESULT_OK) {
            request.cameraFile?.delete()
            request.promise.resolve("{\"cancelled\":true}")
            return@OnActivityResult
          }
          val uri = request.cameraFile?.let(Uri::fromFile) ?: payload.data?.data
          if (uri == null) {
            request.promise.reject(rawCodeException("invalid_argument", "image picker returned no file"))
            return@OnActivityResult
          }
          commitAfterResume(request.promise, cleanup = { request.cameraFile?.delete() }) {
            request.promise.resolve(commitPickedFile(uri, cameraFile = request.cameraFile, requireNonEmpty = true))
          }
        }

        REQ_SAVE_FILES -> {
          val request = pendingExport ?: return@OnActivityResult
          pendingExport = null
          val uri = payload.data?.data
          if (payload.resultCode != Activity.RESULT_OK || uri == null) {
            request.staged.close()
            request.promise.resolve(request.resultBuilder?.invoke(false) ?: false)
            return@OnActivityResult
          }
          launchUiWork(onComplete = request.staged::close) {
            try {
              writeDocumentExport(request.staged, uri)
              request.promise.resolve(request.resultBuilder?.invoke(true) ?: true)
            } catch (error: Exception) {
              request.promise.reject(if (error is CodedException) error else moduleException(error))
            }
          }
        }

        REQ_PICK_UPLOAD_FILE -> {
          val (promise, deviceIdsJson, sendSessionID) = pendingFile ?: return@OnActivityResult
          pendingFile = null
          if (payload.resultCode != Activity.RESULT_OK || payload.data?.data == null) {
            promise.resolve("{\"cancelled\":true}")
            return@OnActivityResult
          }
          val uri = payload.data!!.data!!
          commitAfterResume(promise) {
            promise.resolve(commitPickedFile(uri, deviceIdsJson, sendSessionID, documentPicker = true))
          }
        }

        REQ_SCAN_QR -> {
          val promise = pendingQRScan ?: return@OnActivityResult
          pendingQRScan = null
          when (payload.resultCode) {
            Activity.RESULT_OK -> {
              val value = payload.data?.getStringExtra(PairingQRScannerActivity.EXTRA_QR_VALUE)
              promise.resolve(value)
            }
            PairingQRScannerActivity.RESULT_ERROR -> {
              val code = payload.data?.getStringExtra(PairingQRScannerActivity.EXTRA_ERROR_CODE) ?: "internal"
              val message = payload.data?.getStringExtra(PairingQRScannerActivity.EXTRA_ERROR_MESSAGE)
                ?: "QR scanner failed"
              promise.reject(rawCodeException(code, message))
            }
            else -> promise.resolve(null)
          }
        }
      }
    }

    // ---- Setup & v1 Migration ----

    AsyncFunction("openSetupFlow") { ->
      try {
        setup("setupState")
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getSetupState") { ->
      try {
        setup("setupState")
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("detectSetupSource") { dir: String ->
      try {
        val result = setup("detectSetupSource", dir)
        val selected = JSONObject(result).optString("source")
        val stagedPath = stagedMigrationSource?.canonicalPath
        val insideStaged = stagedPath != null && (selected == stagedPath || selected.startsWith("$stagedPath${File.separator}"))
        if (selected.isNotEmpty() && !insideStaged) {
          clearStagedMigrationSource()
          stagedMigrationURI = null
        }
        result
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("selectSetupCustomSource") { promise: Promise ->
      val activity = appContext.currentActivity
      if (activity == null) {
        promise.reject(rawCodeException("invalid_state", "no foreground activity"))
        return@AsyncFunction
      }
      pendingFolderPromise?.resolve("{\"cancelled\":true}")
      pendingFolderPromise = promise
      val intent = Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).apply {
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
      }
      activity.startActivityForResult(intent, REQ_PICK_SETUP_FOLDER)
    }

    AsyncFunction("beginLaterMigration") { ->
      try {
        setup("beginLaterMigration")
        Unit
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("runSetupMigration") { passphrase: String? ->
      migrationRunning = true
      setKeepScreenOn(true)
      try {
        remote("shutdown")
        if (stagedMigrationSource == null) stagedMigrationURI?.let(::selectMigrationTree)
        val result = setup("runSetupMigration", passphrase)
        if (JSONObject(result).optString("status") in setOf("complete", "done", "cancelled")) {
          clearStagedMigrationSource()
        }
        result
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      } finally {
        migrationRunning = false
        setKeepScreenOn(false)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("cancelSetupMigration") { ->
      remote("cancelSetupMigration")
      Unit
    }.runOnQueue(updateScope)

    AsyncFunction("markSetupComplete") { ->
      try {
        setup("markSetupComplete")
        clearStagedMigrationSource()
        stagedMigrationURI = null
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    // ---- Engine Lifecycle ----

    AsyncFunction("initializeEngine") { deviceName: String? ->
      try {
        takeColdIncomingShare()?.let { withUiWork { captureIncomingShare(it) } }
        remote("startupPhase", "engine")
        val snapshot = remote(
          "initialize", dataDirectoryPath(), cacheDirectoryPath(), deviceName, privateDerpMapOverride(),
        )
        remote("startupPhase", "history")
        snapshot
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    Function("recordStartup") { marker: String, code: String ->
      when (marker) {
        "" -> startup("startupFinish", code)
        "history" -> startup("startupPhase", "history")
        "setup", "migration" -> startup("startupKind", marker)
        else -> Unit
      }
    }

    Function("beginStartupResume") { startup("startupResume") }

    Function("setSmoothnessScreen") { screen: String ->
      smoothnessMonitor.setScreen(screen, appContext.currentActivity)
    }

    AsyncFunction("getSmoothnessSnapshot") { ->
      smoothnessMonitor.snapshotJson(appContext.currentActivity)
    }

    Function("resetSmoothnessMetrics") { ->
      smoothnessMonitor.reset()
    }

    AsyncFunction("shutdownEngine") { ->
      remote("shutdown")
      Unit
    }.runOnQueue(engineScope)

    AsyncFunction("getState") { ->
      try {
        requireEngine().state
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getTelemetryState") { ->
      val eng = requireEngine()
      try {
        eng.telemetryState
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("setTelemetryEnabled") { enabled: Boolean ->
      val eng = requireEngine()
      try {
        eng.setTelemetryEnabled(enabled)
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("exportRecentDiagnosticLogs") { ->
      requireEngine().exportRecentDiagnosticLogs()
    }.runOnQueue(engineScope)

    AsyncFunction("recordException") { payloadJSON: String ->
      val eng = requireEngine()
      try {
        eng.recordException(payloadJSON)
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getDiagnosticLogLevelState") { ->
      val eng = requireEngine()
      try {
        eng.diagnosticLogLevelState
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("setLocalLogLevelOverride") { level: String, durationSeconds: Int, reset: Boolean ->
      val eng = requireEngine()
      try {
        eng.setLocalLogLevelOverride(level, durationSeconds.toLong(), reset)
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("exportDiagnosticArchive") { action: String, promise: Promise ->
      engineScope.launch {
        var stagedDir: File? = null
        try {
          val eng = requireEngine()
          val ctx = appContextOrThrow()
          val pkgInfo = runCatching {
            if (Build.VERSION.SDK_INT >= 33) {
              ctx.packageManager.getPackageInfo(ctx.packageName, PackageManager.PackageInfoFlags.of(0))
            } else {
              @Suppress("DEPRECATION")
              ctx.packageManager.getPackageInfo(ctx.packageName, 0)
            }
          }.getOrNull()
          val appVersion = pkgInfo?.versionName ?: ""
          val appBuild = if (pkgInfo != null) {
            if (Build.VERSION.SDK_INT >= 28) pkgInfo.longVersionCode.toString()
            else @Suppress("DEPRECATION") pkgInfo.versionCode.toString()
          } else ""
          val metaJSON = JSONObject()
            .put("app_version", appVersion)
            .put("app_build", appBuild)
            .put("bundle_id", ctx.packageName)
            .put("platform", "android")
            .put("os_version", Build.VERSION.RELEASE ?: "")
            .toString()

          val payload = JSONObject(eng.exportDiagnosticArchive(metaJSON))
          val directory = File(payload.getString("directory"))
          val file = File(payload.getString("path"))
          val fileName = payload.getString("file_name")
          val mime = payload.optString("mime", "application/zip")
          val sizeBytes = payload.optLong("size_bytes", 0L)
          val logFileCount = payload.optInt("log_file_count", 0)
          val warnings = payload.optJSONArray("warnings") ?: JSONArray()
          stagedDir = directory
          val staged = StagedExport(directory, listOf(ExportFile(file, fileName, mime)))

          val buildResult: (Boolean) -> String = { saved ->
            JSONObject()
              .put("saved", saved)
              .put("file_name", fileName)
              .put("size_bytes", sizeBytes)
              .put("log_file_count", logFileCount)
              .put("warnings", warnings)
              .toString()
          }

          if (action == "save") {
            presentDocumentExport(staged, promise, buildResult)
          } else {
            val uri = FileProvider.getUriForFile(ctx, "${ctx.packageName}.unic.fileprovider", file)
            val intent = Intent(Intent.ACTION_SEND).apply {
              type = mime
              putExtra(Intent.EXTRA_STREAM, uri)
              putExtra(Intent.EXTRA_SUBJECT, fileName)
              clipData = ClipData.newRawUri("Unic", uri)
              addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
            onMainSync {
              val activity = appContext.currentActivity
                ?: throw rawCodeException("invalid_state", "no foreground activity")
              activity.startActivity(Intent.createChooser(intent, null))
            }
            promise.resolve(buildResult(true))
          }
        } catch (error: Exception) {
          stagedDir?.deleteRecursively()
          promise.reject(if (error is CodedException) error else moduleException(error))
        }
      }
    }

    AsyncFunction("getCapabilities") { ->
      try {
        requireEngine().capabilities
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("updateSettings") { reqJSON: String ->
      try {
        requireEngine().updateSettings(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getCloudStatus") { promise: Promise ->
      val eng = requireEngine()
      engineScope.launch(Dispatchers.IO) {
        try {
          promise.resolve(eng.getCloudStatus())
        } catch (error: Exception) {
          promise.reject(if (error is CodedException) error else moduleException(error))
        }
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getCloudRelayUsage") { promise: Promise ->
      val eng = requireEngine()
      engineScope.launch(Dispatchers.IO) {
        try {
          promise.resolve(eng.getCloudRelayUsage())
        } catch (error: Exception) {
          promise.reject(if (error is CodedException) error else moduleException(error))
        }
      }
    }.runOnQueue(engineScope)

    AsyncFunction("finishCloudLogin") { reqJSON: String ->
      try {
        requireEngine().finishCloudLogin(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("ensureCloudRelay") { ->
      try {
        requireEngine().ensureCloudRelay()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("logoutCloud") { ->
      try {
        requireEngine().logoutCloud()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("deleteCloudAccount") { ->
      try {
        requireEngine().deleteCloudAccount()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getFileCacheState") { ->
      try {
        val usage = JSONObject(requireEngine().fileCacheState)
        val context = appContextOrThrow()
        val info = context.applicationInfo
        // Only query our own UID. Android already counts cache in dataBytes.
        val stats = runCatching {
          context.getSystemService(StorageStatsManager::class.java)?.queryStatsForUid(info.storageUuid, info.uid)
        }.getOrNull()
        if (stats != null) {
          usage.put("total_bytes", stats.appBytes + stats.dataBytes)
          usage.put("cache_bytes", stats.cacheBytes)
          usage.put("app_bytes", stats.appBytes)
        }
        usage.toString()
      } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("setAutomaticCapture") { enabled: Boolean ->
      remote("setAutomaticCapture", enabled)
      Unit
    }.runOnQueue(engineScope)

    AsyncFunction("setAutoApplyReceived") { enabled: Boolean ->
      remote("setAutoApplyReceived", enabled)
      Unit
    }.runOnQueue(engineScope)

    AsyncFunction("clearHistoryPreviews") { ->
      try { requireEngine().clearHistoryPreviews() } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("reconcileHistoryPreviews") { ->
      try { requireEngine().reconcileHistoryPreviews() } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("refreshRelay") { ->
      try { requireEngine().refreshRelay() } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("historyFileMetadata") { id: String ->
      try { requireEngine().historyFileMetadata(id) } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("listHistoryFolder") { id: String, limit: Int ->
      try { requireEngine().listHistoryFolder(id, limit.toLong()) } catch (error: Exception) { throw moduleException(error) }
    }.runOnQueue(engineScope)

    AsyncFunction("copyPairingTicket") { text: String, expiresAtMs: Double ->
      if (System.currentTimeMillis() >= expiresAtMs) {
        throw rawCodeException("expired", "pairing ticket expired")
      }
      remote("markSelfAppliedText", text)
      val context = appContextOrThrow()
      onMainSync {
        val clipboard = context.getSystemService(ClipboardManager::class.java)
        val clip = ClipData.newPlainText("Unic", text)
        clip.description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
        clipboard.setPrimaryClip(clip)
      }
      Unit
    }.runOnQueue(engineScope)

    AsyncFunction("copyPlainText") { text: String ->
      val ctx = appContextOrThrow()
      remote("markSelfAppliedText", text)
      onMainSync {
        val clipboard = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        clipboard.setPrimaryClip(ClipData.newPlainText("Unic", text))
      }
    }.runOnQueue(engineScope)

    AsyncFunction("pickAndCommitImage") { camera: Boolean, promise: Promise ->
      val open = open@{
        if (pendingImage != null) {
          promise.reject(rawCodeException("invalid_state", "image picker already open"))
          return@open
        }
        val activity = appContext.currentActivity
        if (activity == null) {
          promise.reject(rawCodeException("invalid_state", "no foreground activity"))
          return@open
        }
        var cameraFile: File? = null
        try {
          val intent = if (camera) {
            val folder = File(activity.cacheDir, "unic-cache/camera").apply { mkdirs() }
            val file = File.createTempFile("camera-", ".jpg", folder)
            cameraFile = file
            val uri = FileProvider.getUriForFile(activity, "${activity.packageName}.unic.fileprovider", file)
            Intent(MediaStore.ACTION_IMAGE_CAPTURE).apply {
              putExtra(MediaStore.EXTRA_OUTPUT, uri)
              clipData = ClipData.newRawUri("Unic", uri)
              addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
          } else if (Build.VERSION.SDK_INT >= 33) {
            Intent(MediaStore.ACTION_PICK_IMAGES).setType("image/*")
          } else {
            Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("image/*")
          }
          pendingImage = ImageRequest(promise, cameraFile)
          activity.startActivityForResult(intent, REQ_PICK_IMAGE)
        } catch (error: android.content.ActivityNotFoundException) {
          pendingImage = null
          cameraFile?.delete()
          promise.reject(rawCodeException("unsupported", "image picker unavailable"))
        } catch (error: Exception) {
          pendingImage = null
          cameraFile?.delete()
          promise.reject(moduleException(error))
        }
      }
      mainHandler.post {
        val permissions = appContext.permissions
        val permission = Manifest.permission.CAMERA
        if (!camera || permissions?.hasGrantedPermissions(permission) == true) {
          open()
        } else if (permissions == null) {
          promise.reject(rawCodeException("permission_denied", "camera access unavailable"))
        } else {
          permissions.askForPermissions({ result ->
            if (result[permission]?.status == PermissionsStatus.GRANTED) open()
            else promise.reject(rawCodeException("permission_denied", "camera access denied"))
          }, permission)
        }
      }
    }

    AsyncFunction("scanQRCode") { cancelLabel: String, hint: String, promise: Promise ->
      val open = {
        val activity = appContext.currentActivity
        if (activity == null) {
          promise.reject(rawCodeException("invalid_state", "no foreground activity"))
        } else if (pendingQRScan != null) {
          promise.reject(rawCodeException("invalid_state", "QR scanner already active"))
        } else if (!PairingQRScannerActivity.hasCamera(activity)) {
          promise.reject(rawCodeException("unsupported", "QR scanning is unavailable on this device"))
        } else {
          try {
            val intent = Intent(activity, PairingQRScannerActivity::class.java).apply {
              putExtra(PairingQRScannerActivity.EXTRA_CANCEL_LABEL, cancelLabel)
              putExtra(PairingQRScannerActivity.EXTRA_HINT, hint)
              if (activity.packageName == DEVELOPMENT_PACKAGE) {
                putExtra("UNIC_E2E_EMPTY_SCANNER", mobileLaunchOverride(activity, "UNIC_E2E_EMPTY_SCANNER"))
              }
            }
            pendingQRScan = promise
            activity.startActivityForResult(intent, REQ_SCAN_QR)
          } catch (error: Exception) {
            pendingQRScan = null
            promise.reject(moduleException(error))
          }
        }
      }
      mainHandler.post {
        val activity = appContext.currentActivity
        val skipPermission = activity != null &&
          activity.packageName == DEVELOPMENT_PACKAGE &&
          mobileLaunchOverride(activity, "UNIC_E2E_EMPTY_SCANNER") == "1"
        val permissions = appContext.permissions
        val permission = Manifest.permission.CAMERA
        if (skipPermission || permissions?.hasGrantedPermissions(permission) == true) {
          open()
        } else if (permissions == null) {
          promise.reject(rawCodeException("permission_denied", "camera access unavailable"))
        } else {
          permissions.askForPermissions({ result ->
            if (result[permission]?.status == PermissionsStatus.GRANTED) open()
            else promise.reject(rawCodeException("permission_denied", "camera access denied"))
          }, permission)
        }
      }
    }

    AsyncFunction("exportHistoryMedia") { id: String, action: String, promise: Promise ->
      val photos = action == "photos"
      val startExport = {
        engineScope.launch {
          try {
            val staged = stageExport(id, save = true)
            if (photos) {
              try {
                savePhotos(staged)
                promise.resolve(true)
              } finally {
                staged.close()
              }
            } else {
              presentDocumentExport(staged, promise)
            }
          } catch (error: Exception) {
            promise.reject(if (error is CodedException) error else moduleException(error))
          }
        }
      }
      if (photos && Build.VERSION.SDK_INT < 29) {
        val permission = Manifest.permission.WRITE_EXTERNAL_STORAGE
        mainHandler.post {
          val permissions = appContext.permissions
          if (permissions == null) {
            promise.reject(rawCodeException("permission_denied", "photo access denied"))
          } else if (permissions.hasGrantedPermissions(permission)) {
            startExport()
          } else {
            permissions.askForPermissions({ result ->
              if (result[permission]?.status == PermissionsStatus.GRANTED) {
                startExport()
              } else {
                promise.reject(rawCodeException("permission_denied", "photo access denied"))
              }
            }, permission)
          }
        }
      } else {
        startExport()
      }
    }

    AsyncFunction("shareHistoryMedia") { idsJSON: String, text: String?, promise: Promise ->
      engineScope.launch {
        val staged = mutableListOf<StagedExport>()
        try {
          val ids = JSONArray(idsJSON)
          for (i in 0 until ids.length()) staged.add(stageExport(ids.getString(i)))
          val files = staged.flatMap { it.files }
          val ctx = appContextOrThrow()
          val uris = ArrayList(files.map { file ->
            FileProvider.getUriForFile(ctx, "${ctx.packageName}.unic.fileprovider", file.source)
          })
          val intent = Intent(when {
            uris.size > 1 -> Intent.ACTION_SEND_MULTIPLE
            else -> Intent.ACTION_SEND
          }).apply {
            type = when {
              files.isEmpty() -> "text/plain"
              files.all { it.mime == files.first().mime } -> files.first().mime
              files.all { it.mime.startsWith("image/") } -> "image/*"
              else -> "*/*"
            }
            if (!text.isNullOrEmpty()) putExtra(Intent.EXTRA_TEXT, text)
            if (uris.isNotEmpty()) {
              if (uris.size == 1) putExtra(Intent.EXTRA_STREAM, uris.first())
              else putParcelableArrayListExtra(Intent.EXTRA_STREAM, uris)
              clipData = ClipData.newRawUri("Unic", uris.first()).also { clip ->
                uris.drop(1).forEach { clip.addItem(ClipData.Item(it)) }
              }
              addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
          }
          onMainSync {
            val activity = appContext.currentActivity
              ?: throw rawCodeException("invalid_state", "no foreground activity")
            activity.startActivity(Intent.createChooser(intent, null))
          }
          promise.resolve(null)
        } catch (error: Exception) {
          staged.forEach { it.directory.deleteRecursively() }
          promise.reject(if (error is CodedException) error else moduleException(error))
        }
      }
    }

    // ---- History & Content ----

    AsyncFunction("listHistory") { reqJSON: String ->
      try {
        requireEngine().listHistory(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getHistoryItem") { historyID: String ->
      try {
        requireEngine().getHistoryItem(historyID)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("readHistoryTextPreview") { historyID: String, maxBytes: Int ->
      try {
        requireEngine().readHistoryTextPreview(historyID, maxBytes.toLong())
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("readHistoryFullText") { historyID: String, maxBytes: Int ->
      try {
        requireEngine().readHistoryFullText(historyID, maxBytes.toLong())
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("exportHistoryImagePreview") { historyID: String ->
      try {
        val eng = requireEngine()
        val obj = JSONObject(eng.exportHistoryImagePreview(historyID))
        val file = File(obj.getString("path"))
        obj.remove("path")
        obj.put("uri", Uri.fromFile(file).toString())
        obj.toString()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("updateHistoryItem") { reqJSON: String ->
      try {
        requireEngine().updateHistoryItem(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("deleteHistoryItem") { historyID: String, expectedRevision: String ->
      try {
        requireEngine().deleteHistoryItem(historyID, expectedRevision)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("listHistoryTags") { ->
      try {
        requireEngine().listHistoryTags()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("searchHistory") { reqJSON: String ->
      try {
        requireEngine().searchHistory(null, reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("countHistorySearches") { reqJSON: String ->
      try {
        requireEngine().countHistorySearches(null, reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("beginSendSession") { ->
      try {
        remote("beginSendSession")
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(appContext.backgroundCoroutineScope)

    AsyncFunction("cancelSendSession") { sendSessionID: String ->
      try {
        remote("cancelSendSession", sendSessionID)
        Unit
      } catch (error: Exception) {
        throw moduleException(error)
      }
    }.runOnQueue(appContext.backgroundCoroutineScope)

    AsyncFunction("commitText") { text: String, deviceIdsJson: String?, sendSessionID: String? ->
      withUiWork {
        try {
          val eng = requireEngine()
          val handleJSON = eng.importText(text, "", "", sendSessionID)
          val leaseID = JSONObject(handleJSON).optString("lease_id", "")
          if (leaseID.isEmpty()) {
            throw rawCodeException("internal", "invalid content handle")
          }
          try {
            val commitReq = JSONObject()
              .put("request_id", "mobile-text-${UUID.randomUUID()}")
              .put("lease_id", leaseID)
            if (!deviceIdsJson.isNullOrEmpty()) {
              val ids = JSONArray(deviceIdsJson)
              if (ids.length() > 0) commitReq.put("device_ids", ids)
            }
            eng.commitContent(commitReq.toString(), sendSessionID)
          } finally {
            try { eng.releaseContent(leaseID) } catch (_: Exception) {}
          }
        } catch (ce: CodedException) {
          throw ce
        } catch (t: Throwable) {
          throw moduleException(t)
        }
      }
    }.runOnQueue(engineScope)

    AsyncFunction("pickAndCommitFile") { deviceIdsJson: String?, sendSessionID: String?, promise: Promise ->
      val activity = appContext.currentActivity
      if (activity == null) {
        promise.reject(rawCodeException("invalid_state", "no foreground activity"))
        return@AsyncFunction
      }
      if (pendingFile != null) {
        promise.resolve("{\"cancelled\":true}")
        return@AsyncFunction
      }
      pendingFile = FileRequest(promise, deviceIdsJson, sendSessionID)
      val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
        addCategory(Intent.CATEGORY_OPENABLE)
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION)
        type = "*/*"
      }
      try {
        activity.startActivityForResult(intent, REQ_PICK_UPLOAD_FILE)
      } catch (error: Exception) {
        pendingFile = null
        promise.reject(moduleException(error))
      }
    }.runOnQueue(Queues.MAIN)

    AsyncFunction("resendHistoryItem") { reqJSON: String, sendSessionID: String? ->
      try {
        requireEngine().resendHistoryItem(reqJSON, sendSessionID)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("externalAccess") { command: String ->
      requireEngine().externalAccess(command)
    }.runOnQueue(engineScope)

    AsyncFunction("listReceived") { ->
      try {
        requireEngine().listReceived()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("dismissReceived") { receiptID: String ->
      try {
        requireEngine().dismissReceived(receiptID)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("applyReceivedToClipboard") { receiptID: String, automatic: Boolean? ->
      try {
        remote("applyReceivedToClipboard", receiptID, automatic == true)
      } catch (ce: CodedException) {
        throw ce
      } catch (e: NoSuchElementException) {
        throw rawCodeException("not_found", e.message ?: "received item not found")
      } catch (e: UnsupportedOperationException) {
        throw rawCodeException("unsupported", e.message ?: "received content cannot be applied to clipboard")
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("applyHistoryToClipboard") { historyID: String ->
      try {
        remote("applyHistoryToClipboard", historyID)
      } catch (ce: CodedException) {
        throw ce
      } catch (e: UnsupportedOperationException) {
        throw rawCodeException("unsupported", e.message ?: "clipboard content could not be applied")
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("readSystemClipboardAndCommit") { explicit: Boolean?, _: Int?, sendSessionID: String? ->
      try {
        remote("observeCurrentForegroundClipboard", explicit ?: true, sendSessionID)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("probeSystemClipboard") { ->
      // Android observes foreground clipboard changes directly in UnicEngineHost.
    }.runOnQueue(engineScope)

    // ---- Actions ----

    AsyncFunction("listActions") { ->
      try {
        requireEngine().listActions()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("runAction") { reqJSON: String ->
      try {
        requireEngine().runAction(null, reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    // ---- Pairing & Devices ----

    AsyncFunction("createPairingCode") { ->
      try {
        requireEngine().createPairingCode(null)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getPairingCode") { ->
      try {
        requireEngine().pairingCode
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("cancelPairingCode") { ->
      try {
        requireEngine().cancelPairingCode()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("exportPairingTicket") { ->
      try {
        requireEngine().exportPairingTicket(null)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("joinByCode") { reqJSON: String ->
      try {
        requireEngine().joinByCode(null, reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("joinByTicket") { reqJSON: String ->
      try {
        requireEngine().joinByTicket(null, reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("getOperation") { opID: String ->
      try {
        requireEngine().getOperation(opID)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("listDevices") { ->
      try {
        requireEngine().listDevices()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("nearby") { reqJSON: String ->
      try {
        requireEngine().nearby(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("approveDevice") { reqJSON: String ->
      try {
        requireEngine().approveDevice(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("renameDevice") { reqJSON: String ->
      try {
        requireEngine().renameDevice(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("setBindingSync") { reqJSON: String ->
      try {
        requireEngine().setBindingSync(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("unpairDevice") { deviceID: String, expectedRevision: Long ->
      try {
        requireEngine().unpairDevice(deviceID, expectedRevision)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("listCandidates") { ->
      try {
        requireEngine().listCandidates()
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("pairCandidate") { reqJSON: String ->
      try {
        requireEngine().pairCandidate(reqJSON)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    AsyncFunction("ignoreCandidate") { deviceID: String, ignored: Boolean ->
      try {
        requireEngine().ignoreCandidate(deviceID, ignored)
      } catch (ce: CodedException) {
        throw ce
      } catch (t: Throwable) {
        throw moduleException(t)
      }
    }.runOnQueue(engineScope)

    // ---- Android In-App Updates ----

    AsyncFunction("checkAndroidUpdate") { channel: String, from: String? ->
      try {
        appUpdateManager.checkUpdate(channel, launchOverride("UNIC_UPDATE_BASE_URL"), from)
      } catch (ce: CodedException) {
        throw ce
      } catch (e: IllegalArgumentException) {
        throw rawCodeException("invalid_argument", e.message ?: "invalid update request")
      } catch (t: Throwable) {
        throw rawCodeException("network", t.message ?: "update check failed")
      }
    }.runOnQueue(updateScope)

    AsyncFunction("downloadAndInstallAndroidUpdate") { url: String, filename: String, expectedSha256: String?, versionKey: String ->
      updateRunning = true
      try {
        appUpdateManager.downloadAndInstallApk(
          context = appContextOrThrow(),
          activity = appContext.currentActivity,
          url = url,
          filename = filename,
          expectedSha256 = expectedSha256,
          versionKey = versionKey,
          baseUrlOverride = launchOverride("UNIC_UPDATE_BASE_URL"),
        ) { progress, bytesReceived, totalBytes ->
          runCatching {
            sendEvent(
              "onUpdateDownloadProgress",
              mapOf(
                "progress" to progress,
                "bytesReceived" to bytesReceived,
                "totalBytes" to totalBytes,
              ),
            )
          }
        }
      } catch (_: UpdateDownloadCancelledException) {
        throw rawCodeException("cancelled", "update download cancelled")
      } catch (ce: CodedException) {
        throw ce
      } catch (e: IllegalArgumentException) {
        throw rawCodeException("invalid_argument", e.message ?: "invalid update download request")
      } catch (t: Throwable) {
        throw rawCodeException("network", t.message ?: "update download failed")
      } finally {
        updateRunning = false
      }
    }.runOnQueue(updateScope)

    AsyncFunction("cancelAndroidUpdateDownload") { ->
      appUpdateManager.cancelDownload()
    }

    AsyncFunction("cleanAndroidUpdateCache") { keepVersionKey: String? ->
      appUpdateManager.cleanCache(appContextOrThrow(), keepVersionKey)
    }.runOnQueue(updateScope)

    Function("hideAndroidSplashScreen") {
      AndroidSplashController.hide()
    }

    Function("segmentWords") { text: String ->
      if (text.isEmpty()) return@Function emptyList<String>()
      val iterator = BreakIterator.getWordInstance(Locale.getDefault())
      iterator.setText(text)
      val words = ArrayList<String>()
      var start = iterator.first()
      var end = iterator.next()
      while (end != BreakIterator.DONE) {
        if (iterator.ruleStatus != BreakIterator.WORD_NONE) {
          val token = text.substring(start, end)
          if (token.isNotEmpty()) {
            words.add(token)
          }
        }
        start = end
        end = iterator.next()
      }
      words
    }

    Function("getDemoLaunchConfig") { ->
      val context = appContext.reactContext ?: return@Function null
      if (context.packageName != DEVELOPMENT_PACKAGE) return@Function null
      val activity = appContext.currentActivity
      val keys = listOf(
        "UNIC_RUNTIME",
        "UNIC_DEMO_SCENE",
        "UNIC_DEMO_STAGE",
        "UNIC_DEMO_LANGUAGE",
        "UNIC_DEMO_THEME",
        "UNIC_DEMO_TAB",
        "UNIC_DEMO_SETTINGS_SECTION",
        "UNIC_DEMO_SEED_JSON",
        "UNIC_DEMO_SEED_B64",
      )
      val payload = JSONObject()
      for (key in keys) {
        val value = mobileLaunchOverride(activity, key)
        if (!value.isNullOrEmpty()) {
          payload.put(key, value)
        }
      }
      if (payload.length() == 0) null else payload.toString()
    }
  }
}
