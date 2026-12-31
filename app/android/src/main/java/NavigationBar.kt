package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.platform.LocalView
import android.view.HapticFeedbackConstants
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.*

@Composable
internal fun BoxScope.NavigationBar(minimized: Boolean, adding: Boolean, toggle: (Boolean) -> Unit,
                                 expand: () -> Unit, navigate: (AppTab) -> Unit, choose: (AddAction) -> Unit, send: SendUiState, resume: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val inset = Modifier.navigationBarsPadding().padding(16.dp)
    val compact = minimized && !adding
    val view = LocalView.current
    val progress by animateFloatAsState(if (adding) 1f else 0f, motion.fastSpatialSpec(), label = "展开菜单")
    val fade by animateFloatAsState(if (adding) 1f else 0f, motion.fastEffectsSpec(), label = "菜单遮罩")
    val radius by animateDpAsState(if (adding) 28.dp else if (compact) 24.dp else 16.dp,
        motion.fastSpatialSpec(), label = "添加圆角")
    val height by animateDpAsState(if (compact) 48.dp else 64.dp, motion.fastSpatialSpec(), label = "导航高度")
    val size by animateDpAsState(if (compact) 48.dp else 56.dp, motion.fastSpatialSpec(), label = "添加按钮")
    AnimatedVisibility(!adding, Modifier.align(Alignment.BottomStart),
        enter = fadeIn(motion.fastEffectsSpec()) + slideInVertically(motion.fastSpatialSpec()) { it / 4 },
        exit = fadeOut(motion.fastEffectsSpec()) + slideOutVertically(motion.fastSpatialSpec()) { it / 4 }) {
        NavigationPill(AppTab.Home, compact, height, { if (it == AppTab.Home) expand() else navigate(it) }, inset)
    }
    if (adding || fade > 0f) {
        Box(Modifier.fillMaxSize().background(Color.Black.copy(.32f * fade.coerceIn(0f, 1f)))
            .clickable(interactionSource = null, indication = null, onClickLabel = res.getString(R.string.close_menu)) { toggle(false) })
        Column(Modifier.align(Alignment.BottomEnd).then(inset).padding(bottom = 68.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp), horizontalAlignment = Alignment.End) {
            for ((i, item) in AddAction.entries.withIndex()) {
                val label = res.getString(item.label)
                val glyph = item.icon
                Surface(onClick = { toggle(false); choose(item) }, enabled = adding, color = c.primaryContainer,
                    modifier = Modifier.graphicsLayer {
                        val start = (3 - i) * .12f
                        val local = ((progress - start) / (1f - start)).coerceIn(0f, 1f)
                        alpha = local
                        translationY = (1f - local) * 16.dp.toPx()
                        scaleX = .92f + local * .08f
                        scaleY = scaleX
                    },
                    shape = CircleShape, shadowElevation = 4.dp) {
                    Row(Modifier.height(56.dp).padding(start = 20.dp, end = 24.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Glyph(glyph)
                        Text(label, style = MaterialTheme.typography.titleMedium)
                    }
                }
            }
        }
    }
    Box(Modifier.align(Alignment.BottomEnd).then(inset).height(64.dp), Alignment.Center) {
        Surface(onClick = {
            view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY)
            val job = send.tracking
            if (job == null) toggle(!adding) else resume()
        }, modifier = Modifier.size(size.coerceIn(48.dp, 56.dp)).semantics {
            contentDescription = if (send.tracking != null) res.getString(R.string.open_send) else if (adding) res.getString(R.string.close) else res.getString(R.string.add)
        }, color = lerp(c.primaryContainer, c.primary, fade), shape = RoundedCornerShape(radius), shadowElevation = 6.dp) {
            Box(Modifier.graphicsLayer { rotationZ = 45f * progress }, contentAlignment = Alignment.Center) {
                if (send.busy) CircularProgressIndicator(Modifier.size(24.dp), color = c.onPrimaryContainer)
                else Glyph("add", color = lerp(c.onPrimaryContainer, c.onPrimary, fade))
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
    val pillHeight = boundedPillHeight(height)
    val padding = (pillHeight - 48.dp) / 2
    Box(modifier.padding(end = if (tab == AppTab.Home) 68.dp else 0.dp).height(64.dp), Alignment.CenterStart) {
        Surface(Modifier.height(pillHeight), color = c.surfaceContainer, shadowElevation = 3.dp, shape = CircleShape) {
            Row(Modifier.animateContentSize(motion.fastSpatialSpec()).padding(padding), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                for (item in AppTab.entries) {
                    val label = res.getString(item.label)
                    if (item == tab) {
                        Surface(onClick = { navigate(item) }, modifier = Modifier.weight(1f, fill = false)
                            .semantics { selected = true; contentDescription = label },
                            shape = CircleShape, color = c.secondaryContainer) {
                            Row(Modifier.height(48.dp)
                                .padding(start = if (iconsOnly) 12.dp else 16.dp, end = if (iconsOnly) 12.dp else 32.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                Glyph(item.icon, material = true)
                                if (!iconsOnly) Text(label, Modifier.padding(start = 8.dp), fontSize = scaled(14f),
                                    maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                    style = MaterialTheme.typography.labelLarge)
                            }
                        }
                    } else if (!compact) {
                        IconButton({ navigate(item) }, Modifier.semantics { contentDescription = label; selected = false }) {
                            Glyph(item.icon, color = c.onSurfaceVariant, material = true)
                        }
                    }
                }
            }
        }
    }
}
