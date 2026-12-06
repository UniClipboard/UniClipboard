package app.uniclipboard.engine

import android.app.Application
import android.content.AttributionSource
import android.content.ClipData
import android.content.ClipDescription
import android.content.ContentResolver
import android.content.Context
import android.content.res.AssetFileDescriptor
import android.net.Uri
import android.os.Binder
import android.os.Build
import android.os.DeadObjectException
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import android.provider.Settings
import android.util.Log
import androidx.annotation.Keep
import org.json.JSONObject
import java.io.FileOutputStream
import java.lang.reflect.InvocationTargetException
import java.util.concurrent.TimeUnit

/**
 * Privileged Shizuku UserService running in shell UID (2000) to read/write the system clipboard
 * without an overlay window.
 *
 * Hardening vs v1:
 * - Supports Shizuku 13.x Context-injected constructor alongside no-arg fallback so ContentResolver
 *   remains available inside standalone `app_process`.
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
        Log.e(TAG, "Failed to obtain clipboard service", error)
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
          Log.e(TAG, "Failed to obtain application context", error)
          null
        }
      }
    }
  }

  @Volatile
  private var lastClip: ClipData? = null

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
    lastClip = clip

    val description = clip.description ?: return ""
    val item = clip.getItemAt(0)
    val mimeType = if (description.mimeTypeCount > 0) {
      description.getMimeType(0) ?: "application/octet-stream"
    } else {
      "application/octet-stream"
    }
    val uri = item.uri
    val type = when {
      mimeType.startsWith("text/") && item.text != null -> "text"
      mimeType.startsWith("image/") && uri != null -> "image"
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
      put("version", androidClipboardVersion(clip))
      if (uri != null) put("displayName", queryDisplayName(uri))
    }.toString()
  }

  override fun copyPrimaryClipToFile(destination: ParcelFileDescriptor): Boolean {
    val identity = Binder.clearCallingIdentity()
    try {
      val clip = lastClip ?: (invokeClipboard("getPrimaryClip") as? ClipData) ?: run {
        Log.w(TAG, "copyPrimaryClipToFile: clip unavailable")
        return false
      }
      if (clip.itemCount == 0) return false
      val uri = clip.getItemAt(0).uri ?: return false

      if (copyUriViaExternalProvider(uri, destination)) {
        return true
      }

      val resolver = contentResolver()
      if (resolver != null) {
        try {
          val copiedBytes = resolver.openInputStream(uri)?.use { input ->
            FileOutputStream(destination.fileDescriptor).use { output -> input.copyTo(output) }
          }
          if (copiedBytes != null && copiedBytes > 0L) {
            return true
          }
        } catch (error: Exception) {
          Log.w(TAG, "copyPrimaryClipToFile via ContentResolver failed (${error.javaClass.simpleName}); trying content command")
        }
      }

      return copyUriViaContentCommand(uri, destination)
    } finally {
      Binder.restoreCallingIdentity(identity)
    }
  }

  private fun copyUriViaExternalProvider(uri: Uri, destination: ParcelFileDescriptor): Boolean {
    val authority = uri.authority ?: return false
    val token = Binder()
    var am: Any? = null
    var acquired = false
    return try {
      am = Class.forName("android.app.ActivityManager")
        .getMethod("getService")
        .invoke(null) ?: return false
      val getProviderMethod = am.javaClass.methods.firstOrNull {
        it.name == "getContentProviderExternal" && it.parameterCount == 4
      } ?: return false
      val holder = getProviderMethod.invoke(am, authority, 0, token, "*unic*") ?: return false
      acquired = true
      val provider = holder.javaClass.getField("provider").get(holder) ?: return false

      val afd = openAssetFileOnProvider(provider, uri) ?: return false
      val copiedBytes = afd.use { descriptor ->
        descriptor.createInputStream().use { input ->
          FileOutputStream(destination.fileDescriptor).use { output -> input.copyTo(output) }
        }
      }
      if (copiedBytes > 0L) {
        Log.i(TAG, "copyPrimaryClipToFile succeeded via external provider (bytes=$copiedBytes)")
        true
      } else {
        false
      }
    } catch (error: Exception) {
      val cause = (error as? InvocationTargetException)?.cause ?: error
      Log.w(TAG, "copyPrimaryClipToFile via external provider failed (${cause.javaClass.simpleName})")
      false
    } finally {
      if (acquired && am != null) {
        runCatching {
          val removeAsUser = am.javaClass.methods.firstOrNull {
            it.name == "removeContentProviderExternalAsUser" && it.parameterCount == 3
          }
          if (removeAsUser != null) {
            removeAsUser.invoke(am, authority, token, 0)
          } else {
            am.javaClass.methods.firstOrNull {
              it.name == "removeContentProviderExternal" && it.parameterCount == 2
            }?.invoke(am, authority, token)
          }
        }
      }
    }
  }

  private fun openAssetFileOnProvider(provider: Any, uri: Uri): AssetFileDescriptor? {
    val methods = provider.javaClass.methods.filter { it.name == "openAssetFile" }
    val attribution = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
      AttributionSource.Builder(android.os.Process.myUid())
        .setPackageName(PACKAGE_NAME)
        .build()
    } else {
      null
    }
    for (method in methods) {
      val params = method.parameterTypes
      val args = when {
        attribution != null && params.size == 4 && AttributionSource::class.java.isAssignableFrom(params[0]) ->
          arrayOf<Any?>(attribution, uri, "r", null)
        params.size == 5 && params[0] == String::class.java && params[1] == String::class.java ->
          arrayOf<Any?>(PACKAGE_NAME, null, uri, "r", null)
        params.size == 4 && params[0] == String::class.java ->
          arrayOf<Any?>(PACKAGE_NAME, uri, "r", null)
        else -> null
      } ?: continue
      val result = method.invoke(provider, *args) as? AssetFileDescriptor
      if (result != null) return result
    }
    return null
  }

  private fun copyUriViaContentCommand(uri: Uri, destination: ParcelFileDescriptor): Boolean {
    var process: Process? = null
    return try {
      process = ProcessBuilder(
        "/system/bin/content",
        "read",
        "--user",
        "0",
        "--uri",
        uri.toString(),
      ).start()
      val copiedBytes = process.inputStream.use { input ->
        FileOutputStream(destination.fileDescriptor).use { output -> input.copyTo(output) }
      }
      val exited = process.waitFor(10, TimeUnit.SECONDS)
      if (!exited) {
        process.destroyForcibly()
        Log.w(TAG, "copyPrimaryClipToFile content command timed out")
        return false
      }
      val exitCode = process.exitValue()
      if (exitCode == 0 && copiedBytes > 0L) {
        Log.i(TAG, "copyPrimaryClipToFile succeeded via content command (bytes=$copiedBytes)")
        true
      } else {
        Log.w(TAG, "copyPrimaryClipToFile content command failed (exit=$exitCode, bytes=$copiedBytes)")
        false
      }
    } catch (error: Exception) {
      Log.w(TAG, "copyPrimaryClipToFile content command error: ${error.javaClass.simpleName}")
      false
    } finally {
      process?.destroy()
    }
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

  override fun resolveBackgroundClipboardRestriction(): Boolean {
    val resolver = contentResolver() ?: return false
    return try {
      Settings.Secure.putInt(resolver, "mi_lab_ai_clipboard_enable", 0) &&
        Settings.Secure.getInt(resolver, "mi_lab_ai_clipboard_enable", 1) == 0
    } catch (error: Exception) {
      Log.e(TAG, "Failed to disable MIUI smart clipboard restriction", error)
      false
    }
  }

  override fun destroy() {
    Log.i(TAG, "Destroying ClipboardUserService (pid=${android.os.Process.myPid()})")
    lastClip = null
    cachedClipboardService = null
    System.exit(0)
  }

  private fun queryDisplayName(uri: Uri): String {
    val resolver = contentResolver() ?: return ""
    return try {
      resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
        if (cursor.moveToFirst()) cursor.getString(0).orEmpty() else ""
      }.orEmpty()
    } catch (_: Exception) {
      ""
    }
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
          Log.e(
            TAG,
            "Failed ${method.name}(${method.parameterTypes.joinToString { it.simpleName }})",
            cause,
          )
        } catch (error: Exception) {
          Log.e(
            TAG,
            "Failed ${method.name}(${method.parameterTypes.joinToString { it.simpleName }})",
            error,
          )
        }
      }
      if (!sawDeadBinder) return null
    }
    return null
  }
}
