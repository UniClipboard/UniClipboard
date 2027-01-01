package app.uniclipboard.engine

import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.animation.core.*
import androidx.compose.material3.ToggleFloatingActionButtonDefaults.animateIcon
import androidx.compose.ui.platform.LocalView
import android.view.HapticFeedbackConstants
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.*

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
internal fun BoxScope.NavigationBar(tab: AppTab, minimized: Boolean, adding: Boolean, toggle: (Boolean) -> Unit,
                                 expand: () -> Unit, navigate: (AppTab) -> Unit, choose: (AddAction) -> Unit, send: SendUiState, resume: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val compact = minimized && !adding
    val view = LocalView.current
    val fabMotion = MotionScheme.expressive()
    val size by animateDpAsState(if (compact) 48.dp else 56.dp, fabMotion.fastSpatialSpec(), label = "添加按钮")
    if (adding) {
        Box(Modifier.fillMaxSize().clickable(
            interactionSource = null, indication = null, onClickLabel = res.getString(R.string.close_menu)
        ) { toggle(false) })
    }
    NavigationPill(tab, compact, if (compact) 48.dp else 64.dp, {
        if (adding) toggle(false)
        if (tab == AppTab.Home && it == tab) expand() else navigate(it)
    }, Modifier.align(Alignment.BottomStart).navigationBarsPadding().padding(16.dp))
    if (tab != AppTab.Home) return
    // Keep the menu's stagger and spring timing independent of the app's page transitions.
    MaterialTheme(motionScheme = fabMotion) {
        FloatingActionButtonMenu(
            expanded = adding,
            modifier = Modifier.align(Alignment.BottomEnd).navigationBarsPadding().statusBarsPadding(),
            button = {
                val label = when {
                    send.tracking != null -> R.string.open_send
                    adding -> R.string.close
                    else -> R.string.add
                }
                Box(Modifier.height(64.dp), contentAlignment = Alignment.Center) {
                    ToggleFloatingActionButton(
                        checked = adding,
                        onCheckedChange = { open ->
                            view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY)
                            if (send.tracking == null) toggle(open) else resume()
                        },
                        modifier = Modifier.semantics { contentDescription = res.getString(label) },
                        contentAlignment = Alignment.Center,
                        containerSize = { size.coerceIn(48.dp, 56.dp) },
                        containerCornerRadius = ToggleFloatingActionButtonDefaults.containerCornerRadius(
                            if (compact) 24.dp else 16.dp, 28.dp
                        )
                    ) {
                        if (send.busy) {
                            CircularProgressIndicator(Modifier.size(24.dp), color = MaterialTheme.colorScheme.onPrimaryContainer)
                        } else {
                            val icon by remember { derivedStateOf { if (checkedProgress > .5f) "close" else "add" } }
                            BoxWithConstraints(Modifier.animateIcon({ checkedProgress })) {
                                Glyph(icon, maxWidth.value.toInt(), material = true)
                            }
                        }
                    }
                }
            }
        ) {
            for (item in AddAction.entries) {
                FloatingActionButtonMenuItem(
                    onClick = {
                        if (adding) {
                            toggle(false)
                            choose(item)
                        }
                    },
                    text = { Text(res.getString(item.label)) },
                    icon = {
                        val icon = when (item) {
                            AddAction.Camera -> "photo-camera"
                            AddAction.Photo -> "image"
                            AddAction.File -> "insert-drive-file"
                            AddAction.Clipboard -> "assignment"
                        }
                        Glyph(icon, material = true)
                    }
                )
            }
        }
    }
}

internal fun boundedPillHeight(animated: Dp) = animated.coerceIn(48.dp, 64.dp)

