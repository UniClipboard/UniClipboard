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
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.ui.unit.*

private fun Preview.summary(res: android.content.res.Resources) = res.getString(R.string.summary, text.codePointCount(0, text.length), text.lines().size)

@Composable
internal fun Detail(preview: Preview, entry: Entry, copied: Boolean, active: Boolean,
                    close: () -> Unit, copy: () -> Unit, run: (ItemAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val domain = preview.domain().takeIf { entry.text }
    val label = res.getString(entry.label(preview))
    val compactCopy = with(LocalDensity.current) {
        androidx.compose.ui.platform.LocalWindowInfo.current.containerSize.width.toDp() < 360.dp || fontScale > 1.15f
    }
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
    }.semantics { paneTitle = res.getString(R.string.details) }) {
        Box(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding()) {
            Column {
                Row(Modifier.fillMaxWidth().height(64.dp).padding(horizontal = 4.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Action("arrow-back", res.getString(R.string.back), action = close)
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
                            Text(res.getString(entry.source), style = MaterialTheme.typography.titleMedium)
                            Text("${relative(res, entry.time)} · ${entry.byteLabel()}", style = MaterialTheme.typography.bodyMedium,
                                color = c.onSurfaceVariant)
                        }
                        Row(Modifier.height(32.dp).background(c.primaryContainer, RoundedCornerShape(8.dp))
                            .padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                            Glyph(when {
                                entry.file -> "document-outline"
                                entry.image -> "image-outline"
                                domain != null -> "link-outline"
                                else -> "text-outline"
                            }, 16, c.onPrimaryContainer)
                            Text(" $label", color = c.onPrimaryContainer, style = MaterialTheme.typography.labelLarge)
                        }
                    }
                    Spacer(Modifier.height(12.dp))
                    val panel = Modifier.fillMaxWidth().clip(RoundedCornerShape(20.dp)).background(c.surfaceContainerLow)
                    if (entry.file) {
                        DocumentDetail(panel, entry, preview)
                    } else if (bitmap != null) {
                        Image(bitmap.asImageBitmap(), res.getString(R.string.image), panel.aspectRatio(bitmap.width.toFloat() / bitmap.height))
                        Row(Modifier.fillMaxWidth().padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            for ((key, value) in listOf(res.getString(R.string.dimensions) to "${bitmap.width} × ${bitmap.height}", res.getString(R.string.format) to "PNG",
                                res.getString(R.string.size) to entry.byteLabel())) {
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
                        Text(preview.summary(res), Modifier.padding(start = 4.dp, top = 12.dp),
                            style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                    }
                }
            }
            Row(Modifier.align(Alignment.BottomCenter).padding(bottom = 32.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Surface(shape = CircleShape, shadowElevation = 3.dp, color = c.surfaceContainerHigh) {
                    Row(Modifier.height(64.dp).padding(horizontal = 8.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (!entry.text) Action("download-outline", res.getString(R.string.save)) { run(ItemAction.Save) }
                        else Action("text-outline", res.getString(R.string.pick_text)) { run(ItemAction.Words) }
                        Action("paper-plane-outline", res.getString(R.string.send_to)) { run(ItemAction.Send) }
                        Action("share-outline", res.getString(R.string.share)) { run(ItemAction.Share) }
                    }
                }
                Surface(copy, Modifier.height(64.dp).semantics { contentDescription = res.getString(R.string.copy) }, shape = RoundedCornerShape(20.dp), color = c.primary,
                    shadowElevation = 3.dp) {
                    Row(Modifier.padding(start = 20.dp, end = 24.dp), horizontalArrangement = Arrangement.spacedBy(10.dp),
                        verticalAlignment = Alignment.CenterVertically) {
                        Glyph(if (copied) "checkmark" else "copy-outline", 22)
                        if (!compactCopy) Text(res.getString(R.string.copy), style = MaterialTheme.typography.titleMedium, maxLines = 1)
                    }
                }
            }
        }
    }
}

@Composable
private fun LinkDetail(modifier: Modifier, domain: String, url: String, open: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val colors = domainColors(domain)
    Column(modifier) {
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
                    Text(res.getString(ItemAction.Open.label), style = MaterialTheme.typography.labelLarge, maxLines = 1)
                }
            }
        }
    }
    Spacer(Modifier.height(12.dp))
    Column(Modifier.fillMaxWidth().border(1.dp, c.outline, RoundedCornerShape(16.dp))
        .padding(horizontal = 16.dp, vertical = 14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(res.getString(R.string.url), style = MaterialTheme.typography.labelMedium, color = c.onSurfaceVariant)
        SelectionContainer { Text(url, fontFamily = FontFamily.Monospace, fontSize = 14.sp, lineHeight = 21.sp) }
    }
}

@Composable
internal fun ContextOverlay(preview: Preview, row: Entry, active: Boolean, close: () -> Unit, detail: () -> Unit, copy: () -> Unit,
                            run: (ItemAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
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
        add(if (!row.text) ItemAction.Save else ItemAction.Words)
        add(ItemAction.Select)
        if (row.text) add(ItemAction.Plain)
        addAll(listOf(ItemAction.Share, ItemAction.Pin, ItemAction.Tags))
    }
    val drag by animateFloatAsState(distance, if (dragging) snap() else motion.fastSpatialSpec(), label = "下拉预览")
    val enter = remember { Animatable(0f) }
    LaunchedEffect(Unit) { enter.animateTo(1f, motion.defaultSpatialSpec()) }
    Box(Modifier.fillMaxSize().blockOnExit(active).semantics { paneTitle = res.getString(R.string.preview) }) {
        Box(Modifier.matchParentSize().graphicsLayer { alpha = 1f - (drag / 320).coerceIn(0f, .75f) }
            .background(Color.Black.copy(.44f))
            .clickable(interactionSource = null, indication = null, onClickLabel = res.getString(R.string.close_preview), onClick = close))
        Box(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding().padding(horizontal = 16.dp)) {
            Row(Modifier.fillMaxWidth().graphicsLayer { translationY = (enter.value - 1f) * 12.dp.toPx() }
                .padding(top = 7.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                Box(Modifier.weight(1f)) {
                    Surface(color = c.surfaceContainerHigh, shape = CircleShape, shadowElevation = 6.dp) {
                        Row(Modifier.height(38.dp).padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                            Glyph("laptop-outline", 16)
                            Text("  ${res.getString(row.source)} · ${relative(res, row.time)}  ", fontSize = 12.sp)
                            row.tags.firstOrNull { it !in reservedTags }?.let { tag ->
                                Text("#$tag", Modifier.background(c.surfaceContainerHighest, CircleShape)
                                    .clickable(onClickLabel = res.getString(R.string.edit_tags)) { run(ItemAction.Tags) }
                                    .padding(horizontal = 8.dp), maxLines = 1,
                                    overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                    fontWeight = FontWeight.SemiBold, fontSize = 11.sp)
                            }
                        }
                    }
                }
                for (icon in listOf(if (row.pinned) "pin" else "pin-outline", "close")) {
                    val highlighted = icon == "pin"
                    Surface(if (icon == "close") close else ({ run(ItemAction.Pin) }), Modifier.size(48.dp).semantics {
                        contentDescription = if (icon == "close") res.getString(R.string.close) else res.getString(row.pinLabel)
                    }, color = if (highlighted) pinColor else c.surfaceContainerHigh,
                        shape = CircleShape, shadowElevation = 6.dp) {
                        Box(contentAlignment = Alignment.Center) { Glyph(icon, 18, if (highlighted) pinInk else c.onSurface) }
                    }
                }
            }
            Surface(detail, Modifier.align(Alignment.Center).offset { androidx.compose.ui.unit.IntOffset(0, previewOffset.roundToPx()) }.padding(horizontal = 2.dp)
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
                    else Image(bitmap.asImageBitmap(), res.getString(R.string.image), Modifier.fillMaxWidth().heightIn(max = 240.dp))
                    HorizontalDivider()
                    Row(Modifier.padding(horizontal = 14.dp).height(42.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(if (!row.text) row.byteLabel() else preview.summary(res), Modifier.weight(1f),
                            style = MaterialTheme.typography.bodySmall)
                        Text(res.getString(R.string.view_details), style = MaterialTheme.typography.labelMedium, color = c.primary)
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
                        for ((icon, label) in listOf("copy-outline" to res.getString(R.string.copy), "paper-plane-outline" to res.getString(R.string.send_to))) {
                            Surface(if (icon == "copy-outline") copy else ({ run(ItemAction.Send) }), Modifier.weight(1f).height(48.dp),
                                color = if (icon == "copy-outline") c.primary else c.primaryContainer, shape = CircleShape) {
                                Row(horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                                    Glyph(icon, 18)
                                    Text("  $label", style = MaterialTheme.typography.labelLarge)
                                }
                            }
                        }
                        for (danger in listOf(false, true)) {
                            Surface({
                                if (danger) confirm = true else expanded = !expanded
                            }, Modifier.size(48.dp).semantics {
                                contentDescription = if (danger) res.getString(R.string.delete) else if (expanded) res.getString(R.string.less) else res.getString(R.string.all_actions)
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
                                Text(if (organize) res.getString(R.string.organize) else res.getString(R.string.export_group),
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
    excludeWhenCovered(true).pointerInput(Unit) {
        awaitPointerEventScope {
            while (true) awaitPointerEvent(PointerEventPass.Initial).changes.forEach { it.consume() }
        }
    }

@Composable
private fun ConfirmDelete(cancel: () -> Unit, confirm: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val timeout = LocalAccessibilityManager.current?.calculateRecommendedTimeoutMillis(
        3000, containsText = true, containsControls = true) ?: 3000
    val remaining = remember { Animatable(1f) }
    LaunchedEffect(timeout) { delay(timeout); cancel() }
    LaunchedEffect(timeout) {
        if (timeout <= Int.MAX_VALUE) remaining.animateTo(0f, tween(timeout.toInt(), easing = LinearEasing))
    }
    val c = MaterialTheme.colorScheme
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(cancel, Modifier.height(48.dp)) { Text(res.getString(R.string.cancel)) }
        Surface(confirm, Modifier.weight(1f).height(48.dp), shape = CircleShape, color = c.error) {
            Box(contentAlignment = Alignment.Center) {
                Text(res.getString(R.string.confirm_delete), style = MaterialTheme.typography.labelLarge, maxLines = 1)
                Spacer(Modifier.align(Alignment.BottomStart).height(3.dp).fillMaxWidth().drawBehind {
                    drawRect(c.onError, size = size.copy(width = size.width * remaining.value))
                })
            }
        }
    }
}

@Composable
private fun DockButton(row: Entry, action: ItemAction, run: (ItemAction) -> Unit, expanded: Boolean, modifier: Modifier) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val colors = MaterialTheme.colorScheme
    Surface({ run(action) }, modifier.heightIn(min = 48.dp),
        shape = RoundedCornerShape(if (expanded) 14.dp else 12.dp),
        color = colors.surfaceContainerLow, border = BorderStroke(Dp.Hairline, colors.outlineVariant)) {
        Row(Modifier.padding(horizontal = if (expanded) 10.dp else 12.dp),
            horizontalArrangement = Arrangement.spacedBy(if (expanded) 8.dp else 6.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Glyph(action.icon, if (expanded) 18 else 16)
            Text(if (action == ItemAction.Pin) res.getString(row.pinLabel) else if (action == ItemAction.Save && !row.image) res.getString(R.string.save_file) else res.getString(action.label), fontSize = scaled(13f), fontWeight = FontWeight.SemiBold, maxLines = 1,
                overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
        }
    }
}
