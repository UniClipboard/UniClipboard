package app.uniclipboard.engine

import android.content.Context
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.net.Uri
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import mobile.Mobile
import org.json.JSONArray
import org.json.JSONObject
import java.io.DataInputStream
import java.io.DataOutputStream
import java.io.File
import java.io.IOException
import java.net.URI
import java.util.UUID

/** Control transport between the Android UI process and the Magisk background runtime. */
internal class RootHistoryProbe private constructor(
  private val context: Context,
  private val token: String,
) {
  fun call(method: String, args: JSONArray): String {
    return when (method) {
      "initialize" -> request(token, "getState", JSONArray())
      "getState", "getCapabilities", "listHistory", "getHistoryItem",
      "readHistoryTextPreview", "readHistoryFullText", "exportHistoryImagePreview",
      "historyFileMetadata", "listHistoryFolder", "listHistoryTags",
      "listDevices", "listCandidates", "getPairingCode", "listActions", "listReceived",
      "getFileCacheState", "importText", "releaseContent" ->
        request(token, method, args)
      "commitSharedItem", "commitContent", "resendHistoryItem", "stageHistoryExport" ->
        request(token, method, args, timeoutMs = FILE_IO_TIMEOUT_MS)
      "importFileSource" -> importFileSource(args)
      "foreground", "beginIncomingShare", "finishIncomingShare", "setShareSessionActive",
      "setAutomaticCapture", "setAutoApplyReceived", "reconcileHistoryPreviews",
      "startupEntry", "startupForeground", "startupResume", "startupKind",
      "startupPhase", "startupFinish", "startupBackground" -> ""
      "getBackgroundSyncEnabled" -> "false"
      "getBackgroundSyncStatus" -> """{"enabled":false,"running":false}"""
      else -> throw failure("operation is unavailable in the root runtime bridge")
    }
  }

  /**
   * Stages a content:// URI granted only to the UI process into a bounded temporary file
   * before forwarding `importFileSource` to the standalone root runtime, then deletes the temp file.
   */
  private fun importFileSource(args: JSONArray): String {
    val name = args.getString(0)
    val mime = args.getString(1)
    val uriString = args.getString(2)
    val uri = Uri.parse(uriString)
    val version = args.getString(4)
    val sendSessionID = if (args.isNull(5)) JSONObject.NULL else args.getString(5)
    val rejectEmpty = args.getBoolean(6)
    val minimumSize = if (rejectEmpty) 1L else 0L

    if (uri.scheme != "content") {
      return request(token, "importFileSource", args, timeoutMs = FILE_IO_TIMEOUT_MS)
    }

    val maxBytes = Mobile.fileImportMaxBytes()
    val staged = try {
      File.createTempFile("unic-root-picked-", ".tmp", context.cacheDir)
    } catch (_: IOException) {
      throw failure("cannot stage selected file for root runtime")
    }
    try {
      val input = context.contentResolver.openInputStream(uri)
        ?: throw failure("cannot read selected file")
      input.use { source ->
        staged.outputStream().use { output ->
          val buffer = ByteArray(64 * 1024)
          var remaining = maxBytes
          while (true) {
            val count = source.read(buffer)
            if (count < 0) break
            if (count == 0) throw IOException("selected file stream made no progress")
            if (count > remaining) {
              throw IllegalStateException(
                JSONObject()
                  .put("code", "limit_exceeded")
                  .put("message", "selected file exceeds the import size limit")
                  .toString(),
              )
            }
            output.write(buffer, 0, count)
            remaining -= count
          }
        }
      }
      val stagedSize = staged.length()
      if (stagedSize < minimumSize) {
        throw IllegalStateException(
          JSONObject()
            .put("code", "invalid_argument")
            .put("message", "selected image is empty")
            .toString(),
        )
      }
      val forwardedArgs = JSONArray()
        .put(name)
        .put(mime)
        .put(Uri.fromFile(staged).toString())
        .put(stagedSize)
        .put(version)
        .put(sendSessionID)
        .put(rejectEmpty)
      return request(token, "importFileSource", forwardedArgs, timeoutMs = FILE_IO_TIMEOUT_MS)
    } catch (error: IllegalStateException) {
      throw error
    } catch (_: SecurityException) {
      throw IllegalStateException(
        JSONObject()
          .put("code", "permission_denied")
          .put("message", "cannot read selected file")
          .toString(),
      )
    } catch (_: Exception) {
      throw failure("failed to stage selected file for root runtime")
    } finally {
      runCatching { staged.delete() }
    }
  }

  private fun request(
    token: String,
    method: String,
    args: JSONArray,
    timeoutMs: Int = IO_TIMEOUT_MS,
  ): String {
    val request = JSONObject().put("method", method).put("args", args).toString().toByteArray()
    if (request.size > MAX_REQUEST_BYTES) throw failure("root runtime request is too large")
    return try {
      LocalSocket().use { socket ->
        // LocalSocket's connect(timeout) overload is unsupported. Binding first creates
        // the descriptor so the send and receive timeouts are set before connect.
        socket.bind(LocalSocketAddress("unic-root-history-client-" + UUID.randomUUID()))
        socket.soTimeout = timeoutMs
        socket.connect(LocalSocketAddress("unic-root-history-$token"))
        if (socket.peerCredentials.uid != SHELL_UID) throw IOException("unexpected daemon UID")
        DataOutputStream(socket.outputStream).apply {
          writeInt(request.size)
          write(request)
          flush()
        }
        val input = DataInputStream(socket.inputStream)
        val size = input.readInt()
        if (size !in 1..MAX_RESPONSE_BYTES) throw IOException("invalid response size")
        val body = ByteArray(size)
        input.readFully(body)
        JSONObject(body.toString(Charsets.UTF_8)).getString("value")
      }
    } catch (_: Exception) {
      throw failure("root runtime request failed")
    }
  }

  companion object {
    private const val SHELL_UID = 2000
    private const val IO_TIMEOUT_MS = 3_000
    private const val FILE_IO_TIMEOUT_MS = 60_000
    private const val MAX_REQUEST_BYTES = 64 * 1024
    private const val MAX_RESPONSE_BYTES = 4 * 1024 * 1024
    private const val SWITCH_REQUEST = "root-history-request"
    private const val SWITCH_RESULT = "root-history-switch-result"
    private val tokenFormat = Regex("[0-9a-f]{32}")
    internal enum class Owner { UNMANAGED, APP, ROOT, BLOCKED }

    fun owner(context: Context): Owner {
      if (!BuildConfig.DEBUG) return Owner.UNMANAGED
      val record = File(context.filesDir, "root-history-owner")
      val stat = try {
        Os.lstat(record.absolutePath)
      } catch (error: ErrnoException) {
        return if (error.errno == OsConstants.ENOENT) Owner.UNMANAGED else Owner.BLOCKED
      }
      if (!OsConstants.S_ISREG(stat.st_mode)) return Owner.BLOCKED
      return when (readSmallFile(record, 16)?.removeSuffix("\n")) {
        "app" -> Owner.APP
        "root" -> Owner.ROOT
        "switching", "root-pending" -> Owner.BLOCKED
        else -> Owner.BLOCKED
      }
    }

    fun allowsLocalEngine(context: Context): Boolean = when (owner(context)) {
      Owner.APP -> true
      Owner.UNMANAGED -> !BuildConfig.DEBUG || !socketConfig(context).exists()
      Owner.ROOT, Owner.BLOCKED -> false
    }

    fun settingsState(context: Context): String? {
      val current = owner(context)
      if (current == Owner.UNMANAGED) return null
      val result = readSmallFile(File(context.filesDir, SWITCH_RESULT), 16)?.removeSuffix("\n")
      if (File(context.filesDir, SWITCH_REQUEST).exists() || result == "pending") return "pending"
      return when (current) {
        Owner.APP -> if (result == "failed-root") "failed-root" else "app"
        Owner.ROOT -> when (result) {
          "recovering", "unavailable", "failed-app" -> result
          else -> "root"
        }
        Owner.BLOCKED -> "blocked"
        Owner.UNMANAGED -> null
      }
    }

    @Synchronized
    fun requestSwitch(context: Context, enable: Boolean) {
      val expectedState = if (enable) "app" else "root"
      val failedResult = if (enable) "failed-root" else "failed-app"
      val current = settingsState(context)
      check(current == expectedState || current == failedResult || current == "unavailable") {
        "owner cannot be switched"
      }

      val request = File(context.filesDir, SWITCH_REQUEST)
      val temporary = File.createTempFile("root-history-request-", ".tmp", context.filesDir)
      try {
        Os.chmod(temporary.absolutePath, 0x180) // 0600
        temporary.outputStream().use { stream ->
          val action = if (enable) "root\n" else "app\n"
          stream.write(action.toByteArray(Charsets.UTF_8))
          stream.fd.sync()
        }
        // The app publishes requests and the controller only consumes them.
        Os.rename(temporary.absolutePath, request.absolutePath)
      } finally {
        temporary.delete()
      }
    }

    fun allowsLocalDataDirectory(context: Context): Boolean = when (owner(context)) {
      Owner.APP, Owner.UNMANAGED -> true
      Owner.ROOT, Owner.BLOCKED -> false
    }

    fun route(context: Context, method: String, args: JSONArray): String? {
      val managed = owner(context)
      if (managed == Owner.APP || !BuildConfig.DEBUG) return null
      if (managed == Owner.BLOCKED) throw failure("root history ownership is switching or invalid")
      val config = socketConfig(context)
      val isSetupRead = method == "setupState" || method == "detectSetupSource"
      if (managed == Owner.UNMANAGED && (!config.exists() || isSetupRead)) return null

      val token = readSmallFile(config, 34)?.trim()?.takeIf(tokenFormat::matches)
        ?: throw failure("invalid root history probe configuration")
      return when (method) {
        "setupState" -> """{"complete":true,"source":"","default_source":""}"""
        "detectSetupSource" -> """{"status":"none","source":""}"""
        else -> RootHistoryProbe(context, token).call(method, args)
      }
    }

    fun ordinaryDerpMap(context: Context): String? {
      if (owner(context) != Owner.APP) return null
      val raw = readSmallFile(File(context.filesDir, "root-history-derp-map"), 512)?.trim() ?: return null
      val uri = runCatching { URI(raw) }.getOrNull() ?: return null
      return raw.takeIf {
        uri.scheme == "http" && uri.host == "127.0.0.1" && uri.port in 1..65535 &&
          uri.userInfo == null && uri.fragment == null
      }
    }

    fun failure(message: String): IllegalStateException =
      IllegalStateException(JSONObject().put("code", "invalid_state").put("message", message).toString())

    private fun socketConfig(context: Context) = File(context.filesDir, "root-history-probe.socket")

    private fun readSmallFile(file: File, maxBytes: Int): String? = runCatching {
      file.inputStream().use { stream ->
        val size = stream.channel.size()
        if (size !in 1L..maxBytes.toLong()) return null
        val bytes = ByteArray(size.toInt())
        DataInputStream(stream).readFully(bytes)
        if (stream.read() == -1) bytes.toString(Charsets.UTF_8) else null
      }
    }.getOrNull()
  }
}
