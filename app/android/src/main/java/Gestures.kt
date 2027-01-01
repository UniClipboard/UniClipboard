package app.uniclipboard.engine

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.nestedscroll.*
import androidx.compose.ui.input.pointer.*
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.unit.*
import kotlin.math.abs

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
// Shared timing for navigation, surfaces and Material components. Gesture tracking stays immediate.
internal object motion : MotionScheme {
    private val ease = androidx.compose.animation.core.CubicBezierEasing(.22f, .72f, .18f, 1f)
    override fun <T> defaultSpatialSpec() = androidx.compose.animation.core.tween<T>(420, easing = ease)
    override fun <T> fastSpatialSpec() = androidx.compose.animation.core.tween<T>(310, easing = ease)
    override fun <T> slowSpatialSpec() = androidx.compose.animation.core.tween<T>(510, easing = ease)
    override fun <T> defaultEffectsSpec() = androidx.compose.animation.core.tween<T>(320)
    override fun <T> fastEffectsSpec() = androidx.compose.animation.core.tween<T>(225)
    override fun <T> slowEffectsSpec() = androidx.compose.animation.core.tween<T>(390)
}

// Expo navigation/floatingBarScroll.ts. Positive consumed Y scrolls toward the top.
internal fun collapseBar(nearTop: Boolean, pastThreshold: Boolean, consumedDp: Float): Boolean? = when {
    nearTop || consumedDp > 8 -> false
    pastThreshold && consumedDp < -4 -> true
    else -> null
}

@Composable
internal fun Modifier.barOnScroll(state: androidx.compose.foundation.lazy.grid.LazyGridState,
                                collapse: (Boolean) -> Unit): Modifier {
    val density = LocalDensity.current.density
    val onChange by rememberUpdatedState(collapse)
    return nestedScroll(remember(state, density) {
        object : NestedScrollConnection {
            override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
                val first = state.firstVisibleItemIndex == 0
                val y = state.firstVisibleItemScrollOffset / density
                collapseBar(first && y <= 18, !first || y > 44, consumed.y / density)?.let(onChange)
                return Offset.Zero
            }
        }
    })
}

// Mirror historySwipe.ts. Only a release beyond the threshold commits, never a fling or cancellation.
internal fun rowOffset(dx: Float) = ((abs(dx) - 24).coerceAtLeast(0f) / 2).coerceAtMost(112f) *
    if (dx < 0) -1 else 1

internal enum class SwipeAction { Copy, Delete }

internal fun swipeAction(offset: Float): SwipeAction? = when {
    offset >= 80f -> SwipeAction.Copy
    offset <= -80f -> SwipeAction.Delete
    else -> null
}

internal fun releaseAction(dx: Float) = swipeAction(rowOffset(dx))

internal fun dismissPreview(distanceDp: Float, velocityDpPerSecond: Float) =
    distanceDp >= 72 || velocityDpPerSecond >= 800

@Composable
internal fun SwipeRow(copy: () -> Unit, delete: () -> Unit, content: @Composable () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val haptics = LocalHapticFeedback.current
    val onCopy by rememberUpdatedState(copy)
    val onDelete by rememberUpdatedState(delete)
    var offset by remember { mutableFloatStateOf(0f) }
    val x by animateFloatAsState(offset, if (offset == 0f) motion.fastEffectsSpec() else snap(), label = "行滑动")
    Box(Modifier.fillMaxWidth().pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false)
            try {
                while (true) {
                    val event = awaitPointerEvent()
                    val pointer = event.changes.singleOrNull() ?: break
                    if (pointer.id != down.id || pointer.isConsumed) break
                    val delta = pointer.position - down.position
                    if (offset == 0f && abs(delta.y) > 12.dp.toPx()) break
                    if (!pointer.pressed) {
                        when (releaseAction(delta.x / density)) {
                            SwipeAction.Copy -> { pointer.consume(); onCopy() }
                            SwipeAction.Delete -> { pointer.consume(); onDelete() }
                            null -> Unit
                        }
                        break
                    }
                    val next = rowOffset(delta.x / density)
                    if (offset != 0f || next != 0f) pointer.consume()
                    if (swipeAction(next) != null && swipeAction(next) != swipeAction(offset))
                        haptics.performHapticFeedback(HapticFeedbackType.GestureThresholdActivate)
                    offset = next
                }
            } finally {
                offset = 0f
            }
        }
    }) {
        val c = MaterialTheme.colorScheme
        if (x != 0f) {
            val right = x > 0
            Row(Modifier.matchParentSize().background(if (right) c.primary else c.error).padding(horizontal = 16.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp, if (right) Alignment.Start else Alignment.End),
                verticalAlignment = Alignment.CenterVertically) {
                if (right) Glyph("copy-outline", 22, c.onPrimary)
                Text(if (right) res.getString(R.string.copy) else res.getString(R.string.delete), color = if (right) c.onPrimary else c.onError,
                    style = MaterialTheme.typography.labelMedium)
                if (!right) Glyph("trash-outline", 22, c.onError)
            }
        }
        Box(Modifier.graphicsLayer { translationX = x.dp.toPx() }) { content() }
    }
}
