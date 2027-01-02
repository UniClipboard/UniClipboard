package app.uniclipboard.engine

import android.app.Application
import android.content.Intent
import android.net.Uri
import android.widget.Toast
import androidx.compose.runtime.*
import androidx.core.content.edit
import androidx.lifecycle.AndroidViewModel
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.first

internal sealed interface HomeEffect {
    data class Launch(val intent: Intent) : HomeEffect
    data object Recreate : HomeEffect
    class Authorize(val attempt: CloudLogin) : HomeEffect
    data object RequestSms : HomeEffect
    data object Scan : HomeEffect
    data class Pick(val request: HomeAction.Choose) : HomeEffect
}

internal class HomeViewModel(app: Application) : AndroidViewModel(app) {
    private val history = HistoryRepository(app)
    // Send sessions must finish cleanup before Binder is detached.
    private val lifetime = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val foreground = CoroutineScope(lifetime.coroutineContext + SupervisorJob(lifetime.coroutineContext.job))
    private val prefs = app.getSharedPreferences("home-layout", 0)
    private val launches = MutableSharedFlow<HomeEffect>()
    val effects = launches.asSharedFlow()
    private val previews = PreviewStore(foreground, history.previews) { key ->
        if (key.full && key.row.text) Preview(history.fullText(key.row))
        else history.preview(key.row, key.thumbnail)
    }
    private var state by mutableStateOf(HomeUiState(
        layout = Layout.valueOf(prefs.getString("layout", "Grid")!!),
        previews = previews::lookup
    ))
    private val overlays get() = state.overlays
    private val pager = HistoryPager(foreground, history::page, history::count, { state }, { state = it })
    val send = SendCoordinator(history, lifetime, app.getSharedPreferences("home-send-usage", 0),
        ::historyChanged, ::message)
    private val sections = SectionController(app, foreground, lifetime, history, { state.ready }, ::message, ::invalidate) {
        launches.emit(it)
    }
    val theme get() = sections.state.theme
    val smoothness get() = sections.smoothness
    private val incoming = ShareCoordinator(history, send, lifetime,
        { history.active && state.ready }, ::historyChanged, ::message)
    val uiState get() = state.copy(send = send.uiState.copy(
        replace = state.ready && !send.busy && send.panel != null && incoming.queue.replace === send.panel
    ), section = sections.state.copy(updates = sections.updates.state))
    fun consumeInstaller(intent: Intent) = canLaunch() && sections.updates.consume(intent)
    val nextShare get() = incoming.queue.waiting.firstOrNull()

    fun canAuthorize(attempt: CloudLogin) = canLaunch() && sections.canAuthorize(attempt)

    fun cloudCallback(uri: Uri) = sections.cloudCallback(uri)

    var showGuide by mutableStateOf(!BuildConfig.LAB && !prefs.getBoolean("guide-complete", false))
        private set

    fun completeGuide() {
        sections.handle(SectionAction.Tab(AppTab.Home))
        prefs.edit { putBoolean("guide-complete", true) }
        showGuide = false
    }

    fun receiveShare(intent: Intent) {
        // An external share owns this launch. Do not mark the first-run flow complete.
        if (showGuide) {
            sections.handle(SectionAction.Tab(AppTab.Home))
            showGuide = false
        }
        incoming.receive(intent)
    }

    fun presentShare(expected: SendPanel) {
        if (!canLaunch() || send.busy || sections.state.saving || overlays.saving ||
            state.deleting || expected !== nextShare) return
        if (sections.state.tab != AppTab.Home) sections.handle(SectionAction.Tab(AppTab.Home))
        show(OverlayState())
        incoming.queue.take(expected)?.let(send::open)
    }

    private var copyJob: Job? = null
    private var tagJob: Job? = null
    private var connecting: Job? = null
    private var sharing: Job? = null

    fun start() {
        if (history.active) return
        history.active = true
        invalidate()
        connect()
    }

