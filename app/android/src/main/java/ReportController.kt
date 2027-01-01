package app.uniclipboard.engine

import kotlinx.coroutines.*
import org.json.JSONObject

internal class ReportReceipt(
    val id: String, val created: Long, val expires: Long, val deleting: Boolean, val retry: Boolean,
) {
    fun canCopy(now: Long) = !deleting && id.isNotBlank() && expires > now
}

internal class ReportSummary(val count: Int, val bytes: Long, val partial: Boolean)

internal data class ReportPanel(
    val records: List<ReportReceipt> = emptyList(),
    val index: Int = -1,
    val preview: ReportSummary? = null,
    val busy: Boolean = false,
    val status: Int? = null,
) {
    val selected get() = records.getOrNull(index)

    fun allows(action: ReportAction.Command): Boolean {
        if (busy || action.owner !== this) return false
        val row = selected
        return when (action.operation) {
            ReportOperation.Select -> action.index in records.indices && row == null && preview == null
            ReportOperation.History -> records.isNotEmpty()
            ReportOperation.Prepare -> row == null && preview == null
            ReportOperation.Upload -> preview != null
            ReportOperation.Copy -> row != null && !row.deleting && row.id.isNotEmpty()
            ReportOperation.Check -> row != null && !row.deleting && row.id.isEmpty()
            ReportOperation.Retry -> row != null && !row.deleting && row.retry
            ReportOperation.Delete -> row != null
        }
    }
}

internal enum class ReportOperation { Select, History, Prepare, Upload, Copy, Check, Retry, Delete }

internal sealed interface ReportAction : SectionAction {
    data object Open : ReportAction
    data object Dismiss : ReportAction
    data object Export : ReportAction
    class Command(
        val owner: ReportPanel, val operation: ReportOperation, val index: Int = -1,
        val hasFocus: () -> Boolean = { false },
    ) : ReportAction
}

private fun JSONObject.problem() = when (getString("problem")) {
    "" -> null
    "empty" -> R.string.report_empty
    "expiredPreview" -> R.string.report_expired
    "denied" -> R.string.report_denied
    "limited" -> R.string.report_limited
    "missing" -> R.string.report_missing
    "rejected" -> R.string.report_rejected
    "unconfirmed" -> R.string.report_unconfirmed
    "storage" -> R.string.report_storage
    else -> R.string.report_unavailable
}

internal fun JSONObject.reportPanel(): ReportPanel {
    val records = getJSONArray("records").objects().map {
        ReportReceipt(it.getString("report_id"), it.getLong("created_at_ms"), it.getLong("expires_at_ms"),
            it.getBoolean("deleting"), it.getBoolean("can_retry"))
    }
    return ReportPanel(records, getInt("index"), status = problem())
}

internal class ReportController(
    private val history: HistoryRepository,
    private val scope: CoroutineScope,
    private val lifetime: CoroutineScope,
    private val current: () -> SectionState,
    private val publish: (SectionState) -> Unit,
    private val message: (Int) -> Unit,
    private val emit: suspend (HomeEffect) -> Unit,
) {
    private var task: Job? = null
    private var session: String? = null

    private fun release() {
        val id = session ?: return
        session = null
        lifetime.launch { runCatching { history.closeReports(id) } }
    }

    fun close() {
        task?.cancel()
        task = null
        release()
        val state = current()
        if (state.reports != null || state.exporting) publish(state.copy(reports = null, exporting = false))
    }

    fun handle(action: ReportAction) {
        val state = current()
        if (state.page != SettingPage.Diagnostics || state.exporting || state.saving || state.loading) return
        val panel = state.reports
        when (action) {
            ReportAction.Dismiss -> if (panel != null) close()
            ReportAction.Export -> if (panel == null) {
                publish(state.copy(exporting = true))
                task = scope.launch {
                    try {
                        val intent = history.diagnosticArchive()
                        ensureActive()
                        emit(HomeEffect.Launch(intent))
                    } catch (_: Exception) {
                        ensureActive()
                        message(R.string.action_failed)
                    } finally {
                        if (isActive) publish(current().copy(exporting = false))
                    }
                }
            }
            ReportAction.Open -> if (panel == null) run(ReportPanel(), ReportOperation.Prepare)
            is ReportAction.Command -> {
                if (panel == null || !panel.allows(action)) return
                when (action.operation) {
                    ReportOperation.Select -> publish(state.copy(reports = panel.copy(index = action.index, status = null)))
                    ReportOperation.History -> publish(state.copy(reports = ReportPanel(panel.records)))
                    ReportOperation.Copy -> copy(panel, action.hasFocus)
                    else -> run(panel, action.operation)
                }
            }
        }
    }

    private fun copy(panel: ReportPanel, hasFocus: () -> Boolean) {
        val row = checkNotNull(panel.selected)
        val pending = panel.copy(busy = true, status = null)
        publish(current().copy(reports = pending))
        task = scope.launch {
            val status = try {
                if (!row.canCopy(System.currentTimeMillis())) R.string.report_id_expired
                else {
                    history.copyPlain(row.id, row.expires, hasFocus)
                    R.string.clipboard_done
                }
            } catch (_: Exception) {
                ensureActive()
                if (row.canCopy(System.currentTimeMillis())) R.string.action_failed else R.string.report_id_expired
            }
            if (current().reports === pending) publish(current().copy(reports = panel.copy(status = status)))
        }
    }

    private fun run(panel: ReportPanel, operation: ReportOperation) {
        val pending = if (operation == ReportOperation.Delete) ReportPanel(busy = true)
            else panel.copy(busy = true, status = null)
        publish(current().copy(reports = pending))
        task = scope.launch {
            val result = try {
                if (session == null) {
                    val opened = withContext(NonCancellable) { history.openReports() }
                    if (!isActive) {
                        withContext(NonCancellable) { history.closeReports(opened) }
                        return@launch
                    }
                    session = opened
                }
                execute(checkNotNull(session), panel, operation)
            } catch (_: Exception) {
                ensureActive()
                release()
                ReportPanel(status = R.string.report_unavailable)
            }
            ensureActive()
            if (current().reports === pending) publish(current().copy(reports = result))
        }
    }

    private suspend fun execute(id: String, panel: ReportPanel, operation: ReportOperation): ReportPanel {
        if (operation == ReportOperation.Prepare) {
            val saved = if (panel.records.isEmpty()) {
                val loaded = history.reportAction(id, "history", -1).reportPanel()
                if (loaded.status != null) return loaded
                loaded
            } else panel
            val data = history.reportAction(id, "prepare", -1)
            data.problem()?.let { return saved.copy(status = it) }
            return saved.copy(preview = ReportSummary(data.getInt("count"), data.getLong("size"),
                data.getBoolean("partial")), status = null)
        }
        val updated = history.reportAction(id, operation.name.lowercase(), panel.index).reportPanel()
        return if (operation == ReportOperation.Delete && updated.index == -1 && updated.status == null)
            updated.copy(status = R.string.report_deleted) else updated
    }
}
