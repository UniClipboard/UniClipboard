package app.uniclipboard.engine

import android.app.Activity
import android.app.ActivityManager
import android.content.Context
import android.net.Uri
import androidx.core.content.edit
import java.io.File

internal enum class ClipboardAccessMethod(val wireValue: String) {
  OVERLAY_POLLING("overlay-polling"),
  OVERLAY_EVENT("overlay-event"),
  SHIZUKU("shizuku");

  companion object {
    fun fromWire(value: String?): ClipboardAccessMethod =
      entries.firstOrNull { it.wireValue == value } ?: OVERLAY_POLLING
  }
}

internal enum class BackgroundSyncNetwork(val wireValue: String) {
  ANY("any"),
  WIFI("wifi");

  companion object {
    fun fromWire(value: String?): BackgroundSyncNetwork =
      entries.firstOrNull { it.wireValue == value } ?: ANY
  }
}

internal sealed class AndroidClipSnapshot(open val version: String?) {
  val copiedAtMs: Long get() = version?.substringBefore(':')?.toLongOrNull() ?: 0L

  object Empty : AndroidClipSnapshot(null)
  data class Text(val text: String, val html: String, override val version: String? = null) : AndroidClipSnapshot(version)
  data class ImageUri(val uri: Uri, val mimes: List<String>, override val version: String? = null) : AndroidClipSnapshot(version)
  data class StagedImageFile(val file: File, val mimes: List<String>, override val version: String? = null) : AndroidClipSnapshot(version)
}

internal object BackgroundSyncPrefs {
  private const val FILE = "unic.background-sync"
  private const val KEY_ENABLED = "enabled"
  private const val KEY_FOREGROUND_NOTIFICATION = "foreground_notification"
  private const val KEY_BACKGROUND_DOWNLOAD = "background_download"
  private const val KEY_BACKGROUND_UPLOAD = "background_upload"
  private const val KEY_NETWORK = "network"
  private const val KEY_CLIPBOARD_METHOD = "clipboard_access_method"
  private const val KEY_AUTO_APPLY_RECEIVED = "auto_apply_received"
  private const val KEY_LAST_CLIPBOARD_GENERATION = "last_clipboard_generation"
  private const val KEY_AUTOMATIC_CAPTURE = "automatic_capture"
  private const val KEY_DEVICE_NAME = "device_name"
  private const val KEY_EXCLUDE_FROM_RECENTS = "exclude_from_recents"

  /**
   * Process-scoped pause flag triggered by the notification's "Pause" action.
   * Resets automatically when the app process cold-starts or when the user resumes.
   */
  @Volatile
  var tempDisabled: Boolean = false

  private fun prefs(context: Context) =
    context.applicationContext.getSharedPreferences(FILE, Context.MODE_PRIVATE)

  fun enabled(context: Context): Boolean = prefs(context).getBoolean(KEY_ENABLED, false)

