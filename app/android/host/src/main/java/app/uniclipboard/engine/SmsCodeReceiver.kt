package app.uniclipboard.engine

import android.Manifest
import android.app.Application
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Telephony
import android.util.Log
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.launch
import mobile.Mobile

class SmsCodeReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    // The manifest receiver runs in :sync. When the dynamic receiver is active in that
    // same process, let it handle the broadcast once instead of capturing twice.
    if (intent.action != Telephony.Sms.Intents.SMS_RECEIVED_ACTION || dynamicReceiverRegistered) return
    handleSmsBroadcast(this, context, intent)
  }

  companion object {
    private const val TAG = "UnicSmsCodeReceiver"

    @Volatile private var dynamicReceiverRegistered = false
    private var dynamicReceiver: BroadcastReceiver? = null

    @Synchronized
    fun registerDynamic(context: Context) {
      if (dynamicReceiver != null) return
      val app = context.applicationContext
      if (Application.getProcessName() != "${app.packageName}:sync") return
      val receiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
          if (intent.action == Telephony.Sms.Intents.SMS_RECEIVED_ACTION) handleSmsBroadcast(this, context, intent)
        }
      }
      val filter = IntentFilter(Telephony.Sms.Intents.SMS_RECEIVED_ACTION)
      try {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
          // ColorOS checks the default process name for manifest receivers. A dynamic
          // receiver registered in the live :sync process avoids that false skip.
          app.registerReceiver(
            receiver,
            filter,
            Manifest.permission.BROADCAST_SMS,
            null,
            Context.RECEIVER_EXPORTED,
          )
        } else {
          @Suppress("UnspecifiedRegisterReceiverFlag")
          app.registerReceiver(receiver, filter, Manifest.permission.BROADCAST_SMS, null)
        }
        dynamicReceiver = receiver
        dynamicReceiverRegistered = true
      } catch (error: Exception) {
        Log.w(TAG, "Dynamic SMS receiver registration failed: ${error.javaClass.simpleName}")
      }
    }

    private fun handleSmsBroadcast(receiver: BroadcastReceiver, context: Context, intent: Intent) {
      val app = context.applicationContext
      if (!SmsCodeCaptureSetting.isEnabled(app)) return

      val messages = runCatching { Telephony.Sms.Intents.getMessagesFromIntent(intent) }.getOrNull()
        ?: return
      val body = messages.joinToString("") { it.messageBody.orEmpty() }
      val code = (SmsVerificationCodeRecognizer.recognize(body) as? SmsCodeResult.Match)?.code
        ?: return
      Log.i(TAG, "SMS verification code recognized")

      val pending = receiver.goAsync()
      val handler = Handler(Looper.getMainLooper())
      val completed = AtomicBoolean()
      val cancel = Mobile.newCancelToken()
      fun finish() {
        if (completed.compareAndSet(false, true)) pending.finish()
      }
      val timeout = Runnable {
        cancel.cancel()
        finish()
      }
      // Bound the broadcast lifetime even when the Engine worker is busy.
      handler.postDelayed(timeout, 8_000L)
      UnicEngineHost.engineScope.launch {
        try {
          if (!completed.get()) UnicEngineHost.captureSmsCode(app, code, cancel) { !completed.get() }
        } catch (error: Exception) {
          Log.w(TAG, "Verification code capture failed: ${error.javaClass.simpleName}")
        } finally {
          handler.removeCallbacks(timeout)
          finish()
        }
      }
    }
  }
}

internal object SmsCodeCaptureSetting {
  fun isEnabled(context: Context): Boolean =
    hasPermission(context) && context.packageManager.getComponentEnabledSetting(receiver(context)) ==
      PackageManager.COMPONENT_ENABLED_STATE_ENABLED

  fun setEnabled(context: Context, enabled: Boolean): Boolean {
    val effective = enabled && hasPermission(context)
    context.packageManager.setComponentEnabledSetting(
      receiver(context),
      if (effective) PackageManager.COMPONENT_ENABLED_STATE_ENABLED
      else PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
      PackageManager.DONT_KILL_APP,
    )
    return effective
  }

  private fun hasPermission(context: Context): Boolean =
    context.checkSelfPermission(Manifest.permission.RECEIVE_SMS) == PackageManager.PERMISSION_GRANTED

  private fun receiver(context: Context): ComponentName = ComponentName(context, SmsCodeReceiver::class.java)
}