@Composable
internal fun NavigationPill(tab: AppTab, compact: Boolean, height: Dp, navigate: (AppTab) -> Unit, modifier: Modifier) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    // Spatial springs can overshoot. Keep the touch target at least 48 dp even on reversal.
    val iconsOnly = compact || with(androidx.compose.ui.platform.LocalDensity.current) {
        LocalWindowInfo.current.containerSize.width.toDp() < 350.dp || fontScale > 1.15f
    }
    val pillHeight by animateDpAsState(height, motion.fastSpatialSpec(), label = "导航高度")
    Box(modifier.padding(end = if (tab == AppTab.Home) 68.dp else 0.dp).height(64.dp), Alignment.CenterStart) {
        Surface(color = c.surfaceContainer, shadowElevation = 3.dp, shape = CircleShape) {
            val rtl = LocalLayoutDirection.current == LayoutDirection.Rtl
            val tabs = AppTab.entries
            val select by rememberUpdatedState(navigate)
            var drag by remember(tab, compact) { mutableStateOf<Float?>(null) }
            val expanded = !iconsOnly && !compact
            val slot = if (expanded) 52.dp else 48.dp
            // Read the animation during measurement. The tab content stays 48 dp high.
            val inset = Modifier.layout { measurable, constraints ->
                val padding = ((boundedPillHeight(pillHeight) - 48.dp) / 2).roundToPx()
                val child = measurable.measure(constraints.offset(-2 * padding, -2 * padding))
                layout(child.width + 2 * padding, child.height + 2 * padding) {
                    child.placeRelative(padding, padding)
                }
            }
            BoxWithConstraints(inset.widthIn(max = if (compact) 48.dp else if (expanded) 252.dp else 144.dp)
                .fillMaxWidth().height(48.dp).pointerInput(tab, compact, rtl, slot) {
                    if (compact) return@pointerInput
                    fun position(x: Float): Float {
                        val fraction = x / size.width
                        val xInRow = (if (rtl) 1f - fraction else fraction) * size.width
                        val side = slot.toPx()
                        val start = tab.ordinal * side
                        val width = size.width - 2 * side
                        return when {
                            xInRow < start -> xInRow / side
                            xInRow < start + width -> tab.ordinal + (xInRow - start) / width
                            else -> tab.ordinal + 1 + (xInRow - start - width) / side
                        }.coerceIn(0f, tabs.size.toFloat() - .001f)
                    }
                    detectHorizontalDragGestures(
                        onDragStart = { drag = position(it.x) },
                        onHorizontalDrag = { change, _ -> change.consume(); drag = position(change.position.x) },
                        onDragCancel = { drag = null },
                        onDragEnd = {
                            val target = drag
                            drag = null
                            if (target != null) select(tabs[target.toInt()])
                        }
                    )
                }) {
                val width = if (compact) maxWidth else maxWidth - slot * 2
                val hovered = drag?.toInt() ?: tab.ordinal
                val indicatorWidth by animateDpAsState(if (hovered == tab.ordinal) width else slot,
                    motion.fastSpatialSpec(), label = "Tab width")
                val target = slot * hovered + if (hovered > tab.ordinal) width - slot else 0.dp
                val start = remember { Animatable(target, Dp.VectorConverter) }
                val spec = motion.fastSpatialSpec<Dp>()
                LaunchedEffect(target) {
                    if (start.value == target) return@LaunchedEffect
                    // A cold destination can consume the first frame. Start the clock after
                    // that layout, while keeping direct drag feedback immediate.
                    if (drag == null) withFrameNanos { }
                    start.animateTo(target, spec)
                }
                // The indicator follows the tabs without changing their layout.
                Row(Modifier.fillMaxSize().drawBehind {
                    val w = indicatorWidth.toPx().coerceIn(0f, size.width)
                    val x = start.value.toPx()
                    drawRoundRect(c.secondaryContainer, Offset(if (rtl) size.width - w - x else x, 0f),
                        Size(w, size.height), CornerRadius(minOf(w, size.height) / 2))
                }) {
                    for (item in tabs) {
                        if (compact && item != tab) continue
                        val label = res.getString(item.label)
                        Row(Modifier.width(if (item == tab) width else slot).fillMaxHeight().clip(CircleShape).semantics {
                            selected = item == tab
                            contentDescription = label
                        }.clickable(role = Role.Tab) { navigate(item) },
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.Center) {
                            Glyph(item.icon, material = true)
                            if (expanded && item == tab) Text(label, Modifier.padding(start = 8.dp, end = 8.dp),
                                fontSize = scaled(14f), maxLines = 1,
                                overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                style = MaterialTheme.typography.labelLarge)
                        }
                    }
                }
            }
        }
    }
}