    fun focusChanged(focused: Boolean) {
        history.focused = focused
        if (focused && history.active && state.ready && !BuildConfig.LAB) foreground.launch {
            try { history.focusGained() } catch (e: Exception) { ensureActive() }
        }
    }

    private fun historyChanged() {
        if (BuildConfig.LAB) invalidate() else if (history.active) history.clipboardChanges.trySend(Unit)
    }

    private fun observeHost() {
        foreground.launch {
            for (signal in history.clipboardChanges) {
                delay(100)
                snapshotFlow {
                    !state.deleting && !state.feed.loading && state.selection.ids == null && overlays.pending == null &&
                        !overlays.visible && send.panel == null
                }.first { it }
                // One snapshot covers every conflated signal queued while the sheet was open.
                history.clipboardChanges.tryReceive()
                state = state.revalidate()
                refreshTags()
            }
        }
        foreground.launch {
            for (signal in history.sectionChanges) {
                delay(100)
                if (sections.state.tab != AppTab.Home && sections.state.page != SettingPage.External) sections.refresh()
            }
        }
        foreground.launch {
            history.receiptChanges.trySend(Unit)
            for (signal in history.receiptChanges) {
                try { history.applyLatest() } catch (e: Exception) {
                    ensureActive() // A failed automatic apply leaves the item available for manual copy.
                }
            }
        }
    }

    fun stop() {
        sections.stop()
        history.focused = false
        history.active = false
        previews.stop()
        foreground.coroutineContext.cancelChildren()
        state = state.copy(ready = false, deleting = false, copied = null,
            overlays = overlays.copy(editor = null, saving = false, tagError = false, pending = null))
        lifetime.launch { runCatching { history.foreground(false) } }
    }

    override fun onCleared() {
        sections.updates.close()
        history.active = false
        previews.stop()
        val pending = lifetime.coroutineContext.job.children.toList()
        pending.forEach { it.cancel() }
        lifetime.launch {
            try {
                pending.joinAll()
                history.close()
            } finally {
                lifetime.cancel()
            }
        }
    }

    fun canLaunch() = history.active && history.focused && state.ready && send.panel == null

    private fun message(id: Int) {
        if (history.active) Toast.makeText(getApplication<Application>(), id, Toast.LENGTH_SHORT).show()
    }

    private fun connect() {
        if (connecting?.isActive == true || !history.active) return
        state = state.copy(failed = false)
        connecting = foreground.launch {
            try {
                if (!BuildConfig.LAB) history.prepareShares()
                history.open()
                history.foreground(true)
                ensureActive()
                state = state.copy(ready = true)
                previews.start()
                refreshTags()
                sections.resume()
                if (!BuildConfig.LAB) {
                    incoming.drain()
                    observeHost()
                }
            } catch (e: Exception) {
                ensureActive()
                state = state.copy(failed = true)
            }
        }
    }

    private fun invalidate() {
        pager.cancel()
        copyJob?.cancel()
        state = state.invalidate()
        refreshTags()
    }

    private fun refreshTags() {
        tagJob?.cancel()
        if (!state.ready || !state.search.active) return
        tagJob = foreground.launch {
            val tags = runCatching { history.tags() }.getOrDefault(emptyList())
            ensureActive()
            state = state.copy(search = state.search.copy(tags = tags))
        }
    }

    private fun search(next: SearchState) {
        if (next == state.search) return
        pager.cancel()
        copyJob?.cancel()
        val entering = next.active != state.search.active
        state = state.changeSearch(next)
        if (entering) refreshTags()
    }

