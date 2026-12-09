package app.uniclipboard.engine

import android.app.Application
import android.content.AttributionSource
import android.content.ClipData
import android.content.ClipDescription
import android.content.ContentResolver
import android.content.Context
import android.os.Build
import android.os.DeadObjectException
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.provider.Settings
import android.util.Log
import androidx.annotation.Keep
import org.json.JSONArray
import org.json.JSONObject
import java.lang.reflect.InvocationTargetException

/**
 * Privileged Shizuku UserService running in shell UID (2000) to read/write the system clipboard
 * without an overlay window.
 *
 * Hardening vs v1:
 * - Supports Shizuku 13.x Context-injected constructor alongside no-arg fallback.
 *   Clipboard image URI bytes use the shell provider Binder, not a UserService ContentResolver.
 * - Clears cached `IClipboard` Binder handle on `DeadObjectException` (e.g. system_server restart)
 *   and re-acquires transparently.
 * - Exposes lightweight `getPrimaryClipStamp()` via `getPrimaryClipDescription` to avoid serializing
 *   full clipboard payloads on idle checks.
 * - Preserves `html` alongside plain text.
 */
@Keep
class ClipboardUserService : IClipboardUserService.Stub {
  private val serviceContext: Context?

  @Keep
  constructor() : super() {
    serviceContext = null
    Log.i(TAG, "ClipboardUserService created (uid=${android.os.Process.myUid()}, pid=${android.os.Process.myPid()}, hasContext=false)")
  }

  @Keep
  constructor(context: Context) : super() {
    serviceContext = context
    Log.i(TAG, "ClipboardUserService created (uid=${android.os.Process.myUid()}, pid=${android.os.Process.myPid()}, hasContext=true)")
  }

  companion object {
    private const val TAG = "UnicShizukuService"
    private const val PACKAGE_NAME = "com.android.shell"

    init {
      if (android.os.Process.myUid() == 0) {
        try {
          android.system.Os.setgid(2000)
          android.system.Os.setuid(2000)
        } catch (_: Exception) {
        }
      }
    }

    @Volatile
    private var cachedClipboardService: Any? = null

    private fun getClipboardService(forceRefresh: Boolean = false): Any? {
      if (!forceRefresh) {
        cachedClipboardService?.let { return it }
      }
      return try {
        val serviceManager = Class.forName("android.os.ServiceManager")
        val binder = serviceManager.getMethod("getService", String::class.java)
          .invoke(null, "clipboard") as? IBinder ?: return null
        val stub = Class.forName("android.content.IClipboard\$Stub")
        stub.getMethod("asInterface", IBinder::class.java).invoke(null, binder).also {
          cachedClipboardService = it
          Log.i(TAG, "Acquired system IClipboard service (refresh=$forceRefresh)")
        }
      } catch (error: Exception) {
        Log.e(TAG, "Failed to obtain clipboard service: ${error.javaClass.simpleName}")
        cachedClipboardService = null
        null
      }
    }

    private fun fallbackApplication(): Application? {
      return try {
        val activityThread = Class.forName("android.app.ActivityThread")
        activityThread.getMethod("currentApplication").invoke(null) as? Application
      } catch (_: Exception) {
        try {
          val appGlobals = Class.forName("android.app.AppGlobals")
          appGlobals.getMethod("getInitialApplication").invoke(null) as? Application
        } catch (error: Exception) {
          Log.e(TAG, "Failed to obtain application context: ${error.javaClass.simpleName}")
          null
        }
      }
    }
  }

  @Volatile
  private var cachedShellResolver: ContentResolver? = null

  private fun contentResolver(): ContentResolver? {
    cachedShellResolver?.let { return it }
    val base = serviceContext ?: fallbackApplication() ?: return null
    val shellContext = try {
      base.createPackageContext(PACKAGE_NAME, Context.CONTEXT_IGNORE_SECURITY)
    } catch (error: Exception) {
      Log.w(TAG, "createPackageContext($PACKAGE_NAME) failed: ${error.javaClass.simpleName}")
      base
    }
    return shellContext.contentResolver?.also { cachedShellResolver = it }
  }

  override fun init(callerToken: IBinder) {
    try {
      callerToken.linkToDeath({
        Log.w(TAG, "Caller process died; destroying ClipboardUserService")
        destroy()
      }, 0)
      Log.i(TAG, "ClipboardUserService linked to caller death")
    } catch (error: Exception) {
      Log.w(TAG, "Failed to link caller death: ${error.javaClass.simpleName}")
    }
  }

