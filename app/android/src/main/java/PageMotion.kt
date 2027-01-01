package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp

// Material Fade Through and Shared Axis X hand off opacity at 35% of the transition.
private const val duration = 300
private const val handoff = duration * 35 / 100
private val disappear = tween<Float>(handoff, easing = LinearEasing)
private val appear = tween<Float>(duration - handoff, delayMillis = handoff, easing = LinearEasing)

@Composable
internal fun sharedAxisOffset(): Int {
    val distance = with(LocalDensity.current) { 30.dp.roundToPx() }
    return if (LocalLayoutDirection.current == LayoutDirection.Ltr) distance else -distance
}

internal fun AnimatedContentTransitionScope<*>.pageMotion(offset: Int): ContentTransform {
    val enter = fadeIn(appear)
    val exit = fadeOut(disappear)
    return if (offset == 0) {
        ((enter + scaleIn(tween(duration), initialScale = .92f)) togetherWith exit).using(null)
    } else {
        ((enter + slideInHorizontally(tween(duration)) { offset }) togetherWith
            (exit + slideOutHorizontally(tween(duration)) { -offset })).using(null)
    }
}

// Keep the underlying page mounted so returning preserves its scroll position and selection.
@Composable
internal fun Modifier.behindPage(covered: Boolean, offset: Int): Modifier {
    val transition = updateTransition(covered, label = "Page beneath overlay")
    val opacity = transition.animateFloat({ if (targetState) disappear else appear }) { if (it) 0f else 1f }
    val shift = transition.animateFloat({ tween(duration) }) { if (it) -offset.toFloat() else 0f }
    return graphicsLayer {
        alpha = opacity.value
        translationX = shift.value
    }
}
