package app.uniclipboard.engine

import androidx.activity.compose.BackHandler
import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.*
import kotlinx.coroutines.delay
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.ui.unit.*

@Composable
private fun content(history: History, entry: Entry): Preview {
    var value by remember(entry.id) { mutableStateOf(Preview()) }
    LaunchedEffect(entry.id) {
        value = runCatching {
            if (entry.image) history.preview(entry) else Preview(history.fullText(entry))
        }.getOrDefault(Preview("无法读取详情"))
    }
    return value
}

private fun Preview.summary() = "${text.codePointCount(0, text.length)} 字符    ${text.lines().size} 行"

@Composable
internal fun Detail(history: History, entry: Entry, copied: Boolean, active: Boolean,
                    close: () -> Unit, copy: () -> Unit, run: (ItemAction) -> Unit,
                    unavailable: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val preview = content(history, entry)
    val domain = preview.domain()
    val label = entry.label(preview)
    val bitmap = preview.bitmap
    var progress by remember { mutableFloatStateOf(0f) }
    var edge by remember { mutableFloatStateOf(1f) }
    val back by animateFloatAsState(progress, if (progress == 0f) motion.fastSpatialSpec() else snap(),
        label = "返回手势")
    PredictiveBackHandler(enabled = active) { events ->
        try {
            events.collect {
                edge = if (it.swipeEdge == 0) 1f else -1f
                progress = it.progress
            }
            close()
        } finally {
            progress = 0f
        }
    }
    Surface(Modifier.fillMaxSize().blockOnExit(active).graphicsLayer {
        scaleX = 1f - .08f * back
        scaleY = scaleX
        translationX = edge * back * 12.dp.toPx()
        shape = RoundedCornerShape((24f * back.coerceAtLeast(0f)).dp)
        clip = back > 0f
    }.semantics { paneTitle = "详情" }) {
        Box(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding()) {
            Column {
                Row(Modifier.fillMaxWidth().height(64.dp).padding(horizontal = 4.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Action("arrow-back", "返回", close)
                    Text(label, Modifier.weight(1f).padding(start = 4.dp), style = MaterialTheme.typography.titleLarge)
                    MoreActions(entry, run = run)
                }
                Column(Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)
                    .padding(bottom = 110.dp)) {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(40.dp).background(c.surfaceContainerHighest, CircleShape), Alignment.Center) {
                            Glyph("phone-portrait-outline", 20)
                        }
                        Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                            Text("本机", style = MaterialTheme.typography.titleMedium)
                            Text("${relative(entry.time)} · ${entry.byteLabel()}", style = MaterialTheme.typography.bodyMedium,
                                color = c.onSurfaceVariant)
                        }
                        Row(Modifier.height(32.dp).background(c.primaryContainer, RoundedCornerShape(8.dp))
                            .padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                            Glyph(when {
                                entry.image -> "image-outline"
                                domain != null -> "link-outline"
                                else -> "text-outline"
                            }, 16, c.onPrimaryContainer)
                            Text(" $label", color = c.onPrimaryContainer, style = MaterialTheme.typography.labelLarge)
                        }
                    }
                    Spacer(Modifier.height(12.dp))
                    val panel = Modifier.fillMaxWidth().clip(RoundedCornerShape(20.dp)).background(c.surfaceContainerLow)
                    if (bitmap != null) {
                        Image(bitmap.asImageBitmap(), "图片", panel.aspectRatio(bitmap.width.toFloat() / bitmap.height))
                        Row(Modifier.fillMaxWidth().padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            for ((key, value) in listOf("尺寸" to "${bitmap.width} × ${bitmap.height}", "格式" to "PNG",
                                "大小" to entry.byteLabel())) {
                                Column(Modifier.weight(1f).background(c.surfaceContainerLow, RoundedCornerShape(12.dp)).padding(12.dp)) {
                                    Text(key, style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                                    Text(value, style = MaterialTheme.typography.labelLarge)
                                }
                            }
                        }
                    } else if (domain != null) {
                        LinkDetail(panel, domain, preview.text.trim()) { run(ItemAction.Open) }
                    } else {
                        Box(panel.padding(20.dp)) {
                            SelectionContainer { Text(preview.text, lineHeight = 26.sp) }
                        }
                        Text(preview.summary(), Modifier.padding(start = 4.dp, top = 12.dp),
                            style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                    }
                }
            }
            Row(Modifier.align(Alignment.BottomCenter).padding(bottom = 32.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Surface(shape = CircleShape, shadowElevation = 3.dp, color = c.surfaceContainerHigh) {
                    Row(Modifier.height(64.dp).padding(horizontal = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (entry.image) Action("download-outline", "保存") { run(ItemAction.Save) }
                        else Action("text-outline", "选择文本") { run(ItemAction.Words) }
                        Action("paper-plane-outline", "发送到", unavailable)
                        Action("share-outline", "分享") { run(ItemAction.Share) }
                    }
                }
                Surface(copy, Modifier.height(64.dp), shape = RoundedCornerShape(20.dp), color = c.primary,
                    shadowElevation = 3.dp) {
                    Row(Modifier.padding(start = 20.dp, end = 24.dp), horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        Glyph(if (copied) "checkmark" else "copy-outline", 22)
                        Text("复制", style = MaterialTheme.typography.titleMedium)
                    }
                }
            }
        }
    }
}

@Composable
private fun LinkDetail(panel: Modifier, domain: String, url: String, open: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val colors = domainColors(domain)
    Column(panel) {
        Box(Modifier.fillMaxWidth().height(168.dp).background(colors.first()).padding(20.dp), Alignment.BottomStart) {
            Text(domain, color = Color.White, style = MaterialTheme.typography.titleLarge, maxLines = 3,
                overflow = TextOverflow.Ellipsis)
        }
        Row(Modifier.padding(horizontal = 20.dp, vertical = 16.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.size(28.dp).background(colors.last(), RoundedCornerShape(8.dp)), Alignment.Center) {
                Text(domain.take(1).uppercase(), color = Color.White, style = MaterialTheme.typography.labelLarge)
            }
            Text(domain, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelLarge)
            Surface(open, Modifier.height(40.dp), shape = CircleShape, color = c.surfaceContainerHighest) {
                Row(Modifier.padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Glyph(ItemAction.Open.icon, 18)
                    Text(ItemAction.Open.label, style = MaterialTheme.typography.labelLarge, maxLines = 1)
                }
            }
        }
    }
    Spacer(Modifier.height(12.dp))
    Column(Modifier.fillMaxWidth().border(1.dp, c.outline, RoundedCornerShape(16.dp))
        .padding(horizontal = 16.dp, vertical = 14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text("完整链接", style = MaterialTheme.typography.labelMedium, color = c.onSurfaceVariant)
        SelectionContainer { Text(url, fontFamily = FontFamily.Monospace, fontSize = 14.sp, lineHeight = 21.sp) }
    }
}

@Composable
internal fun ContextOverlay(history: History, row: Entry, active: Boolean, close: () -> Unit, detail: () -> Unit, copy: () -> Unit,
                            run: (ItemAction) -> Unit, unavailable: () -> Unit) {
    val preview = content(history, row)
    val c = MaterialTheme.colorScheme
    val density = LocalDensity.current.density
    var distance by remember { mutableFloatStateOf(0f) }
    var dragging by remember { mutableStateOf(false) }
    var confirm by remember { mutableStateOf(false) }
    var expanded by remember { mutableStateOf(false) }
    BackHandler(active && (confirm || expanded)) { if (confirm) confirm = false else expanded = false }
    val previewOffset by animateDpAsState(if (expanded) (-124).dp else (-44).dp,
        motion.defaultSpatialSpec(), label = "预览位置")
    val pinColor = if (isSystemInDarkTheme()) Color(0xFF693C00) else Color(0xFFFFDCBE)
    val pinInk = if (isSystemInDarkTheme()) Color(0xFFFFDCBE) else Color(0xFF2C1600)
    val actions = buildList {
        if (preview.domain() != null) add(ItemAction.Open)
        add(if (row.image) ItemAction.Save else ItemAction.Words)
        add(ItemAction.Select)
        if (!row.image) add(ItemAction.Plain)
        addAll(listOf(ItemAction.Share, ItemAction.Pin, ItemAction.Tags))
    }
    val drag by animateFloatAsState(distance, if (dragging) snap() else motion.fastSpatialSpec(), label = "下拉预览")
    val enter = remember { Animatable(0f) }
    LaunchedEffect(Unit) { enter.animateTo(1f, motion.defaultSpatialSpec()) }
    Box(Modifier.fillMaxSize().blockOnExit(active).semantics { paneTitle = "预览" }) {
        Box(Modifier.matchParentSize().graphicsLayer { alpha = 1f - (drag / 320).coerceIn(0f, .75f) }
            .background(Color.Black.copy(.44f))
            .clickable(interactionSource = null, indication = null, onClickLabel = "关闭预览", onClick = close))
        Box(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding().padding(horizontal = 16.dp)) {
            Row(Modifier.fillMaxWidth().graphicsLayer { translationY = (enter.value - 1f) * 12.dp.toPx() }
                .padding(top = 7.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                Box(Modifier.weight(1f)) {
                    Surface(color = c.surfaceContainerHigh, shape = CircleShape, shadowElevation = 6.dp) {
                        Row(Modifier.height(38.dp).padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                            Glyph("laptop-outline", 16)
                            Text("  本机 · ${relative(row.time)}  ", fontSize = 12.sp)
                            row.tags.firstOrNull()?.let { tag ->
                                Text("#$tag", Modifier.background(c.surfaceContainerHighest, CircleShape)
                                    .clickable(onClickLabel = "编辑标签") { run(ItemAction.Tags) }
                                    .padding(horizontal = 8.dp), maxLines = 1,
                                    overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                    fontWeight = FontWeight.SemiBold, fontSize = 11.sp)
                            }
                        }
                    }
                }
                for (icon in listOf(if (row.pinned) "pin" else "pin-outline", "close")) {
                    val highlighted = icon == "pin"
                    Surface(if (icon == "close") close else ({ run(ItemAction.Pin) }), Modifier.size(38.dp).semantics {
                        contentDescription = if (icon == "close") "关闭" else row.pinLabel
                    }, color = if (highlighted) pinColor else c.surfaceContainerHigh,
                        shape = CircleShape, shadowElevation = 6.dp) {
                        Box(contentAlignment = Alignment.Center) { Glyph(icon, 18, if (highlighted) pinInk else c.onSurface) }
                    }
                }
            }
            Surface(detail, Modifier.align(Alignment.Center).offset(y = previewOffset).padding(horizontal = 2.dp)
                .graphicsLayer {
                    translationY = (drag + (1f - enter.value) * 12).dp.toPx()
                    scaleX = .9f + .1f * enter.value - (drag / 3000).coerceIn(0f, .12f)
                    scaleY = scaleX
                }.draggable(rememberDraggableState { dy -> distance += dy / density }, Orientation.Vertical,
                    onDragStarted = { dragging = true },
                    onDragStopped = { velocity ->
                        dragging = false
                        if (dismissPreview(distance, velocity / density)) close() else distance = 0f
                    }),
                shape = RoundedCornerShape(20.dp), color = c.surfaceContainerLow, shadowElevation = 10.dp) {
                Column(Modifier.fillMaxWidth()) {
                    Box(Modifier.align(Alignment.CenterHorizontally).padding(vertical = 8.dp).size(36.dp, 4.dp)
                        .background(c.outline, CircleShape))
                    val bitmap = preview.bitmap
                    if (bitmap == null) Text(preview.text, Modifier.padding(horizontal = 16.dp).padding(bottom = 12.dp),
                        lineHeight = 22.sp, maxLines = 6)
                    else Image(bitmap.asImageBitmap(), "图片", Modifier.fillMaxWidth().heightIn(max = 240.dp))
                    HorizontalDivider()
                    Row(Modifier.padding(horizontal = 14.dp).height(42.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(if (row.image) row.byteLabel() else preview.summary(), Modifier.weight(1f),
                            style = MaterialTheme.typography.bodySmall)
                        Text("查看详情", style = MaterialTheme.typography.labelMedium, color = c.primary)
                        Glyph("chevron-forward", 16, c.primary)
                    }
                }
            }
            Surface(Modifier.align(Alignment.BottomCenter).graphicsLayer { translationY = (1f - enter.value) * 26.dp.toPx() }
                .padding(bottom = 16.dp), color = c.surfaceContainerHigh,
                shape = RoundedCornerShape(32.dp), shadowElevation = 6.dp) {
                Column(Modifier.animateContentSize(motion.defaultSpatialSpec()).padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (confirm) ConfirmDelete({ confirm = false }) { run(ItemAction.Delete) }
                    else Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for ((icon, label) in listOf("copy-outline" to "复制", "paper-plane-outline" to "发送到")) {
                            Surface(if (label == "复制") copy else unavailable, Modifier.weight(1f).height(46.dp),
                                color = if (label == "复制") c.primary else c.primaryContainer, shape = CircleShape) {
                                Row(horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                                    Glyph(icon, 18)
                                    Text("  $label", style = MaterialTheme.typography.labelLarge)
                                }
                            }
                        }
                        for (danger in listOf(false, true)) {
                            Surface({
                                if (danger) confirm = true else expanded = !expanded
                            }, Modifier.size(46.dp).semantics {
                                contentDescription = if (danger) "删除" else if (expanded) "收起操作" else "全部操作"
                            }, shape = RoundedCornerShape(16.dp), color = when {
                                danger -> c.errorContainer
                                expanded -> c.primary
                                else -> c.surfaceContainerLow
                            }) {
                                Box(contentAlignment = Alignment.Center) {
                                    Glyph(when {
                                        danger -> "trash-outline"
                                        expanded -> "chevron-down"
                                        else -> "ellipsis-horizontal"
                                    }, 18)
                                    if (!danger && !expanded) Box(Modifier.align(Alignment.TopEnd).padding(4.dp)
                                        .size(15.dp).background(c.primary, CircleShape), Alignment.Center) {
                                        Text(actions.size.toString(), fontSize = 9.sp, lineHeight = 10.sp, color = c.onPrimary)
                                    }
                                }
                            }
                        }
                    }
                    if (expanded) {
                        Column(Modifier.heightIn(max = 244.dp).verticalScroll(rememberScrollState()),
                            verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            for (organize in listOf(false, true)) {
                                Text(if (organize) "整理与分发" else "内容与导出",
                                    style = MaterialTheme.typography.labelSmall, color = c.onSurfaceVariant)
                                for (pair in actions.filter { (it in listOf(ItemAction.Select, ItemAction.Share, ItemAction.Pin, ItemAction.Tags)) == organize }.chunked(2)) {
                                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        for (action in pair) DockButton(row, action, run, true, Modifier.weight(1f))
                                        if (pair.size == 1) Spacer(Modifier.weight(1f))
                                    }
                                }
                            }
                        }
                    } else Row(Modifier.horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (action in actions) DockButton(row, action, run, false, Modifier)
                    }
                }
            }
        }
    }
}

// AnimatedContent keeps the outgoing surface composed during its fade.
internal fun Modifier.blockOnExit(active: Boolean): Modifier = if (active) this else
    clearAndSetSemantics {}.pointerInput(Unit) {
        awaitPointerEventScope {
            while (true) awaitPointerEvent(PointerEventPass.Initial).changes.forEach { it.consume() }
        }
    }

@Composable
private fun ConfirmDelete(cancel: () -> Unit, confirm: () -> Unit) {
    val timeout = LocalAccessibilityManager.current?.calculateRecommendedTimeoutMillis(
        3000, containsText = true, containsControls = true) ?: 3000
    val remaining = remember { Animatable(1f) }
    LaunchedEffect(timeout) { delay(timeout); cancel() }
    LaunchedEffect(timeout) {
        if (timeout <= Int.MAX_VALUE) remaining.animateTo(0f, tween(timeout.toInt(), easing = LinearEasing))
    }
    val c = MaterialTheme.colorScheme
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(cancel, Modifier.height(46.dp)) { Text("取消") }
        Surface(confirm, Modifier.weight(1f).height(46.dp), shape = CircleShape, color = c.error) {
            Box(contentAlignment = Alignment.Center) {
                Text("确认删除这条记录", style = MaterialTheme.typography.labelLarge, maxLines = 1)
                Box(Modifier.align(Alignment.BottomStart).height(3.dp).fillMaxWidth(remaining.value).background(c.onError))
            }
        }
    }
}

@Composable
private fun DockButton(row: Entry, action: ItemAction, run: (ItemAction) -> Unit, expanded: Boolean, modifier: Modifier) {
    val colors = MaterialTheme.colorScheme
    Surface({ run(action) }, modifier.height(if (expanded) 44.dp else 36.dp),
        shape = RoundedCornerShape(if (expanded) 14.dp else 12.dp),
        color = colors.surfaceContainerLow, border = BorderStroke(Dp.Hairline, colors.outlineVariant)) {
        Row(Modifier.padding(horizontal = if (expanded) 10.dp else 12.dp),
            horizontalArrangement = Arrangement.spacedBy(if (expanded) 8.dp else 6.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Glyph(action.icon, if (expanded) 18 else 16)
            Text(if (action == ItemAction.Pin) row.pinLabel else action.label, fontSize = scaled(13f), fontWeight = FontWeight.SemiBold, maxLines = 1,
                overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
        }
    }
}