    fun onAction(action: HomeAction, feedbackMs: Long) {
        when (action) {
            HomeAction.ReplayGuide -> if (!BuildConfig.LAB && !showGuide &&
                sections.state.page == SettingPage.Developer && !sections.state.saving) {
                // Replaying is session-only. Leaving halfway must not reset completed setup.
                showGuide = true
            }
            HomeAction.Retry -> connect()
            HomeAction.Search -> search(SearchState(active = true))
            HomeAction.ExitSearch -> search(SearchState())
            is HomeAction.Filter -> search(state.search.change(action.value))
            is HomeAction.Select -> select(SelectionState(action.ids))
            is HomeAction.SetLayout -> {
                state = state.copy(layout = action.value, minimized = false)
                prefs.edit { putString("layout", action.value.name) }
            }
            is HomeAction.Minimize -> if (state.minimized != action.value) state = state.copy(minimized = action.value)
            is HomeAction.Menu -> state = state.copy(minimized = false, overlays = overlays.copy(adding = action.open))
            is SectionAction -> {
                if (action is SectionAction.Tab) state = state.copy(minimized = false)
                sections.handle(action)
            }
            is HomeAction.LoadPage -> pager.load(action)
            HomeAction.Populate -> populate()
            is HomeAction.Observe -> previews.observe(action)
            is HomeAction.Open -> if (state.selection.ids != null) select(state.selection.toggle(action.row.id))
                else show(overlays.copy(held = null, detail = action.row))
            is HomeAction.Hold -> show(overlays.copy(held = action.row))
            is HomeAction.Copy -> {
                if (state.selection.ids != null && !overlays.visible) select(SelectionState())
                copy(action.row, feedbackMs)
            }
            is HomeAction.Delete -> delete(action.rows)
            is HomeAction.Share -> share(action.rows)
            is HomeAction.Request -> show(overlays.copy(held = null, pending = PendingAction(action.row, action.action)))
            is HomeAction.AfterDismiss -> {
                if (overlays.pending !== action.request) return
                show(overlays.copy(pending = null))
                if (action.focused && canLaunch()) perform(action.request, feedbackMs)
            }
            is HomeAction.Tag -> update(action.row, action.tag, action.present)
            HomeAction.CloseEditor -> show(overlays.copy(editor = null))
            HomeAction.CloseDetail -> show(overlays.copy(detail = null, pending = null))
            HomeAction.CloseWords -> show(overlays.copy(words = null))
            is HomeAction.Text -> textAction(action)
            is HomeAction.Send -> {
                val owner = send.panel
                send.handle(action)
                if (owner != null && send.panel == null) incoming.dismissed(owner)
            }
            HomeAction.ResumeSend -> send.resume()
            is HomeAction.Choose -> if (state.ready && history.active) {
                foreground.launch { launches.emit(HomeEffect.Pick(action)) }
            }
        }
    }

    private fun show(next: OverlayState) { state = state.copy(overlays = next) }

    private fun select(next: SelectionState) {
        state = state.copy(selection = next, overlays = overlays.copy(pending = null))
    }

    private fun perform(request: PendingAction, feedbackMs: Long) {
        val row = request.row
        when (request.action) {
            ItemAction.Copy -> copy(row, feedbackMs)
            ItemAction.Send -> send.open(SendPanel(row))
            ItemAction.Pin -> update(row, "pinned", !row.pinned)
            ItemAction.Tags -> show(overlays.copy(tagError = false, editor = row))
            ItemAction.Words -> show(overlays.copy(words = row))
            ItemAction.Select -> {
                show(overlays.copy(detail = null))
                select(SelectionState(setOf(row.id)))
            }
            ItemAction.Delete -> delete(listOf(row))
            ItemAction.Share -> share(listOf(row))
            ItemAction.Open, ItemAction.Plain, ItemAction.Save -> external(request)
        }
    }

    private fun populate() {
        if (!BuildConfig.LAB || !state.ready || state.feed.rows.isNotEmpty() || state.search.active) return
        state = state.copy(ready = false)
        lifetime.launch {
            try { history.populate() }
            catch (e: Exception) { ensureActive(); message(R.string.seed_failed) }
            finally {
                if (history.active) {
                    state = state.copy(ready = true)
                    invalidate()
                }
            }
        }
    }

