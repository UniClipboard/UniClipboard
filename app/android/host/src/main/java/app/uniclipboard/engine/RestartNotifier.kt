package app.uniclipboard.engine

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import androidx.annotation.StringRes
import androidx.core.app.NotificationCompat

/**
 * Posts a high-priority "tap to resume background sync" notification when Android refuses a
 * background FGS restart or terminates the foreground service unexpectedly.
 */
internal object RestartNotifier {
  private const val NOTIFY_ID = 8133
  private const val SHIZUKU_NOTIFY_ID = 8134
  private const val CLIPBOARD_NOTIFY_ID = 8135
  @Volatile private var shizukuUnavailableShown = false

  fun show(
    context: Context,
    @StringRes contentResId: Int = R.string.unic_background_sync_restart_content,
  ) {
    postNotification(
      context = context,
      notifyId = NOTIFY_ID,
      requestCode = 10,
      titleResId = R.string.unic_background_sync_restart_title,
      contentResId = contentResId,
    )
  }

  fun cancel(context: Context) {
    val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
    runCatching { nm.cancel(NOTIFY_ID) }
  }

  fun showClipboardFailure(context: Context) {
    postNotification(context, CLIPBOARD_NOTIFY_ID, 12, R.string.unic_clipboard_failure_title,
      R.string.unic_clipboard_failure_content)
  }

  fun cancelClipboardFailure(context: Context) {
    val manager = context.getSystemService(NotificationManager::class.java)
    runCatching { manager.cancel(CLIPBOARD_NOTIFY_ID) }
  }

  fun showShizukuUnavailable(context: Context) {
    if (shizukuUnavailableShown) return
    shizukuUnavailableShown = true
    postNotification(
      context = context,
      notifyId = SHIZUKU_NOTIFY_ID,
      requestCode = 11,
      titleResId = R.string.unic_shizuku_unavailable_title,
      contentResId = R.string.unic_shizuku_unavailable_content,
    )
  }

  fun cancelShizukuUnavailable(context: Context) {
    if (!shizukuUnavailableShown) return
    shizukuUnavailableShown = false
    val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
    runCatching { nm.cancel(SHIZUKU_NOTIFY_ID) }
  }

  private fun postNotification(
    context: Context,
    notifyId: Int,
    requestCode: Int,
    @StringRes titleResId: Int,
    @StringRes contentResId: Int,
  ) {
    val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
    nm.createNotificationChannel(
      NotificationChannel(
        BackgroundSyncService.RESTART_CHANNEL_ID,
        context.getString(R.string.unic_background_sync_restart_channel),
        NotificationManager.IMPORTANCE_HIGH,
      ).apply {
        description = context.getString(R.string.unic_background_sync_restart_channel_desc)
      }
    )

    val launchIntent = context.packageManager.getLaunchIntentForPackage(context.packageName)?.apply {
      addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
    } ?: return

    val pendingIntent = PendingIntent.getActivity(
      context,
      requestCode,
      launchIntent,
      PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
    )

    val notification = NotificationCompat.Builder(context, BackgroundSyncService.RESTART_CHANNEL_ID)
      .setContentTitle(context.getString(titleResId))
      .setContentText(context.getString(contentResId))
      .setSmallIcon(android.R.drawable.stat_notify_sync)
      .setContentIntent(pendingIntent)
      .setAutoCancel(true)
      .setPriority(NotificationCompat.PRIORITY_HIGH)
      .build()

    runCatching { nm.notify(notifyId, notification) }
  }
}
