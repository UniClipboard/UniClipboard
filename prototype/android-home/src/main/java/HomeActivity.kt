package app.uniclipboard.engine

import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.updateTransition
import androidx.compose.ui.semantics.*
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.text.TextStyle
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

class HomeActivity : ComponentActivity() {
    private val history by lazy { History(applicationContext) }
    private val lifetime = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var session by mutableIntStateOf(0)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            val dark = isSystemInDarkTheme()
            val colors = when {
                Build.VERSION.SDK_INT >= 31 && dark -> dynamicDarkColorScheme(this)
                Build.VERSION.SDK_INT >= 31 -> dynamicLightColorScheme(this)
                dark -> darkColorScheme()
                else -> lightColorScheme()
            }
            MaterialTheme(colorScheme = colors) {
                ProvideTextStyle(TextStyle(fontSize = 16.sp, letterSpacing = 0.sp)) {
                    ProvideIcons { Home(history, session) }
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        history.active = true
        session++
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        history.focused = hasFocus
    }

    override fun onStop() {
        history.active = false
        lifetime.launch { runCatching { history.foreground(false) } }
        super.onStop()
    }

    override fun onDestroy() {
        lifetime.launch {
            try { history.close() } finally { lifetime.cancel() }
        }
        super.onDestroy()
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun Home(history: History, session: Int) {
    val context = LocalContext.current
    val prefs = remember { context.getSharedPreferences("home-layout", 0) }
    var layout by remember { mutableStateOf(Layout.valueOf(prefs.getString("layout", "Grid")!!)) }
    var searching by rememberSaveable { mutableStateOf(false) }
    var filters by remember { mutableStateOf(Filters()) }
    val focus = LocalFocusManager.current
    val feedbackMs = LocalAccessibilityManager.current?.calculateRecommendedTimeoutMillis(1200L, containsText = true) ?: 1200L
    var revision by remember { mutableIntStateOf(0) }
    var metadata by remember { mutableIntStateOf(0) }
    val home = remember(session, revision, metadata) { Feed() }
    val feed = if (searching) remember(filters, session, metadata) { Feed() } else home
    var selection by remember(feed) { mutableStateOf<Set<String>?>(null) }
    var words by remember { mutableStateOf<Entry?>(null) }
    var editor by remember(session) { mutableStateOf<Entry?>(null) }
    var saving by remember(session) { mutableStateOf(false) }
    var tagError by remember(session) { mutableStateOf(false) }
    var detail by remember { mutableStateOf<Entry?>(null) }
    var held by remember { mutableStateOf<Entry?>(null) }
    var add by remember { mutableStateOf(false) }
    var minimized by remember { mutableStateOf(false) }
    var ready by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    var seeding by remember { mutableStateOf(false) }
    var copied by remember(feed) { mutableStateOf<Entry?>(null) }
    var copyJob by remember(feed) { mutableStateOf<Job?>(null) }
    val currentFeed by rememberUpdatedState(feed)
    val currentSession by rememberUpdatedState(session)
    var tags by remember { mutableStateOf(emptyList<String>()) }
    val scope = rememberCoroutineScope()
    fun hint(message: String) = Toast.makeText(context, message, Toast.LENGTH_SHORT).show()
    val unavailable = { hint("此功能不在首页原型范围内") }
    val copy: (Entry) -> Unit = { row ->
        held = null
        copyJob?.cancel()
        copyJob = scope.launch {
            val success = runCatching { history.copy(row) }.getOrDefault(false)
            ensureActive()
            if (!history.active || currentFeed !== feed || currentSession != session) return@launch
            if (success) {
                copied = row
                delay(feedbackMs)
                copied = null
            } else {
                copied = null
                hint("复制失败，请重试")
            }
        }
    }
    DisposableEffect(feed) { onDispose { copyJob?.cancel() } }
    var deleting by remember(session) { mutableStateOf(false) }
    fun delete(entries: List<Entry>) {
        if (deleting || feed.refreshing) return
        deleting = true
        held = null
        selection = null
        scope.launch {
            try {
                for (entry in entries) {
                    history.delete(entry)
                    if (currentSession != session) return@launch
                    home.remove(entry)
                    if (feed !== home) feed.remove(entry)
                }
            } catch (e: Exception) {
                ensureActive()
                if (history.active && currentSession == session) hint("删除失败，请重试")
            } finally {
                deleting = false
            }
        }
    }
    // The SDK returns the new revision. Keep the editor open for consecutive changes,
    // and invalidate both result sets so a changed tag cannot leave a stale search hit.
    fun update(row: Entry, tag: String, present: Boolean) {
        if (saving || deleting) return
        saving = true
        tagError = false
        scope.launch {
            try {
                val changed = history.setTag(row, tag, present)
                if (currentSession != session || !history.active) return@launch
                if (editor?.id == row.id) editor = changed
                if (detail?.id == row.id) detail = changed
                metadata++
            } catch (e: Exception) {
                ensureActive()
                if (currentSession == session && history.active) {
                    if (editor?.id == row.id) tagError = true else hint("置顶操作失败，请重试")
                }
            } finally {
                saving = false
            }
        }
    }
    val layer = updateTransition(held, label = "预览")
    var pending by remember(session) { mutableStateOf<Pair<Entry, ItemAction>?>(null) }
    var sharing by remember(session) { mutableStateOf(false) }
    fun share(rows: List<Entry>) {
        if (sharing) return
        sharing = true
        val source = detail
        val selected = selection
        scope.launch {
            try {
                val intent = history.share(rows)
                if (history.focused && history.active && currentFeed === feed &&
                    source == detail && selected == selection && words == null && editor == null && held == null) {
                    context.startActivity(intent)
                }
            } catch (e: Exception) {
                ensureActive()
                if (history.active && currentFeed === feed) hint("无法分享所选记录")
            } finally {
                sharing = false
            }
        }
    }
    fun request(row: Entry, action: ItemAction) {
        held = null
        pending = row to action
    }
    val window = LocalWindowInfo.current
    LaunchedEffect(pending, layer.currentState, held, session) {
        if (held != null) { pending = null; return@LaunchedEffect }
        if (layer.currentState != null || !history.active) return@LaunchedEffect
        val (row, action) = pending ?: return@LaunchedEffect
        val source = detail
        val selected = selection
        try {
            // A focusable DropdownMenu still owns the window during its exit animation.
            // Wait for actual focus before using the clipboard or presenting another sheet.
            val focused = withTimeoutOrNull(2000L) { snapshotFlow { window.isWindowFocused }.first { it } }
            if (focused != true || !history.active || !history.focused || currentFeed !== feed ||
                detail != source || selection != selected) return@LaunchedEffect
            when (action) {
                ItemAction.Copy -> copy(row)
                ItemAction.Send -> unavailable()
                ItemAction.Pin -> update(row, "pinned", !row.pinned)
                ItemAction.Tags -> { tagError = false; editor = row }
                ItemAction.Words -> words = row
                ItemAction.Select -> { detail = null; selection = setOf(row.id) }
                ItemAction.Delete -> { detail = null; delete(listOf(row)) }
                ItemAction.Share -> share(listOf(row))
                ItemAction.Open, ItemAction.Plain, ItemAction.Save -> {
                    val text = if (action == ItemAction.Save) "" else history.fullText(row)
                    if (source != detail || !history.active || currentFeed !== feed) return@LaunchedEffect
                    when (action) {
                        ItemAction.Save -> {
                            history.save(row)
                            if (history.active && source == detail) hint("已保存到相册")
                        }
                        ItemAction.Open -> if (history.focused) context.startActivity(webIntent(text))
                        else -> {
                            history.copyPlain(text)
                            if (history.active && source == detail) hint("已复制到剪贴板")
                        }
                    }
                }
            }
        } catch (e: Exception) {
            ensureActive()
            if (history.active && currentFeed === feed) hint("操作失败，请重试")
        } finally {
            if (pending == (row to action)) pending = null
        }
    }
    LaunchedEffect(session, revision) {
        if (session == 0) return@LaunchedEffect
        ready = false
        failed = false
        try {
            history.open()
            history.foreground(true)
            ready = true
        } catch (e: Exception) {
            ensureActive()
            failed = true
        }
    }
    LaunchedEffect(searching, ready, metadata) {
        if (searching && ready) tags = runCatching { history.tags() }.getOrDefault(emptyList())
    }
    fun exitSearch() {
        filters = Filters()
        searching = false
        minimized = false
    }
    BackHandler(searching) { exitSearch() }
    BackHandler(selection != null) { selection = null }
    BackHandler(add) { add = false }
    BackHandler(held != null) { held = null }

    Surface(Modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize()) {
            val selected = selection
            val selectedRows = if (selected == null) emptyList() else feed.rows.filter { it.id in selected }
            val covered = held != null || detail != null || add || words != null || editor != null
            Column(Modifier.fillMaxSize().statusBarsPadding().imePadding()
                .then(if (covered) Modifier.clearAndSetSemantics {} else Modifier)) {
                if (selected != null) SelectionHeader(selectedRows, feed.rows, { selection = it }, ::request)
                else if (searching) SearchBar(filters, { filters = it }, ::exitSearch)
                else Header(layout, { searching = true }, {
                    if (layout != it) {
                        feed.scroll.requestScrollToItem(0)
                        minimized = false
                    }
                    layout = it
                    prefs.edit().putString("layout", it.name).apply()
                })
                when {
                    failed -> Button(onClick = { revision++ }) { Text("引擎未就绪，重试") }
                    !ready || seeding -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
                    searching && filters == Filters() -> SearchShortcuts(tags) { filters = it }
                    else -> key(feed, revision) {
                        HistoryCollection(history, feed, filters, tags, { filters = it }, layout, copied?.id,
                            selected, deleting, { minimized = it }, copy, { row ->
                                if (selected == null) {
                                    focus.clearFocus()
                                    detail = row
                                } else selection = if (row.id in selected) selected - row.id else selected + row.id
                            }, { focus.clearFocus(); held = it }, { delete(listOf(it)) }) {
                            seeding = true
                            scope.launch {
                                try { history.populate() }
                                catch (e: Exception) { ensureActive(); hint("样本生成失败，请使用空白测试环境") }
                                finally { seeding = false; revision++ }
                            }
                        }
                    }
                }
            }
            if (selected != null) SelectionBar(selectedRows, { copy(it); selection = null },
                { delete(selectedRows) }, { share(selectedRows) })
            else if (!searching) Navigation(minimized, add, { minimized = false; add = it },
                { minimized = false }, unavailable)

            layer.AnimatedContent(transitionSpec = {
                (fadeIn(motion.fastEffectsSpec()) togetherWith fadeOut(motion.fastEffectsSpec())).using(null)
            }) { row ->
                if (row != null) ContextOverlay(history, row, held == row, { held = null },
                    { held = null; detail = row },
                    { copy(row) }, { request(row, it) }, unavailable)
            }
            AnimatedContent(detail, contentKey = { it?.id }, transitionSpec = {
                ((fadeIn(motion.defaultEffectsSpec()) + slideInHorizontally(motion.defaultSpatialSpec()) { it / 10 })
                    togetherWith (fadeOut(motion.fastEffectsSpec()) +
                        slideOutHorizontally(motion.fastSpatialSpec()) { it / 10 })).using(null)
            }, label = "详情") { row ->
                if (row != null) Detail(history, row, copied == row, detail == row && words == null && editor == null,
                    { detail = null }, { copy(row) }, { request(row, it) }, unavailable)
            }
            editor?.let { row ->
                TagEditor(row, saving, tagError, { editor = null }) { tag, present -> update(row, tag, present) }
            }
            AnimatedContent(words, transitionSpec = {
                ((slideInHorizontally(motion.defaultSpatialSpec()) { it / 5 } + fadeIn(motion.defaultEffectsSpec()))
                    togetherWith fadeOut(motion.fastEffectsSpec())).using(null)
            }, label = "选择文本") { row ->
                if (row != null) WordPicker(history, row, words == row, { words = null }, unavailable)
            }
        }
    }
}

private class Feed {
    var rows by mutableStateOf(emptyList<Entry>())
    var cursor by mutableStateOf<String?>("")
    var count by mutableIntStateOf(0)
    val scroll = LazyGridState()
    var refreshing by mutableStateOf(false)

    fun remove(entry: Entry) {
        if (rows.any { it.id == entry.id }) {
            rows = rows.filterNot { it.id == entry.id }
            if (count > 0) count--
        }
    }
}

@Composable
private fun HistoryCollection(history: History, feed: Feed, filters: Filters, tags: List<String>, change: (Filters) -> Unit,
                              layout: Layout, copied: String?, selected: Set<String>?, deleting: Boolean,
                              collapse: (Boolean) -> Unit, copy: (Entry) -> Unit,
                              open: (Entry) -> Unit, hold: (Entry) -> Unit, delete: (Entry) -> Unit, populate: () -> Unit) {
    var failed by remember { mutableStateOf(false) }
    val rows = feed.rows
    val search = filters != Filters()
    val grid = layout == Layout.Grid
    if (search && selected == null) FilterRow(filters, tags, change, feed.count.takeUnless { feed.cursor == "" && !failed })
    val bottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    if (feed.refreshing) {
        LaunchedEffect(feed) {
            try {
                val page = history.page(filters, "")
                if (search) feed.count = if (page.next.isBlank()) page.rows.size else history.count(filters)
                feed.rows = page.rows
                feed.cursor = page.next.takeIf(String::isNotBlank)
                feed.scroll.requestScrollToItem(0)
                failed = false
            } catch (e: Exception) {
                ensureActive()
                failed = true
            } finally {
                feed.refreshing = false
            }
        }
    }
    PullToRefreshBox(isRefreshing = feed.refreshing, onRefresh = {
        if (!deleting && selected == null && rows.isNotEmpty()) feed.refreshing = true
    }) {
        LazyVerticalGrid(GridCells.Fixed(if (grid) 2 else 1), state = feed.scroll,
            modifier = Modifier.fillMaxSize().barOnScroll(feed.scroll, collapse), verticalArrangement = Arrangement.spacedBy(if (grid) 12.dp else 2.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp,
                top = if (search) 7.dp else if (grid) 14.dp else 6.dp, bottom = bottom + if (search && selected == null) 16.dp else 96.dp)) {
            if (!grid && rows.isNotEmpty()) item {
                val date = Instant.ofEpochMilli(rows.first().time).atZone(ZoneId.systemDefault()).toLocalDate()
                Text(if (date == LocalDate.now()) "今天" else "${date.monthValue}月${date.dayOfMonth}日",
                    Modifier.padding(horizontal = 4.dp, vertical = 8.dp), style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.primary)
            }
            items(rows, key = { it.id }) { entry ->
                HistoryCard(history, entry, entry == rows.first(), layout, copied == entry.id,
                    selected?.contains(entry.id), { delete(entry) }, { open(entry) }, { copy(entry) }, { hold(entry) })
            }
            item(span = { GridItemSpan(maxLineSpan) }) {
                val next = feed.cursor
                when {
                    feed.refreshing -> Unit
                    failed -> TextButton(onClick = { failed = false; if (next == null) feed.refreshing = true }) { Text("读取失败，重新加载") }
                    next != null -> {
                        LaunchedEffect(next) {
                            if (filters.term.isNotEmpty() && next.isEmpty()) delay(180)
                            try {
                                val page = history.page(filters, next)
                                if (search && next.isEmpty()) feed.count = if (page.next.isBlank()) page.rows.size else history.count(filters)
                                feed.rows = mergePage(feed.rows, page.rows)
                                feed.cursor = page.next.takeIf { it.isNotBlank() && it != next }
                            } catch (e: Exception) {
                                ensureActive()
                                failed = true
                            }
                        }
                    }
                    rows.isEmpty() -> EmptyState(filters, change, populate)
                }
            }
        }
    }
}