    private fun copy(row: Entry, feedbackMs: Long) {
        show(overlays.copy(held = null))
        copyJob?.cancel()
        copyJob = foreground.launch {
            val success = runCatching { history.copy(row) }.getOrDefault(false)
            ensureActive()
            if (success) {
                state = state.copy(copied = row.id)
                delay(feedbackMs)
            } else message(R.string.copy_failed)
            state = state.copy(copied = null)
        }
    }

    private fun delete(rows: List<Entry>) {
        if (state.deleting || state.feed.refreshing || rows.isEmpty()) return
        pager.cancel()
        state = state.copy(deleting = true, selection = SelectionState(),
            overlays = overlays.copy(held = null, detail = null))
        foreground.launch {
            try {
                for (entry in rows) {
                    history.delete(entry)
                    ensureActive()
                    state = state.copy(home = state.home.remove(entry),
                        search = state.search.copy(results = state.search.results.remove(entry)))
                }
            } catch (e: Exception) {
                ensureActive()
                message(R.string.delete_failed)
            } finally {
                if (isActive) state = state.copy(deleting = false)
            }
        }
    }

    private fun update(row: Entry, tag: String, present: Boolean) {
        if (overlays.saving || state.deleting) return
        show(overlays.copy(saving = true, tagError = false))
        foreground.launch {
            try {
                val changed = history.setTag(row, tag, present)
                ensureActive()
                previews.tagsChanged(row, changed)
                pager.cancel()
                state = state.revalidate().copy(overlays = overlays.copy(
                    held = if (overlays.held == row) changed else overlays.held,
                    editor = if (overlays.editor == row) changed else overlays.editor,
                    detail = if (overlays.detail == row) changed else overlays.detail))
                refreshTags()
            } catch (e: Exception) {
                ensureActive()
                if (overlays.editor == row) show(overlays.copy(tagError = true)) else message(R.string.pin_failed)
            } finally {
                if (isActive) show(overlays.copy(saving = false))
            }
        }
    }

    private fun isCurrent(origin: HomeUiState) = canLaunch() &&
        state.feed.identity === origin.feed.identity && overlays == origin.overlays && state.selection == origin.selection

    private fun share(rows: List<Entry>) {
        if (sharing?.isActive == true) return
        val origin = state
        sharing = foreground.launch {
            try {
                val intent = history.share(rows)
                if (isCurrent(origin)) launches.emit(HomeEffect.Launch(intent))
            } catch (e: Exception) {
                ensureActive()
                if (isCurrent(origin)) message(R.string.share_failed)
            }
        }
    }

    private fun external(request: PendingAction) {
        val origin = state
        val row = request.row
        foreground.launch {
            try {
                if (request.action == ItemAction.Save) {
                    history.save(row)
                    if (isCurrent(origin)) message(if (row.image) R.string.saved_photo else R.string.saved_file)
                } else {
                    val text = history.fullText(row)
                    if (!isCurrent(origin)) return@launch
                    if (request.action == ItemAction.Open) launches.emit(HomeEffect.Launch(webIntent(text)))
                    else copyText(text)
                }
            } catch (e: Exception) {
                ensureActive()
                if (isCurrent(origin)) message(R.string.action_failed)
            }
        }
    }

    private suspend fun copyText(text: String) {
        history.copyPlain(text)
        message(R.string.clipboard_done)
    }

    private fun textAction(action: HomeAction.Text) {
        if (overlays.words == null || !canLaunch()) return
        foreground.launch {
            try {
                when (action.action) {
                    TextAction.Send -> send.open(SendPanel(text = action.text))
                    TextAction.Search -> launches.emit(HomeEffect.Launch(webIntent("https://www.google.com/search?q=" + Uri.encode(action.text))))
                    TextAction.Share -> launches.emit(HomeEffect.Launch(shareIntent(getApplication(), action.text)))
                    TextAction.Copy -> copyText(action.text)
                }
            } catch (e: Exception) {
                ensureActive()
                message(R.string.action_failed)
            }
        }
    }
}
