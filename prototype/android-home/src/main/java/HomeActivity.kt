package app.uniclipboard.engine

import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.text.TextStyle
import kotlinx.coroutines.*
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
    var detail by remember { mutableStateOf<Entry?>(null) }
    var held by remember { mutableStateOf<Entry?>(null) }
    var add by remember { mutableStateOf(false) }
    var minimized by remember { mutableStateOf(false) }
    var revision by remember { mutableIntStateOf(0) }
    var ready by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    var seeding by remember { mutableStateOf(false) }
    var copied by remember { mutableStateOf<String?>(null) }
    var tags by remember { mutableStateOf(emptyList<String>()) }
    val scope = rememberCoroutineScope()
    fun hint(message: String) = Toast.makeText(context, message, Toast.LENGTH_SHORT).show()
    val unavailable = { hint("此功能不在首页原型范围内") }
    val copy: (Entry) -> Unit = { row ->
        scope.launch {
            if (runCatching { history.copy(row) }.getOrDefault(false)) {
                held = null
                copied = row.id
            } else hint("复制失败，请重试")
        }
    }
    LaunchedEffect(copied) {
        if (copied != null) {
            delay(1350)
            copied = null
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
    LaunchedEffect(searching, ready) {
        if (searching && ready) tags = runCatching { history.tags() }.getOrDefault(emptyList())
    }
    fun exitSearch() {
        filters = Filters()
        searching = false
        minimized = false
    }
    BackHandler(searching) { exitSearch() }
    BackHandler(add) { add = false }
    BackHandler(held != null) { held = null }
    BackHandler(detail != null) { detail = null }
    Surface(Modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize()) {
            Column(Modifier.fillMaxSize().statusBarsPadding().imePadding()) {
                if (searching) SearchBar(filters, { filters = it }, ::exitSearch)
                else Header(layout, { searching = true }, {
                    layout = it
                    prefs.edit().putString("layout", it.name).apply()
                })
                when {
                    failed -> Button(onClick = { revision++ }) { Text("引擎未就绪，重试") }
                    !ready || seeding -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
                    searching && filters == Filters() -> SearchShortcuts(tags) { filters = it }
                    else -> key(filters, layout, session, revision) {
                        HistoryCollection(history, filters, tags, { filters = it }, layout, copied,
                            { minimized = it }, copy, { detail = it }, { held = it }) {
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
            if (!searching) Navigation(minimized, add, { add = it }, { minimized = false }, unavailable)
            held?.let { row -> ContextOverlay(history, row, { held = null }, { held = null; detail = row },
                { copy(row) }, unavailable) }
            detail?.let { row ->
                Detail(history, row, copied == row.id, { detail = null }, { copy(row) }, unavailable)
            }
        }
    }
}

@Composable
private fun HistoryCollection(history: History, filters: Filters, tags: List<String>, change: (Filters) -> Unit,
                              layout: Layout, copied: String?, collapse: (Boolean) -> Unit, copy: (Entry) -> Unit,
                              open: (Entry) -> Unit, hold: (Entry) -> Unit, populate: () -> Unit) {
    var rows by remember { mutableStateOf(emptyList<Entry>()) }
    var cursor by remember { mutableStateOf<String?>("") }
    var failed by remember { mutableStateOf(false) }
    var count by remember { mutableIntStateOf(0) }
    val search = filters != Filters()
    val state = rememberLazyGridState()
    val grid = layout == Layout.Grid
    LaunchedEffect(state) {
        collapse(false)
        snapshotFlow { state.firstVisibleItemIndex to state.firstVisibleItemScrollOffset }
            .collect { (index, offset) ->
                if (index == 0 && offset < 8) collapse(false)
                else if (state.isScrollInProgress) collapse(state.lastScrolledForward)
            }
    }
    if (search) FilterRow(filters, tags, change, count)
    val bottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    LazyVerticalGrid(GridCells.Fixed(if (grid) 2 else 1), state = state,
        modifier = Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(if (grid) 12.dp else 2.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        contentPadding = PaddingValues(start = 16.dp, end = 16.dp,
            top = if (search) 7.dp else if (grid) 14.dp else 6.dp, bottom = bottom + if (search) 16.dp else 96.dp)) {
        if (!grid && rows.isNotEmpty()) item {
            val date = Instant.ofEpochMilli(rows.first().time).atZone(ZoneId.systemDefault()).toLocalDate()
            Text(if (date == LocalDate.now()) "今天" else "${date.monthValue}月${date.dayOfMonth}日",
                Modifier.padding(horizontal = 4.dp, vertical = 8.dp), style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.primary)
        }
        items(rows, key = { it.id }) { entry ->
            HistoryCard(history, entry, entry == rows.first(), layout, copied == entry.id,
                { open(entry) }, { copy(entry) }, { hold(entry) })
        }
        item(span = { GridItemSpan(maxLineSpan) }) {
            val next = cursor
            when {
                failed -> TextButton(onClick = { failed = false }) { Text("读取失败，重新加载") }
                next != null -> {
                    LaunchedEffect(next) {
                        if (filters.term.isNotEmpty() && next.isEmpty()) delay(180)
                        try {
                            val page = history.page(filters, next)
                            if (search && next.isEmpty()) count = if (page.next.isBlank()) page.rows.size else history.count(filters)
                            rows = rows + page.rows
                            cursor = page.next.takeIf { it.isNotBlank() && it != next }
                        } catch (e: Exception) {
                            ensureActive()
                            failed = true
                        }
                    }
                }
                rows.isEmpty() -> EmptyState(search, populate)
            }
        }
    }
}
