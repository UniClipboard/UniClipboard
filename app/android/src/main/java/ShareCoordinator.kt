package app.uniclipboard.engine

import android.content.Intent
import androidx.compose.runtime.*
import kotlinx.coroutines.*

// Main-thread ownership. Only validated, locally committed rows may be presented.
internal class ShareQueue {
    var waiting by mutableStateOf<List<SendPanel>>(emptyList())
        private set
    var replace by mutableStateOf<SendPanel?>(null)
        private set

    fun enqueue(rows: List<Entry>, current: SendPanel?) {
        if (rows.isEmpty()) return
        val fresh = rows.map { SendPanel(row = it, fromShare = true) }
        // A new batch takes the next slot. Keep all remaining entries in arrival order.
        waiting = if (current == null) waiting + fresh else listOf(fresh.first()) + waiting + fresh.drop(1)
        replace = current?.takeIf { it.row != null }
    }

    fun take(expected: SendPanel): SendPanel? {
        if (waiting.firstOrNull() !== expected) return null
        waiting = waiting.drop(1)
        replace = null
        return expected
    }

    fun dismissed(owner: SendPanel) {
        if (replace === owner) replace = null
    }
}

internal class ShareCoordinator(
    private val history: HistoryRepository,
    private val send: SendCoordinator,
    private val scope: CoroutineScope,
    private val ready: () -> Boolean,
    private val refresh: () -> Unit,
    private val message: (Int) -> Unit,
) {
    val queue = ShareQueue()
    private var staging = 0
    private var importing = false
    private var requested = false

    fun receive(intent: Intent) {
        // Set before the first Binder attach, including cold launches from the chooser.
        history.sharing = true
        staging++
        scope.launch {
            try {
                if (!history.stageShare(intent)) message(R.string.import_failed)
            } catch (e: Exception) {
                ensureActive()
                message(R.string.import_failed)
            } finally {
                staging--
                if (isActive) drain()
            }
        }
    }

    fun drain() {
        if (!history.sharing || !ready()) return
        requested = true
        if (importing || staging != 0) return
        importing = true
        scope.launch {
            try {
                while (requested && ready()) {
                    requested = false
                    val rows = mutableListOf<Entry>()
                    for (id in history.pendingShares()) {
                        if (!ready()) break
                        try {
                            rows.add(history.importShare(id))
                        } catch (e: Exception) {
                            ensureActive()
                            if (ready()) message(R.string.import_failed)
                        }
                    }
                    if (rows.isNotEmpty()) {
                        queue.enqueue(rows, send.panel)
                        if (ready()) refresh()
                    }
                }
            } catch (e: Exception) {
                ensureActive()
                message(R.string.import_failed)
            } finally {
                importing = false
                releaseIfIdle()
            }
        }
    }

    fun dismissed(owner: SendPanel) {
        queue.dismissed(owner)
        releaseIfIdle()
    }

    private fun releaseIfIdle() {
        if (!history.sharing || staging != 0 || importing || queue.waiting.isNotEmpty() ||
            send.panel?.fromShare == true) return
        history.sharing = false
        scope.launch {
            try {
                history.releaseShare()
            } catch (e: Exception) {
                ensureActive()
                message(R.string.failed)
            }
        }
    }
}
