package app.uniclipboard.engine

import androidx.activity.compose.BackHandler
import androidx.compose.animation.*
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
import androidx.core.content.edit
import kotlinx.coroutines.*

internal class PickerContent(
    val text: String, val truncated: Boolean, val words: List<Token>, val characters: List<Token>,
    val failed: Boolean = false,
)

@Composable
internal fun rememberPickerContent(row: Entry?, previews: PreviewLookup,
                                   onAction: (HomeAction) -> Unit): PickerContent? {
    val source = row?.let { observePreview(previews, it, true, onAction) }
    // A new request must never render the previous selection while its text is pending.
    return if (source == null) null else key(row, source) {
        produceState<PickerContent?>(null) {
            value = try {
                val full = checkNotNull(source.value).text
                withContext(Dispatchers.Default) {
                    val text = pickerText(full)
                    PickerContent(text, text != full, wordTokens(text), characterTokens(text, true))
                }
            } catch (e: Exception) {
                ensureActive()
                PickerContent("", false, emptyList(), emptyList(), failed = true)
            }
        }.value
    }
}

@Composable
internal fun WordPicker(ready: PickerContent?, requested: Boolean, sending: Boolean, onAction: (HomeAction) -> Unit) {
    val offset = sharedAxisOffset()
    val close = { onAction(HomeAction.CloseWords) }
    if (requested && ready == null && !sending) {
        BackHandler(onBack = close)
        Surface(Modifier.fillMaxSize(), color = Color.Transparent) {
            // Surface propagates its minimum height. Keep the indicator at its own height.
            Box { LinearProgressIndicator(Modifier.statusBarsPadding().fillMaxWidth()) }
        }
    }
    AnimatedContent(ready, transitionSpec = {
        pageMotion(if (targetState == null) -offset else offset)
    }, label = "选择文本") { content ->
        if (content != null) PickerSurface(content, content === ready && !sending, close, onAction)
    }
}

