package app.uniclipboard.engine

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.IBinder
import android.os.Looper
import android.os.RemoteException
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit

internal class EngineBridgeConnection(
  context: Context,
  private val ui: IEngineUi,
  private val foreground: () -> Boolean,
  private val shareSessionActive: () -> Boolean,
  private val disconnected: () -> Unit,
) {
  private val app = context.applicationContext
  private val lock = Any()
  private var link: Link? = null
  private var closed = false
  @Volatile private var initializeArgs: String? = null

  private inner class Link : ServiceConnection {
    val ready = CompletableFuture<IEngineBridge>()
    var attached = false

    override fun onServiceConnected(name: ComponentName, binder: IBinder) {
      ready.complete(IEngineBridge.Stub.asInterface(binder))
    }

    override fun onServiceDisconnected(name: ComponentName) { drop(this) }
    override fun onBindingDied(name: ComponentName) { drop(this) }
    override fun onNullBinding(name: ComponentName) { drop(this) }
  }

  fun call(method: String, args: JSONArray): String {
    check(Looper.myLooper() != Looper.getMainLooper()) { "engine calls require a worker" }
    val current = synchronized(lock) {
      check(!closed) { "engine client is closed" }
      link ?: Link().also {
        if (!app.bindService(Intent(app, EngineBridgeService::class.java), it, Context.BIND_AUTO_CREATE)) {
          error("could not bind engine service")
        }
        link = it
      }
    }

    val bridge = try {
      current.ready.get(10, TimeUnit.SECONDS)
    } catch (error: Exception) {
      drop(current)
      throw error
    }
    try {
      synchronized(current) {
        check(synchronized(lock) { !closed && link === current }) { "engine client is closed" }
        if (!current.attached) {
          bridge.attach(ui, shareSessionActive())
          if (synchronized(lock) { closed || link !== current }) {
            bridge.detach(ui)
            error("engine client is closed")
          }
          transact(bridge, "setShareSessionActive", bridgeArgs(shareSessionActive()))
          transact(bridge, "foreground", bridgeArgs(foreground()))
          initializeArgs?.let {
            if (method != "initialize") transact(bridge, "initialize", JSONArray(it))
          }
          current.attached = true
        }
      }
      val result = transact(bridge, method, args)
      if (method == "initialize") initializeArgs = args.toString()
      if (method == "shutdown" || method == "beginLaterMigration" || method == "runSetupMigration") {
        initializeArgs = null
      }
      return result
    } catch (error: RemoteException) {
      drop(current)
      throw error
    }
  }

  private fun transact(bridge: IEngineBridge, method: String, args: JSONArray): String {
    return EngineBridgePayload.create(app, args.toString()).use { input ->
      bridge.call(ui, method, input).use { reply ->
        val value = reply.text()
        if (reply.failure) throw IllegalStateException(value)
        value
      }
    }
  }

  fun close() {
    val old = synchronized(lock) {
      closed = true
      link.also { link = null }
    } ?: return
    if (old.ready.isDone && !old.ready.isCompletedExceptionally) {
      runCatching { old.ready.getNow(null)?.detach(ui) }
    }
    old.ready.completeExceptionally(IllegalStateException("engine client is closed"))
    runCatching { app.unbindService(old) }
  }

  private fun drop(current: Link) {
    synchronized(lock) {
      if (link !== current) return
      link = null
    }
    current.ready.completeExceptionally(IllegalStateException("engine service is unavailable"))
    runCatching { app.unbindService(current) }
    disconnected()
  }
}

internal fun bridgeArgs(vararg values: Any?): JSONArray =
  JSONArray().apply { values.forEach { put(it ?: JSONObject.NULL) } }