  override fun getPrimaryClipStamp(): String {
    val desc = invokeClipboard("getPrimaryClipDescription") as? ClipDescription ?: return ""
    val timestamp = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) desc.timestamp else 0L
    if (timestamp <= 0L) return ""
    val mime = if (desc.mimeTypeCount > 0) desc.getMimeType(0) else ""
    val label = desc.label?.toString().orEmpty()
    return "$timestamp|${desc.mimeTypeCount}|$mime|$label"
  }

  override fun getPrimaryClipJson(): String {
    val clip = invokeClipboard("getPrimaryClip") as? ClipData ?: return ""
    if (clip.itemCount == 0) return ""
    val description = clip.description ?: return ""
    val item = clip.getItemAt(0)
    val uri = item.uri
    val advertisedMimes = (0 until description.mimeTypeCount)
      .map { description.getMimeType(it) }.filter { it.isNotEmpty() }
    val providerMime = uri?.takeIf {
      clip.itemCount == 1 && it.scheme == ContentResolver.SCHEME_CONTENT &&
        advertisedMimes.none { mime -> mime.startsWith("image/", ignoreCase = true) }
    }?.let { ShizukuUriReader.mimeType(it) }
    val mimeTypes = advertisedMimes.plus(providerMime.orEmpty()).filter { it.isNotEmpty() }
    val mimeType = mimeTypes.firstOrNull() ?: "application/octet-stream"
    val type = when {
      uri != null && mimeTypes.any { it.startsWith("image/", ignoreCase = true) } -> "image"
      mimeType.startsWith("text/") && item.text != null -> "text"
      uri != null -> "files"
      item.text != null -> "text"
      else -> "unsupported"
    }
    val content = if (type == "text") item.text?.toString().orEmpty() else uri.toString()

    return JSONObject().apply {
      put("type", type)
      if (type != "unsupported") put("content", content)
      put("html", item.htmlText ?: "")
      put("mimeType", mimeType)
      put("mimeTypes", JSONArray(mimeTypes))
      put("version", androidClipboardVersion(clip))
    }.toString()
  }

  override fun copyPrimaryClipToFile(destination: ParcelFileDescriptor, expectedVersion: String): String {
    if (android.os.Process.myUid() != 2000 || expectedVersion.isEmpty()) return "unavailable"
    val clip = invokeClipboard("getPrimaryClip") as? ClipData ?: return "unavailable"
    if (clip.itemCount == 0 || androidClipboardVersion(clip) != expectedVersion) return "source_changed"
    val uri = clip.getItemAt(0).uri ?: return "unsupported"
    if (uri.scheme != ContentResolver.SCHEME_CONTENT) return "unsupported"
    val copied = ShizukuUriReader.copy(uri, destination)
    if (copied != "ok") return copied
    val current = invokeClipboard("getPrimaryClip") as? ClipData ?: return "source_changed"
    return if (androidClipboardVersion(current) == expectedVersion) "ok" else "source_changed"
  }

  override fun getPrimaryClipVersion(): String? {
    // A null IClipboard result can also mean that the OS denied the read.
    val clip = invokeClipboard("getPrimaryClip") as? ClipData ?: return null
    return androidClipboardVersion(clip)
  }

  override fun setPrimaryClipText(text: String, expectedVersion: String?): String? {
    val clip = ClipData.newPlainText("Unic", text)
    val writeId = clip.markClipboardWrite()
    if (expectedVersion != null && getPrimaryClipVersion() != expectedVersion) return CLIPBOARD_WRITE_CONFLICT
    if (invokeClipboard("setPrimaryClip", clip) == null) return null
    val current = invokeClipboard("getPrimaryClip") as? ClipData
    return verifiedClipboardWriteVersion(current, writeId).orEmpty()
  }

  override fun setPrimaryClipUri(uriString: String, mimeType: String, expectedVersion: String?): String? {
    val uri = runCatching { Uri.parse(uriString) }.getOrNull() ?: return null
    val resolvedMime = mimeType.ifBlank { "image/png" }
    val clip = ClipData(
      ClipDescription("Unic", arrayOf(resolvedMime)),
      ClipData.Item(uri),
    )
    val writeId = clip.markClipboardWrite()
    if (expectedVersion != null && getPrimaryClipVersion() != expectedVersion) return CLIPBOARD_WRITE_CONFLICT
    if (invokeClipboard("setPrimaryClip", clip) == null) return null
    val current = invokeClipboard("getPrimaryClip") as? ClipData
    return verifiedClipboardWriteVersion(current, writeId).orEmpty()
  }

  override fun resolveBackgroundClipboardRestriction(): Boolean {
    val resolver = contentResolver() ?: return false
    return try {
      Settings.Secure.putInt(resolver, "mi_lab_ai_clipboard_enable", 0) &&
        Settings.Secure.getInt(resolver, "mi_lab_ai_clipboard_enable", 1) == 0
    } catch (error: Exception) {
      Log.e(TAG, "Failed to disable MIUI smart clipboard restriction: ${error.javaClass.simpleName}")
      false
    }
  }

  override fun destroy() {
    Log.i(TAG, "Destroying ClipboardUserService (pid=${android.os.Process.myPid()})")
    cachedClipboardService = null
    System.exit(0)
  }

  private fun invokeClipboard(methodName: String, clipData: ClipData? = null): Any? {
    repeat(2) { attempt ->
      val clipboard = getClipboardService(forceRefresh = attempt > 0) ?: return null
      val methods = clipboard.javaClass.methods
        .filter { it.name == methodName }
        .sortedByDescending { it.parameterCount }

      var sawDeadBinder = false
      for (method in methods) {
        val args = arrayOfNulls<Any>(method.parameterCount)
        var stringIndex = 0
        var supported = true
        method.parameterTypes.forEachIndexed { index, type ->
          args[index] = when {
            ClipData::class.java.isAssignableFrom(type) -> clipData
            type == String::class.java -> if (stringIndex++ == 0) PACKAGE_NAME else null
            type == Int::class.javaPrimitiveType || type == Int::class.java -> 0
            type == Long::class.javaPrimitiveType || type == Long::class.java -> 0L
            type == Boolean::class.javaPrimitiveType || type == Boolean::class.java -> false
            else -> {
              supported = false
              null
            }
          }
        }
        if (!supported || (methodName == "setPrimaryClip" && clipData == null)) continue

        try {
          val result = method.invoke(clipboard, *args)
          return result ?: if (method.returnType == Void.TYPE) true else null
        } catch (error: InvocationTargetException) {
          val cause = error.cause ?: error
          if (cause is DeadObjectException) {
            sawDeadBinder = true
            cachedClipboardService = null
            break
          }
          Log.e(TAG, "Failed ${method.name}: ${cause.javaClass.simpleName}")
        } catch (error: Exception) {
          Log.e(TAG, "Failed ${method.name}: ${error.javaClass.simpleName}")
        }
      }
      if (!sawDeadBinder) return null
    }
    return null
  }
}
