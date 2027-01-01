package app.uniclipboard.engine

import androidx.compose.runtime.*
import androidx.core.content.edit
import kotlinx.coroutines.*

internal data class SendUiState(
    val panel: PanelState? = null,
    val busy: Boolean = false,
    val tracking: Any? = null,
    val peers: List<Peer> = emptyList(),
    val failed: Boolean = false,
    val replace: Boolean = false,
)

internal data class PanelState(
    val identity: Any,
    val row: Entry?,
    val draft: String,
    val selected: Set<String>,
    val multi: Boolean,
    val statuses: Map<String, Receipt>,
) {
    // A file receipt must not mark unsent text as complete.
    val done get() = multi && draft.isEmpty() && selected.isNotEmpty() &&
        selected.all { statuses[it]?.accepted == true }

    // Clipboard observation has no recipient argument. Never silently widen a selection.
    fun canPick(action: AddAction) = !multi || (action == AddAction.File && selected.isNotEmpty())
}

internal class SendPanel(val row: Entry? = null, text: String = "", val fromShare: Boolean = false) {
    val identity = Any()
    fun snapshot() = PanelState(identity, row, draft, selected, multi, statuses)

    private var content by mutableStateOf(text)
    var draft: String
        get() = content
        set(value) {
            if (content != value) statuses = emptyMap()
            content = value
        }
    fun finishDraft(submitted: String) {
        if (content == submitted && statuses.isNotEmpty() && statuses.values.all { it.accepted }) {
            content = ""
        }
    }

    val done get() = snapshot().done
    fun canPick(action: AddAction) = snapshot().canPick(action)
    var selected by mutableStateOf(emptySet<String>())
    var multi by mutableStateOf(false)
    var statuses by mutableStateOf(emptyMap<String, Receipt>())
}

