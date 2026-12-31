package app.uniclipboard.engine

import androidx.compose.animation.core.animateDpAsState
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.shape.*
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.*
import androidx.compose.ui.graphics.*
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import kotlinx.coroutines.*

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SendSheet(state: SendUiState, preview: Preview, onAction: (HomeAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val panel = state.panel ?: return
    fun send(action: SendAction) = onAction(HomeAction.Send(panel.identity, action))
    fun dismiss() = send(SendAction.Dismiss)
    val density = LocalDensity.current
    val height = with(density) { LocalWindowInfo.current.containerSize.height.toDp() }
    val compact = height < 600.dp || WindowInsets.ime.getBottom(density) > 0 || density.fontScale > 1.2f
    val row = panel.row
    val multi = panel.multi
    val peers = state.peers
    val failed = state.failed
    var cancelling by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val haptic = LocalHapticFeedback.current
    fun close() { scope.launch { sheet.hide(); if (!sheet.isVisible) dismiss() } }
    LaunchedEffect(state.replace) {
        if (state.replace) {
            sheet.hide()
            if (!sheet.isVisible) dismiss()
        }
    }
    LaunchedEffect(cancelling, multi) {
        if (cancelling != null) delay(3500)
        cancelling = null
    }
    val done = panel.done
    val title = when {
        multi -> res.getString(R.string.targets, panel.selected.size)
        row != null -> res.getString(R.string.send_to)
        else -> res.getString(R.string.save_or_send)
    }
    val enabled = !failed && !state.busy && (row != null || panel.draft.isNotBlank())
    val available = peers.count { it.available }
    ModalBottomSheet(::dismiss, sheetState = sheet, dragHandle = null, containerColor = c.surfaceContainerLow) {
        SendLayout(
            modifier = Modifier.fillMaxWidth().imePadding().height(if (compact) height else height * .7f),
            header = {
                Box(Modifier.fillMaxWidth().height(20.dp), Alignment.BottomCenter) {
                    Box(Modifier.size(32.dp, 4.dp).background(c.onSurfaceVariant.copy(.7f), CircleShape))
                }
                Row(Modifier.heightIn(min = 48.dp), horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Text(title, Modifier.weight(1f).semantics { heading() }, fontSize = scaled(21f),
                        fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (peers.isNotEmpty()) {
                        Surface({ send(SendAction.Multi(!multi)) },
                            color = if (multi) c.primaryContainer else c.surfaceContainerHigh, shape = CircleShape) {
                            Text(if (multi) res.getString(R.string.done) else res.getString(R.string.multiple), Modifier.padding(14.dp, 6.dp), fontSize = 13.sp)
                        }
                    }
                    IconButton(::close, Modifier.size(48.dp).semantics { contentDescription = res.getString(R.string.close) }) {
                        Glyph("close", 20, c.onSurfaceVariant)
                    }
                }
            },
            footer = {
                if (row == null && state.tracking === panel.identity) {
                    OutlinedButton({ send(SendAction.Cancel()) }, Modifier.fillMaxWidth()) { Text(res.getString(R.string.cancel_batch)) }
                } else if (multi) Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    FilledTonalButton({ send(SendAction.Multi(false)) }, Modifier.weight(.9f)) { Text(res.getString(R.string.cancel)) }
                    Button({ if (done) close() else send(SendAction.Submit(panel.selected.toList())) }, Modifier.weight(1.6f),
                        enabled = !state.busy && (done || enabled && panel.selected.isNotEmpty())) {
                        Text(when {
                            state.busy -> res.getString(R.string.busy)
                            done -> res.getString(R.string.done)
                            else -> res.getString(R.string.send_count, panel.selected.size)
                        })
                    }
                } else if (row == null && panel.draft.isNotBlank()) {
                    Button({ send(SendAction.Submit(emptyList())) }, Modifier.fillMaxWidth(), enabled = enabled) {
                        Text(if (state.busy) res.getString(R.string.busy) else res.getString(R.string.save_text))
                    }
                }
            }
        ) {
            // A single scroll surface lets the IME shrink the available height without
            // squeezing the recipient grid to zero. Keep the primary action outside.
            LazyVerticalGrid(
                GridCells.Adaptive(136.dp * density.fontScale.coerceIn(1f, 1.5f)), Modifier.fillMaxSize(),
                verticalArrangement = Arrangement.spacedBy(10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                item(span = { GridItemSpan(maxLineSpan) }) {
                    if (row != null) SendPreview(preview, row)
                    else Draft(panel, state.busy, { send(SendAction.Edit(it)) }) { onAction(HomeAction.Choose(it, panel.identity)) }
                }
                if (failed || peers.isEmpty()) {
                    item(span = { GridItemSpan(maxLineSpan) }) {
                        Text(res.getString(when {
                            failed -> R.string.device_error
                            row != null -> R.string.no_devices
                            else -> R.string.local_only
                        }), Modifier.padding(top = 12.dp), fontSize = 13.sp, color = c.onSurfaceVariant)
                    }
                } else {
                    item(span = { GridItemSpan(maxLineSpan) }) {
                        FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            Text(res.getString(R.string.available, available, peers.size), color = c.primary, fontSize = 13.sp)
                            Text(res.getString(if (multi) R.string.select_devices else R.string.tap_send),
                                fontSize = 12.sp, color = c.onSurfaceVariant)
                        }
                    }
                    items(peers, key = { it.id }) { peer ->
                        val status = panel.statuses[peer.id]
                        PeerTile(peer, status, multi, peer.id in panel.selected, cancelling == peer.id, {
                            if (multi && !state.busy) send(SendAction.Toggle(peer.id))
                            else if (row != null && status?.busy == true && state.tracking === panel.identity) {
                                if (cancelling == peer.id) { send(SendAction.Cancel(peer.id)); cancelling = null }
                                else cancelling = peer.id
                            } else if (enabled) send(SendAction.Submit(listOf(peer.id)))
                        }, {
                            if (!state.busy) {
                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                send(SendAction.Multi(true, peer.id))
                            }
                        })
                    }
                    if (!multi) item(span = { GridItemSpan(maxLineSpan) }) {
                        Broadcast(peers, enabled) { send(SendAction.Submit(it)) }
                    }
                }
            }
        }
    }
}

// A landscape keyboard can leave less than two rows of height. Keep the same
// focused editor mounted and place the primary action next to it in that case.
@Composable
internal fun SendLayout(
    modifier: Modifier = Modifier, header: @Composable ColumnScope.() -> Unit,
    footer: @Composable () -> Unit, body: @Composable () -> Unit
) {
    BoxWithConstraints(modifier.padding(horizontal = 16.dp)) {
        val short = maxHeight < 220.dp
        val side = if (short) (maxWidth * .43f).coerceAtMost(280.dp) else 0.dp
        Column(
            Modifier.fillMaxSize().padding(end = side, bottom = if (short) 0.dp else 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            if (!short) header()
            Box(Modifier.weight(1f)) { body() }
            if (!short) footer()
        }
        if (short) Box(Modifier.align(Alignment.CenterEnd).width(side).padding(start = 8.dp)) {
            footer()
        }
    }
}

@Composable
internal fun Draft(panel: PanelState, busy: Boolean, edit: (String) -> Unit, choose: (AddAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(20.dp)
    Column(Modifier.fillMaxWidth().background(c.surfaceContainerLowest, shape).border(1.dp, c.outline, shape)
        .padding(12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        BasicTextField(panel.draft, edit, Modifier.fillMaxWidth().heightIn(56.dp, 100.dp)
            .semantics { contentDescription = res.getString(R.string.draft) }, enabled = !busy, cursorBrush = SolidColor(c.primary),
            textStyle = MaterialTheme.typography.bodyMedium.copy(color = c.onSurface), decorationBox = { field ->
                if (panel.draft.isEmpty()) Text(res.getString(R.string.draft_hint), color = c.onSurfaceVariant, fontSize = 14.sp)
                field()
            })
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((action, title) in listOf(AddAction.Clipboard to res.getString(R.string.read_clipboard), AddAction.File to res.getString(R.string.send_file))) {
                Surface({ choose(action) }, Modifier.weight(1f).heightIn(min = 48.dp), enabled = !busy && panel.canPick(action),
                    shape = RoundedCornerShape(10.dp), color = c.surfaceContainerLow, border = BorderStroke(1.dp, c.outline)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
                        Glyph(action.icon, 14)
                        Text(title, fontSize = 12.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
    }
}

@Composable
private fun SendPreview(preview: Preview, row: Entry) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val type = if (row.file) res.getString(R.string.file) else if (row.image) res.getString(R.string.image) else res.getString(R.string.text)
    Row(Modifier.fillMaxWidth().background(c.surfaceContainerHigh, RoundedCornerShape(20.dp)).padding(12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(44.dp).clip(RoundedCornerShape(14.dp)).background(c.primaryContainer), Alignment.Center) {
            if (preview.bitmap != null && !row.file) Image(preview.bitmap!!.asImageBitmap(), type, Modifier.fillMaxSize())
            else Glyph("document-text-outline", 22, c.onPrimaryContainer)
        }
        Column(Modifier.weight(1f)) {
            Text(preview.text.trim().ifBlank { "[$type]" }, maxLines = 1, fontSize = scaled(14f), lineHeight = 19.sp,
                fontWeight = FontWeight.SemiBold, overflow = TextOverflow.Ellipsis)
            Text("$type · ${row.byteLabel()}", color = c.onSurfaceVariant, fontSize = 12.sp, lineHeight = 17.sp)
        }
    }
}

@Composable
private fun Broadcast(peers: List<Peer>, enabled: Boolean, click: (List<String>) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val ids = broadcast(peers)
    val count = peers.count { it.available }
    val attempt = ids.size > count
    Row(Modifier.fillMaxWidth().background(c.surfaceContainerHigh, RoundedCornerShape(24.dp))
        .padding(start = 16.dp, end = 10.dp, top = 10.dp, bottom = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(if (attempt) res.getString(R.string.attempt, ids.size) else res.getString(R.string.all_available, count), fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
            Text(when {
                attempt -> res.getString(R.string.known, count)
                count == 0 -> res.getString(R.string.none_available)
                peers.any { it.relay && !it.connected } -> res.getString(R.string.via_relay)
                else -> res.getString(R.string.connected_only)
            }, fontSize = 11.sp, color = c.onSurfaceVariant)
        }
        Button({ click(ids) }, enabled = enabled && ids.isNotEmpty()) { Text(res.getString(R.string.broadcast)) }
    }
}

@Composable
private fun PeerTile(peer: Peer, receipt: Receipt?, multi: Boolean, checked: Boolean, cancelling: Boolean,
                     tap: () -> Unit, hold: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val radius by animateDpAsState(if (checked || cancelling) 16.dp else 24.dp, motion.fastSpatialSpec(), label = "设备圆角")
    val status = when {
        cancelling -> res.getString(R.string.cancel_again)
        receipt != null -> receipt.label(res)
        peer.connected -> res.getString(R.string.connected)
        peer.relay -> res.getString(R.string.relay)
        else -> res.getString(R.string.offline)
    }
    val shape = RoundedCornerShape(radius.coerceAtLeast(0.dp))
    val ink = when {
        cancelling -> c.onErrorContainer
        checked -> c.onPrimaryContainer
        else -> c.onSurface
    }
    Box(Modifier.fillMaxWidth().alpha(if (!peer.available && receipt == null) .56f else 1f)
        .clip(shape).background(if (cancelling) c.errorContainer else if (checked) c.primaryContainer else c.surfaceContainerLowest)
        .border(1.5.dp, if (cancelling) c.error else if (checked) c.primary else Color.Transparent, shape)
        .semantics { if (multi) selected = checked }.combinedClickable(onClick = tap, onLongClick = hold)
        .padding(10.dp, 14.dp)) {
        Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(7.dp)) {
            Box(Modifier.size(66.dp).background(c.surfaceContainer, RoundedCornerShape(14.dp)), Alignment.Center) {
                PeerCat(peer.fingerprint, Modifier.size(42.dp))
                if (receipt?.busy == true) {
                    val percent = receipt.percent
                    if (percent == null) CircularProgressIndicator(Modifier.fillMaxSize())
                    else CircularProgressIndicator(progress = { percent / 100f }, modifier = Modifier.fillMaxSize())
                }
            }
            Text(peer.name, color = ink, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(status, Modifier.background(c.surfaceContainerHighest, CircleShape).padding(8.dp, 2.dp),
                fontSize = 11.sp, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
        if (multi) Glyph(if (checked) "checkbox" else "square-outline", 20, ink)
    }
}
