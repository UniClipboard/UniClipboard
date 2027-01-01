package app.uniclipboard.engine

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONArray

internal fun allOperationsDone(snapshot: String): Boolean {
  val operations = JSONArray(snapshot)
  return (0 until operations.length()).all { index ->
    when (operations.getJSONObject(index).getString("phase")) {
      "succeeded", "failed", "completed" -> true
      else -> false
    }
  }
}

// Confined to the engine worker. Never wait for a collection during a lifecycle callback.
internal class SuspendedHeapTrim(
  private val scope: CoroutineScope,
  private val now: () -> Long,
  private val release: () -> Unit,
  private val awaitQuiet: suspend () -> Unit = { delay(3_000L) },
) {
  private var pending: Job? = null
  private var nextAllowed = 0L

  fun schedule(idle: () -> Boolean) {
    if (pending?.isActive == true || now() < nextAllowed) return
    pending = scope.launch {
      awaitQuiet()
      if (!idle()) return@launch
      nextAllowed = now() + 25_000L
      release()
    }
  }

  fun cancel() {
    pending?.cancel()
    pending = null
  }
}
