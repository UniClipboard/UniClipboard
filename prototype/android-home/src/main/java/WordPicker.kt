package app.uniclipboard.engine

import android.net.Uri
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.*
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import kotlinx.coroutines.*

@Composable
internal fun WordPicker(history: History, row: Entry, active: Boolean, close: () -> Unit, unavailable: () -> Unit) {
    val context = LocalContext.current
    val c = MaterialTheme.colorScheme
    val prefs = remember { context.getSharedPreferences("home-layout", 0) }
    val hints = remember { !prefs.getBoolean("picker-learned", false) }
    val scope = rememberCoroutineScope()
    var text by remember { mutableStateOf("") }
    var truncated by remember { mutableStateOf(false) }
    var tokens by remember { mutableStateOf<List<Token>?>(null) }
    var chars by remember { mutableStateOf(false) }
    val selection = remember { mutableStateOf(emptySet<Int>()) }
    var selected by selection
    var expanded by remember { mutableStateOf(false) }
    var join by remember { mutableStateOf(Join.Original) }
    var words by remember { mutableStateOf(emptyList<Token>()) }
    var failed by remember { mutableStateOf(false) }
    LaunchedEffect(row.id) {
        try {
            val source = history.fullText(row)
            text = pickerText(source)
            truncated = text != source
            words = withContext(Dispatchers.Default) { wordTokens(text) }
            tokens = words
        } catch (e: Exception) {
            ensureActive()
            failed = true
        }
    }
    LaunchedEffect(selected.isNotEmpty()) {
        if (hints && selected.isNotEmpty()) prefs.edit().putBoolean("picker-learned", true).apply()
    }
    val units = tokens.orEmpty()
    val all = remember(units) { units.indices.filter { units[it].selectable }.toSet() }
    val runs = remember(units, selected) { selectionRuns(units, selected) }
    val preview = remember(runs, join, text) { selectionText(text, runs, join) }
    var output by remember(preview) { mutableStateOf(preview) }
    val charCount = remember(preview) {
        preview.codePoints().filter { !Character.isWhitespace(it) && !Character.isSpaceChar(it) }.count()
    }
    val summary = when {
        selected.isEmpty() -> "未选择"
        chars -> "已选 $charCount 字"
        else -> "已选 ${selected.size} 个词 · $charCount 字"
    }
    fun perform(action: suspend () -> Unit) {
        if (!active || output.isEmpty()) return
        scope.launch {
            try { action() } catch (e: Exception) {
                ensureActive()
                if (history.active) Toast.makeText(context, "操作失败，请重试", Toast.LENGTH_SHORT).show()
            }
        }
    }
    BackHandler(active) { if (expanded) expanded = false else close() }
    Surface(Modifier.fillMaxSize().blockOnExit(active).semantics { paneTitle = "选择文本" }) {
        Box(Modifier.fillMaxSize().imePadding()) {
            Column(Modifier.fillMaxSize().statusBarsPadding().then(if (expanded) Modifier.clearAndSetSemantics {} else Modifier)) {
                Row(Modifier.height(64.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Action("arrow-back", "返回", close)
                    Text("选择文本", Modifier.weight(1f).padding(start = 4.dp), style = MaterialTheme.typography.titleLarge)
                    TextButton({ selected = if (selected == all) emptySet() else all }, enabled = all.isNotEmpty()) {
                        Text(if (selected.isNotEmpty() && selected == all) "取消全选" else "全选")
                    }
                }
                Row(Modifier.padding(start = 16.dp, top = 4.dp, bottom = 12.dp).width(200.dp).height(42.dp)
                    .clip(CircleShape).border(1.dp, c.outline, CircleShape)) {
                    for (charMode in listOf(false, true)) {
                        val chosen = charMode == chars
                        Row(Modifier.weight(1f).fillMaxHeight().background(if (chosen) c.primaryContainer else c.surface)
                            .semantics { this.selected = chosen }.clickable(enabled = tokens != null) {
                                if (!chosen) {
                                    val next = if (charMode) characterTokens(text, true) else words
                                    selected = remap(runs, next)
                                    tokens = next
                                    chars = charMode
                                }
                            }, verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
                            if (chosen) Glyph("checkmark", 18, c.onPrimaryContainer)
                            Text(if (charMode) "逐字" else "分词", color = if (chosen) c.onPrimaryContainer else c.onSurface,
                                style = MaterialTheme.typography.labelLarge)
                        }
                    }
                }
                if (hints) FlowRow(Modifier.padding(horizontal = 16.dp).padding(bottom = 16.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (hint in listOf("点按：选词", "横滑：连续涂选", "长按拖动：选范围")) {
                        Box(Modifier.height(28.dp).background(c.surfaceContainerLow, RoundedCornerShape(8.dp))
                            .padding(horizontal = 10.dp), Alignment.Center) {
                            Text(hint, style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                        }
                    }
                }
                if (truncated) Text("文本过长，仅显示前 5000 字", Modifier.padding(horizontal = 20.dp),
                    style = MaterialTheme.typography.bodySmall)
                when {
                    failed -> Text("无法读取详情")
                    tokens == null -> LinearProgressIndicator(Modifier.fillMaxWidth())
                    all.isEmpty() -> Text("没有可选择的文本", Modifier.padding(16.dp))
                    else -> key(chars) { TokenFlow(units, chars, selection, runs) }
                }
            }
            if (expanded) Box(Modifier.matchParentSize().background(c.onSurface.copy(alpha = .32f))
                .clickable(interactionSource = null, indication = null, onClickLabel = "收起预览") { expanded = false })
            SelectionTray(expanded, { expanded = it }, summary, { selected = emptySet() }, output, { output = it },
                selected.isNotEmpty(), runs.size > 1, join, { join = it }, unavailable,
                search = { perform { context.startActivity(webIntent("https://www.google.com/search?q=" + Uri.encode(output))) } },
                share = { perform { context.startActivity(shareIntent(context, output)) } },
                copy = { perform {
                    history.copyPlain(output)
                    Toast.makeText(context, "已复制到剪贴板", Toast.LENGTH_SHORT).show()
                } })
        }
    }
}

@Composable
private fun BoxScope.SelectionTray(expanded: Boolean, expand: (Boolean) -> Unit, summary: String,
                                    clear: () -> Unit, output: String, edit: (String) -> Unit, hasSelection: Boolean,
                                    showJoin: Boolean, join: Join, choose: (Join) -> Unit, send: () -> Unit,
                                    search: () -> Unit, share: () -> Unit, copy: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val height = with(LocalDensity.current) { LocalWindowInfo.current.containerSize.height.toDp() }
    val tray = if (expanded) Modifier.height(minOf(478.dp, height * .62f)) else Modifier
    Surface(Modifier.align(Alignment.BottomCenter).fillMaxWidth(), shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp),
        shadowElevation = 6.dp, color = c.surfaceContainerHigh) {
        Column(Modifier.navigationBarsPadding().animateContentSize(motion.defaultSpatialSpec()).then(tray)
            .padding(horizontal = 16.dp).padding(top = 10.dp, bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.align(Alignment.CenterHorizontally).size(32.dp, 4.dp).background(c.outline.copy(.5f), CircleShape))
            if (expanded) {
                Row(Modifier.fillMaxWidth().height(40.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("复制前预览", Modifier.weight(1f), style = MaterialTheme.typography.titleLarge)
                    Action("chevron-down", "收起预览") { expand(false) }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("可直接编辑", color = c.primary, style = MaterialTheme.typography.labelMedium)
                    BasicTextField(output, edit, Modifier.fillMaxSize().semantics { contentDescription = "复制前预览" }
                        .background(c.surface, RoundedCornerShape(12.dp)).border(2.dp, c.primary, RoundedCornerShape(12.dp))
                        .padding(horizontal = 16.dp, vertical = 14.dp), cursorBrush = SolidColor(c.primary),
                        textStyle = TextStyle(color = c.onSurface, fontSize = scaled(17f), lineHeight = 26.sp))
                }
                if (showJoin) Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("不连续选择时的拼接方式", style = MaterialTheme.typography.bodySmall)
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Join.entries.forEach { mode ->
                            FilterChip(join == mode, { choose(mode) }, { Text(mode.title) }, Modifier.height(32.dp),
                                colors = FilterChipDefaults.filterChipColors(selectedContainerColor = c.primaryContainer,
                                    selectedLabelColor = c.onPrimaryContainer))
                        }
                    }
                }
            } else {
                Row(Modifier.height(32.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(summary, Modifier.weight(1f).semantics { liveRegion = LiveRegionMode.Polite },
                        style = MaterialTheme.typography.labelLarge, maxLines = 1)
                    if (hasSelection) TextButton(clear) { Text("清除") }
                }
                Row(Modifier.fillMaxWidth().heightIn(min = 52.dp).clip(RoundedCornerShape(14.dp))
                    .background(c.surface).clickable(enabled = hasSelection, onClickLabel = "展开预览") { expand(true) }
                    .padding(horizontal = 14.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(if (hasSelection) output else "点按或滑动选择文字", Modifier.weight(1f),
                        color = if (hasSelection) c.onSurface else c.onSurfaceVariant, fontSize = scaled(15f),
                        lineHeight = 22.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    if (hasSelection) Glyph("chevron-up", 18)
                }
            }
            val enabled = hasSelection && output.isNotEmpty()
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((icon, label, press) in listOf(Triple("globe-outline", "网页搜索", search),
                    Triple("share-social-outline", "分享", share), Triple("paper-plane-outline", "发送到", send))) {
                    FilledTonalIconButton(press, Modifier.size(48.dp).semantics { contentDescription = label },
                        enabled = enabled, colors = IconButtonDefaults.filledTonalIconButtonColors(containerColor = c.surfaceContainerHighest)) {
                        Glyph(icon, 22)
                    }
                }
                Button(copy, Modifier.weight(1f).height(48.dp), enabled = enabled, contentPadding = PaddingValues(0.dp)) {
                    Glyph("copy-outline", 20)
                    Text("  复制", fontSize = 15.sp)
                }
            }
        }
    }
}