internal class SendCoordinator(private val history: HistoryRepository, private val scope: CoroutineScope,
                       private val usage: android.content.SharedPreferences,
                       private val refresh: () -> Unit, private val message: (Int) -> Unit) {
    var panel by mutableStateOf<SendPanel?>(null)
        private set
    private var peers by mutableStateOf(emptyList<Peer>())
    private var failed by mutableStateOf(false)
    val uiState get() = SendUiState(panel?.snapshot(), busy, tracking?.identity, peers, failed)

    fun handle(event: HomeAction.Send) {
        val owner = panel ?: return
        if (event.owner !== owner.identity) return
        when (val action = event.action) {
            SendAction.Dismiss -> dismiss()
            is SendAction.Cancel -> if (tracking === owner) cancel(action.peer)
            is SendAction.Edit -> if (!busy) owner.draft = action.text
            is SendAction.Submit -> submit(owner, action.targets)
            is SendAction.Multi -> if (!busy) {
                owner.multi = action.enabled
                owner.selected = setOfNotNull(action.first)
            }
            is SendAction.Toggle -> if (!busy && owner.multi) {
                val id = action.peer
                owner.selected = if (id in owner.selected) owner.selected - id else owner.selected + id
            }
        }
    }

    fun resume() { tracking?.let(::open) }

    suspend fun observePeers(identity: Any) {
        val owner = panel ?: return
        if (identity !== owner.identity) return
        val counts = usage.all
        while (currentCoroutineContext().isActive && panel === owner) {
            if (history.active) {
                try {
                    val current = history.transfers.peers().sortedByDescending { counts[it.id] as? Int ?: 0 }
                    currentCoroutineContext().ensureActive()
                    if (panel !== owner) return
                    if (history.active) {
                        peers = current
                        failed = false
                        // Keep multi-select active even when every target vanishes.
                        owner.selected = owner.selected.intersect(current.map { it.id }.toSet())
                    }
                } catch (e: Exception) {
                    currentCoroutineContext().ensureActive()
                    if (panel === owner && history.active) failed = true
                }
            }
            delay(1800)
        }
    }

    private fun recordUsage(ids: List<String>) {
        usage.edit { for (id in ids) putInt(id, usage.getInt(id, 0) + 1) }
    }

    var busy by mutableStateOf(false)
        private set
    var tracking by mutableStateOf<SendPanel?>(null)
        private set
    @Volatile private var token: String? = null
    private var submitting: SendPanel? = null
    private val peerTokens = mutableMapOf<String, String>()
    private val cancelled = mutableSetOf<String>()

    fun dismiss() {
        val old = panel ?: return
        panel = null
        // A closed sheet may not start new work. Already queued operations keep running.
        if (old === submitting && old !== tracking) cancel()
    }

    fun cancel(peer: String? = null) {
        val id = if (peer == null) token else {
            if (tracking?.row == null) return
            cancelled.add(peer)
            peerTokens[peer]
        }
        if (id == null) return
        scope.launch(Dispatchers.IO) { runCatching { history.cancelSend(id) } }
    }

    fun open(target: SendPanel) {
        if (busy && target !== tracking) {
            message(R.string.busy)
            return
        }
        peers = emptyList()
        failed = false
        panel = target
    }

    // Like Expo's useHistorySend, an explicit history resend owns one cancellation
    // token per recipient. A tile cannot cancel another recipient's operation.
    private suspend fun sendOne(target: SendPanel, peer: String) {
        var operation = ""
        var session: String? = null
        fun show(status: Receipt) { target.statuses = target.statuses + (peer to status) }
        try {
            withContext(NonCancellable + Dispatchers.IO) { session = history.beginSend() }
            currentCoroutineContext().ensureActive()
            if (peer in cancelled) return
            peerTokens[peer] = checkNotNull(session)
            val result = history.transfers.submit(requireNotNull(target.row), "", null, listOf(peer), session, target.fromShare)
            operation = result.optString("operation_id")
            if (operation.isBlank() || result.optString("sync_disposition") != "queued") {
                show(Receipt(Delivery.NotStarted))
                return
            }
            recordUsage(listOf(peer))
            monitor(operation) { status, done ->
                status[peer]?.let { show(it) }
                if (done && target.statuses[peer]?.busy == true) show(Receipt(Delivery.Unknown))
            }
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            show(Receipt(if (operation.isEmpty()) Delivery.Failed else Delivery.Unknown))
        } finally {
            peerTokens.remove(peer)
            if (cancelled.remove(peer) && target.statuses[peer]?.busy == true) show(Receipt(Delivery.Unknown))
            session?.let { endSession(it) }
        }
    }

    private suspend fun monitor(id: String, update: (Map<String, Receipt>, Boolean) -> Unit) {
        while (currentCoroutineContext().isActive) {
            if (!history.active) { delay(500); continue }
            val (statuses, running) = history.transfers.operation(id)
            update(statuses, !running)
            if (!running) return
            delay(450)
        }
    }

    private suspend fun endSession(id: String) {
        withContext(NonCancellable + Dispatchers.IO) { runCatching { history.cancelSend(id) } }
    }

    private fun finish(target: SendPanel) {
        if (panel !== target && history.active) {
            val statuses = target.statuses.values
            message(statuses.firstOrNull { it.state != Delivery.Received }?.state?.label ?: if (statuses.isEmpty()) R.string.unknown else R.string.received)
        }
    }

    fun submit(owner: SendPanel?, ids: List<String>, pick: Pick? = null) {
        if (busy || panel !== owner || !history.active ||
            (owner?.multi == true && ids.isEmpty()) ||
            (pick?.action == AddAction.Clipboard && ids.isNotEmpty())) {
            pick?.camera?.delete()
            return
        }
        val draft = owner?.draft.orEmpty()
        val row = owner?.row
        owner?.statuses = emptyMap()
        busy = true
        submitting = owner
        scope.launch {
            var submitted = false
            try {
                if (row != null) {
                    require(ids.isNotEmpty())
                    tracking = owner
                    owner.statuses = ids.associateWith { Receipt(Delivery.Preparing) }
                    coroutineScope { for (peer in ids.distinct()) launch { sendOne(owner, peer) } }
                    finish(owner)
                    return@launch
                }
                if (owner != null) {
                    withContext(NonCancellable + Dispatchers.IO) { token = history.beginSend() }
                    ensureActive()
                    if (panel !== owner) return@launch
                }
                val result = history.transfers.submit(null, draft, pick, ids, token)
                submitted = true
                if (result.optBoolean("skipped")) {
                    message(R.string.skip)
                    return@launch
                }
                refresh()
                val operation = result.optString("operation_id")
                if (operation.isBlank()) {
                    if (panel !== owner || !history.active) return@launch
                    when {
                        result.optJSONObject("sync_error")?.optString("code") == "limit_exceeded" &&
                            result.optString("history_id").isNotEmpty() && ids.isEmpty() && pick?.action == AddAction.File -> {
                            val entry = history.record(result.getString("history_id"))
                            if (panel === owner && history.active) panel = SendPanel(entry)
                        }
                        ids.isNotEmpty() || result.optJSONObject("sync_error") != null -> message(R.string.not_started)
                        else -> panel = null
                    }
                    return@launch
                }
                val target = owner ?: result.optString("history_id").takeIf { it.isNotBlank() }?.let {
                    SendPanel(history.record(it))
                } ?: SendPanel()
                tracking = target
                target.statuses = ids.associateWith { Receipt(Delivery.Queued) }
                if (ids.isNotEmpty()) recordUsage(ids)
                monitor(operation) { updates, done ->
                    target.statuses = target.statuses + updates
                    if (done) {
                        target.statuses = target.statuses.mapValues { if (it.value.busy) Receipt(Delivery.Unknown) else it.value }
                        if (pick == null) owner?.finishDraft(draft)
                        finish(target)
                    }
                }
            } catch (e: Exception) {
                ensureActive()
                if (history.active && (owner === panel || submitted)) {
                    val code = runCatching { org.json.JSONObject(e.message.orEmpty()).optString("code") }.getOrNull()
                    message(when {
                        submitted -> R.string.check_transfers
                        code == "permission_denied" || e is SecurityException -> R.string.denied
                        code == "limit_exceeded" -> R.string.size_limit
                        code == "unavailable" || e is TimeoutCancellationException -> R.string.not_ready
                        pick != null -> R.string.import_failed
                        else -> R.string.failed
                    })
                }
            } finally {
                val id = token
                token = null
                submitting = null
                cancelled.clear()
                tracking = null
                busy = false
                if (id != null) endSession(id)
                pick?.camera?.delete()
            }
        }
    }

    // Retain the picker owner and targets together across configuration changes.
    var pickerOwner: SendPanel? = null
    var pickerTargets: List<String> = emptyList()

}