  fun setEnabled(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_ENABLED, value) }
  }

  fun foregroundNotification(context: Context): Boolean =
    prefs(context).getBoolean(KEY_FOREGROUND_NOTIFICATION, true)

  fun setForegroundNotification(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_FOREGROUND_NOTIFICATION, value) }
  }

  fun backgroundDownload(context: Context): Boolean =
    prefs(context).getBoolean(KEY_BACKGROUND_DOWNLOAD, true)

  fun setBackgroundDownload(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_BACKGROUND_DOWNLOAD, value) }
  }

  fun backgroundUpload(context: Context): Boolean =
    prefs(context).getBoolean(KEY_BACKGROUND_UPLOAD, true)

  fun setBackgroundUpload(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_BACKGROUND_UPLOAD, value) }
  }

  fun network(context: Context): BackgroundSyncNetwork =
    BackgroundSyncNetwork.fromWire(prefs(context).getString(KEY_NETWORK, BackgroundSyncNetwork.ANY.wireValue))

  fun setNetwork(context: Context, value: BackgroundSyncNetwork) {
    prefs(context).edit { putString(KEY_NETWORK, value.wireValue) }
  }

  fun clipboardAccessMethod(context: Context): ClipboardAccessMethod =
    ClipboardAccessMethod.fromWire(
      prefs(context).getString(KEY_CLIPBOARD_METHOD, ClipboardAccessMethod.OVERLAY_POLLING.wireValue)
    )

  fun setClipboardAccessMethod(context: Context, value: ClipboardAccessMethod) {
    prefs(context).edit { putString(KEY_CLIPBOARD_METHOD, value.wireValue) }
  }

  fun autoApplyReceived(context: Context): Boolean =
    prefs(context).getBoolean(KEY_AUTO_APPLY_RECEIVED, false)

  fun setAutoApplyReceived(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_AUTO_APPLY_RECEIVED, value) }
  }

  // Only a timestamped Android copy is distinguishable from a new copy of identical data.
  private fun generationDigest(version: String): String? {
    if ((version.substringBefore(':').toLongOrNull() ?: 0L) <= 0L) return null
    return sha256Hex(version.toByteArray(Charsets.UTF_8))
  }

  fun observedGeneration(context: Context, version: String): Boolean {
    val digest = generationDigest(version) ?: return false
    return prefs(context).getString(KEY_LAST_CLIPBOARD_GENERATION, null) == digest
  }

  fun rememberGeneration(context: Context, version: String) {
    val digest = generationDigest(version) ?: return
    prefs(context).edit { putString(KEY_LAST_CLIPBOARD_GENERATION, digest) }
  }

  // Only the standalone client calls this. Preserve choices made in a previous installation.
  fun initializeNativeDefaults(context: Context) {
    val settings = prefs(context)
    if (!settings.contains(KEY_AUTOMATIC_CAPTURE)) {
      settings.edit { putBoolean(KEY_AUTOMATIC_CAPTURE, false) }
    }
  }

  fun automaticCapture(context: Context): Boolean =
    prefs(context).getBoolean(KEY_AUTOMATIC_CAPTURE, true)

  fun setAutomaticCapture(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_AUTOMATIC_CAPTURE, value) }
  }

  fun deviceName(context: Context): String? =
    prefs(context).getString(KEY_DEVICE_NAME, null)?.trim()?.takeIf { it.isNotEmpty() }

  fun setDeviceName(context: Context, value: String?) {
    val clean = value?.trim()?.takeIf { it.isNotEmpty() }
    prefs(context).edit {
      if (clean == null) remove(KEY_DEVICE_NAME) else putString(KEY_DEVICE_NAME, clean)
    }
  }

  fun excludeFromRecents(context: Context): Boolean =
    prefs(context).getBoolean(KEY_EXCLUDE_FROM_RECENTS, false)

  fun setExcludeFromRecents(context: Context, value: Boolean) {
    prefs(context).edit { putBoolean(KEY_EXCLUDE_FROM_RECENTS, value) }
  }

  fun isEffectivelyEnabled(context: Context): Boolean = enabled(context) && !tempDisabled
}

internal object BackgroundSyncRecents {
  fun apply(context: Context, activity: Activity?, exclude: Boolean) {
    val am = context.applicationContext.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager ?: return
    val tasks = runCatching { am.appTasks }.getOrNull() ?: return
    if (tasks.isEmpty()) return

    val targetTaskId = activity?.taskId
    var applied = false
    if (targetTaskId != null && targetTaskId != -1) {
      for (task in tasks) {
        val info = runCatching { task.taskInfo }.getOrNull() ?: continue
        val id = info.taskId
        if (id == targetTaskId) {
          runCatching { task.setExcludeFromRecents(exclude) }
          applied = true
          break
        }
      }
    }
    if (!applied) {
      for (task in tasks) {
        runCatching { task.setExcludeFromRecents(exclude) }
      }
    }
  }
}

internal object ServiceStopRecord {
  const val USER_STOP = "user_stop"
  const val USER_PAUSE = "user_pause"
  const val SYSTEM_TIMEOUT = "system_timeout"
  const val START_DENIED = "start_denied"
  const val SYSTEM_RESTART = "system_restart"
  const val POLICY = "policy"

  val USER_CHOSEN = setOf(USER_STOP, USER_PAUSE, POLICY)

  private const val FILE = "unic.background-service-stop"
  private const val KEY_REASON = "last_stop_reason"
  private const val KEY_AT = "last_stop_at"

  private fun prefs(context: Context) =
    context.applicationContext.getSharedPreferences(FILE, Context.MODE_PRIVATE)

  fun write(context: Context, reason: String) {
    prefs(context).edit {
      putString(KEY_REASON, reason)
      putLong(KEY_AT, System.currentTimeMillis())
    }
  }

  fun clear(context: Context) {
    prefs(context).edit { clear() }
  }

  fun lastReason(context: Context): String? = prefs(context).getString(KEY_REASON, null)

  fun lastAt(context: Context): Long? =
    prefs(context).getLong(KEY_AT, 0L).takeIf { it > 0L }
}