@Composable
private fun PickerSurface(content: PickerContent, active: Boolean, close: () -> Unit, onAction: (HomeAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val context = LocalContext.current
    val c = MaterialTheme.colorScheme
    val prefs = remember { context.getSharedPreferences("home-layout", 0) }
    val hints = remember { !prefs.getBoolean("picker-learned", false) }
    val text = content.text
    var chars by remember { mutableStateOf(false) }
    val selection = remember { mutableStateOf(emptySet<Int>()) }
    var selected by selection
    var expanded by remember { mutableStateOf(false) }
    var join by remember { mutableStateOf(Join.Original) }
    LaunchedEffect(selected.isNotEmpty()) {
        if (hints && selected.isNotEmpty()) prefs.edit { putBoolean("picker-learned", true) }
    }
    val units = if (chars) content.characters else content.words
    val all = remember(units) { units.indices.filter { units[it].selectable }.toSet() }
    val runs = remember(units, selected) { selectionRuns(units, selected) }
    val preview = remember(runs, join, text) { selectionText(text, runs, join) }
    var output by remember(preview) { mutableStateOf(preview) }
    val charCount = remember(preview) {
        preview.codePoints().filter { !Character.isWhitespace(it) && !Character.isSpaceChar(it) }.count()
    }
    val summary = when {
        selected.isEmpty() -> res.getString(R.string.no_selection)
        chars -> res.getString(R.string.characters, charCount)
        else -> res.getString(R.string.words, selected.size, charCount)
    }
    fun perform(action: TextAction) {
        if (active && output.isNotEmpty()) onAction(HomeAction.Text(output, action))
    }
    BackHandler(active) { if (expanded) expanded = false else close() }
    Surface(Modifier.fillMaxSize().blockOnExit(active).semantics { paneTitle = res.getString(R.string.pick_text) }) {
        Box(Modifier.fillMaxSize().imePadding()) {
            Column(Modifier.fillMaxSize().statusBarsPadding().excludeWhenCovered(expanded)) {
                Row(Modifier.height(64.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Action("arrow-back", res.getString(R.string.back), action = close)
                    Text(res.getString(R.string.pick_text), Modifier.weight(1f).padding(start = 4.dp), style = MaterialTheme.typography.titleLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    TextButton({ selected = if (selected == all) emptySet() else all }, enabled = all.isNotEmpty()) {
                        Text(if (selected.isNotEmpty() && selected == all) res.getString(R.string.none) else res.getString(R.string.all))
                    }
                }
                Row(Modifier.padding(start = 16.dp, top = 4.dp, bottom = 12.dp).padding(end = 16.dp).widthIn(max = 320.dp).height(48.dp)
                    .clip(CircleShape).border(1.dp, c.outline, CircleShape)) {
                    for (charMode in listOf(false, true)) {
                        val chosen = charMode == chars
                        Row(Modifier.weight(1f).fillMaxHeight().background(if (chosen) c.primaryContainer else c.surface)
                            .semantics { this.selected = chosen }.clickable(enabled = !content.failed) {
                                if (!chosen) {
                                    val next = if (charMode) content.characters else content.words
                                    selected = remap(runs, next)
                                    chars = charMode
                                }
                            }, verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
                            if (chosen) Glyph("checkmark", 18, c.onPrimaryContainer)
                            Text(if (charMode) res.getString(R.string.char_mode) else res.getString(R.string.word_mode), color = if (chosen) c.onPrimaryContainer else c.onSurface,
                                style = MaterialTheme.typography.labelLarge)
                        }
                    }
                }
                if (hints && LocalWindowInfo.current.containerSize.height > with(LocalDensity.current) { 540.dp.toPx() }) {
                    Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(bottom = 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for (hint in listOf(res.getString(R.string.tap_word), res.getString(R.string.swipe_words), res.getString(R.string.hold_words))) {
                            Box(Modifier.heightIn(min = 28.dp).background(c.surfaceContainerLow, RoundedCornerShape(8.dp))
                                .padding(horizontal = 10.dp), Alignment.Center) {
                                Text(hint, style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                            }
                        }
                    }
                }
                if (content.truncated) Text(res.getString(R.string.truncated), Modifier.padding(horizontal = 20.dp),
                    style = MaterialTheme.typography.bodySmall)
                when {
                    content.failed -> Text(res.getString(R.string.details_failed))
                    all.isEmpty() -> Text(res.getString(R.string.nothing), Modifier.padding(16.dp))
                    else -> key(chars) { TokenFlow(units, chars, selection, runs) }
                }
            }
            if (expanded) Box(Modifier.matchParentSize().background(c.onSurface.copy(alpha = .32f))
                .clickable(interactionSource = null, indication = null, onClickLabel = res.getString(R.string.collapse_preview)) { expanded = false })
            SelectionTray(expanded, { expanded = it }, summary, { selected = emptySet() }, output, { output = it },
                selected.isNotEmpty(), runs.size > 1, join, { join = it }, { perform(TextAction.Send) },
                search = { perform(TextAction.Search) },
                share = { perform(TextAction.Share) },
                copy = { perform(TextAction.Copy) })
        }
    }
}

@Composable
private fun BoxScope.SelectionTray(expanded: Boolean, expand: (Boolean) -> Unit, summary: String,
                                    clear: () -> Unit, output: String, edit: (String) -> Unit, hasSelection: Boolean,
                                    showJoin: Boolean, join: Join, choose: (Join) -> Unit, send: () -> Unit,
                                    search: () -> Unit, share: () -> Unit, copy: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val height = with(LocalDensity.current) { LocalWindowInfo.current.containerSize.height.toDp() }
    val short = height < 450.dp
    val editing = short && WindowInsets.ime.getBottom(LocalDensity.current) > 0
    val tray = if (expanded && short) Modifier.fillMaxSize() else if (expanded) Modifier.height(minOf(478.dp, height * .62f)) else Modifier
    Surface(Modifier.align(Alignment.BottomCenter).fillMaxWidth(), shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp),
        shadowElevation = 6.dp, color = c.surfaceContainerHigh) {
        Column(Modifier.navigationBarsPadding().animateContentSize(motion.defaultSpatialSpec()).then(tray)
            .padding(horizontal = 16.dp).padding(vertical = if (short) 2.dp else 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (!short) Box(Modifier.align(Alignment.CenterHorizontally).size(32.dp, 4.dp).background(c.outline.copy(.5f), CircleShape))
            if (expanded) {
                if (!editing) Row(Modifier.fillMaxWidth().height(48.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(res.getString(R.string.edit_preview), Modifier.weight(1f), style = MaterialTheme.typography.titleLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Action("chevron-down", res.getString(R.string.collapse_preview)) { expand(false) }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (!short) Text(res.getString(R.string.editable), color = c.primary, style = MaterialTheme.typography.labelMedium)
                    BasicTextField(output, edit, Modifier.fillMaxSize().semantics { contentDescription = res.getString(R.string.edit_preview) }
                        .background(c.surface, RoundedCornerShape(12.dp)).border(2.dp, c.primary, RoundedCornerShape(12.dp))
                        .padding(horizontal = 16.dp, vertical = 14.dp), cursorBrush = SolidColor(c.primary),
                        textStyle = TextStyle(color = c.onSurface, fontSize = scaled(17f), lineHeight = 26.sp))
                }
                if (showJoin && !editing) Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(res.getString(R.string.join_mode), style = MaterialTheme.typography.bodySmall)
                    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Join.entries.forEach { mode ->
                            FilterChip(join == mode, { choose(mode) }, { Text(res.getString(mode.title)) }, Modifier.height(32.dp),
                                colors = FilterChipDefaults.filterChipColors(selectedContainerColor = c.primaryContainer,
                                    selectedLabelColor = c.onPrimaryContainer))
                        }
                    }
                }
            } else {
                if (!short) Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(summary, Modifier.weight(1f).semantics { liveRegion = LiveRegionMode.Polite },
                        style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (hasSelection) TextButton(clear) { Text(res.getString(R.string.clear)) }
                }
                if (!short || hasSelection) Row(Modifier.fillMaxWidth().heightIn(min = if (short) 36.dp else 52.dp).clip(RoundedCornerShape(14.dp))
                    .background(c.surface).clickable(enabled = hasSelection, onClickLabel = res.getString(R.string.expand_preview)) { expand(true) }
                    .padding(horizontal = 14.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(if (hasSelection) output else res.getString(R.string.pick_hint), Modifier.weight(1f),
                        color = if (hasSelection) c.onSurface else c.onSurfaceVariant, fontSize = scaled(15f),
                        lineHeight = 22.sp, maxLines = if (short) 1 else 2, overflow = TextOverflow.Ellipsis)
                    if (hasSelection) Glyph("chevron-up", 18)
                }
            }
            val enabled = hasSelection && output.isNotEmpty()
            if (!editing) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((icon, label, press) in listOf(Triple("globe-outline", res.getString(R.string.web), search),
                    Triple("share-social-outline", res.getString(R.string.share), share), Triple("paper-plane-outline", res.getString(R.string.send_to), send))) {
                    FilledTonalIconButton(press, Modifier.size(48.dp).semantics { contentDescription = label },
                        enabled = enabled, colors = IconButtonDefaults.filledTonalIconButtonColors(containerColor = c.surfaceContainerHighest)) {
                        Glyph(icon, 22)
                    }
                }
                Button(copy, Modifier.weight(1f).height(48.dp).semantics { contentDescription = res.getString(R.string.copy) }, enabled = enabled, contentPadding = PaddingValues(0.dp)) {
                    Glyph("copy-outline", 20)
                    if (LocalDensity.current.fontScale <= 1.15f) {
                        Text("  " + res.getString(R.string.copy), fontSize = 15.sp,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
    }
}
