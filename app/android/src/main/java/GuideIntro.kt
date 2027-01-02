@file:OptIn(androidx.compose.material3.ExperimentalMaterial3ExpressiveApi::class)

package app.uniclipboard.engine

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.pager.PagerDefaults
import androidx.compose.foundation.pager.PagerState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.asAndroidPath
import androidx.compose.ui.graphics.drawscope.*
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.lerp
import androidx.compose.ui.util.lerp
import androidx.core.graphics.PathParser
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.min

// Three vector keyframes in the prototype's 390-unit viewport. Matching commands let
// AndroidX seek the outlines directly, including when a drag reverses before release.
private val illustrations = listOf(
    """M232 200 L230 200 Q219 200 219 189 L219 102 Q219 91 230 91 L294 91 Q305 91 305 102 L305 103 Q305 103 305 103
       M296 103 L307 103 Q318 103 318 114 L318 202 Q318 213 307 213 L243 213 Q232 213 232 202 L232 114 Q232 103 243 103 L253 103
       M275 111 L261 111 Q253 111 253 103 L253 102 Q253 94 261 94 L288 94 Q296 94 296 102 L296 103 Q296 111 288 111 L275 111
       M252 137 L296 137 L296 137 M296 155 L252 155 L252 155 M252 173 L278 173""",
    """M282 176 L204 176 Q200 176 200 172 L200 105 Q200 101 204 101 L309 101 Q313 101 313 105 L313 132 Q313 132 313 132
       M306 132 L327 132 Q331 132 331 136 L331 200 Q331 204 327 204 L286 204 Q282 204 282 200 L282 136 Q282 132 286 132 L306 132
       M306 132 L282 132 Q282 132 282 132 L282 132 Q282 132 282 132 L331 132 Q331 132 331 132 L331 132 Q331 132 331 132 L306 132
       M220 132 L262 132 L253 123 M262 150 L220 150 L229 159 M220 150 L220 150""",
    """M229 160 L229 160 Q215 160 215 146 L215 146 Q215 132 229 132 L229 132 Q243 132 243 146 L243 146 Q243 160 229 160
       M308 180 L308 180 Q322 180 322 194 L322 194 Q322 208 308 208 L308 208 Q294 208 294 194 L294 194 Q294 180 308 180 L308 180
       M308 112 L308 112 Q294 112 294 98 L294 98 Q294 84 308 84 L308 84 Q322 84 322 98 L322 98 Q322 112 308 112 L308 112
       M241 139 L296 105 L296 105 M296 187 L241 153 L241 153 M241 153 L241 153"""
)

@Composable
private fun GuideArtwork(compact: Boolean, pager: PagerState) {
    val frames = remember { illustrations.map { PathParser.createNodesFromPathData(it.replace('\n', ' ')) } }
    val buffer = remember { PathParser.deepCopyNodes(frames.first()) }
    val icon = remember { Path() }
    val outline = remember { Stroke(3f, cap = StrokeCap.Round, join = StrokeJoin.Round) }
    val primary = MaterialTheme.colorScheme.primary
    val ring = MaterialShapes.Cookie12Sided.toPath()
    val ringStroke = remember { Stroke(3f / 320) }
    val rotation by rememberInfiniteTransition(label = "Orbit").animateFloat(
        0f, 360f, infiniteRepeatable(tween(48000, easing = LinearEasing)), label = "Orbit angle"
    )
    Canvas(Modifier.fillMaxSize()) {
        val progress = (pager.currentPage + pager.currentPageOffsetFraction).coerceIn(0f, 2f)
        val index = min(progress.toInt(), 1)
        PathParser.interpolatePathDataNodes(buffer, progress - index, frames[index], frames[index + 1])
        icon.rewind()
        PathParser.nodesToPath(buffer, icon.asAndroidPath())
        val factor = min(size.width / 390, size.height / (if (compact) 1100 else 810))
        translate(size.width - 390 * factor) {
            scale(factor, factor, Offset.Zero) {
                rotate(rotation + progress * 16, Offset(268f, 146f)) {
                    translate(108f, -14f) {
                        scale(320f, 320f, Offset.Zero) {
                            drawPath(ring, primary, style = ringStroke)
                        }
                    }
                }
                drawPath(icon, primary, style = outline)
            }
        }
        scale(size.width / 390, factor, Offset.Zero) {
            drawArc(primary.copy(alpha = .32f), 240f, 84f, false,
                Offset(-185f, 340f - 16 * abs(pager.currentPageOffsetFraction)), Size(650f, 650f), style = outline)
        }
    }
}

@Composable
private fun PageIndicator(pager: PagerState) {
    val colors = MaterialTheme.colorScheme
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        repeat(pager.pageCount) { page ->
            val weight = 1f - abs(pager.getOffsetDistanceInPages(page)).coerceAtMost(1f)
            Spacer(Modifier.size(lerp(7.dp, 26.dp, weight), 7.dp).background(
                androidx.compose.ui.graphics.lerp(colors.surfaceContainerHighest, colors.primary, weight), CircleShape))
        }
    }
}

private fun Modifier.pageLine(pager: PagerState, page: Int, stagger: Float) = graphicsLayer {
    val distance = pager.getOffsetDistanceInPages(page)
    val fraction = abs(distance).coerceIn(0f, 1f)
    val visible = LinearOutSlowInEasing.transform(1 - fraction)
    alpha = visible
    scaleX = lerp(.92f, 1f, visible)
    scaleY = scaleX
    translationX = distance * size.width * stagger
}

@Composable
internal fun GuideIntro(onStart: () -> Unit) {
    val pager = rememberPagerState { 3 }
    val scope = rememberCoroutineScope()
    val motion = MaterialTheme.motionScheme
    val settle = motion.defaultSpatialSpec<Float>()
    val typography = MaterialTheme.typography
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val compact = maxHeight < 690.dp
        val introHeight = minOf(maxWidth - 12.dp, maxHeight * if (compact) .32f else .44f)
        GuideArtwork(compact, pager)
        Column(Modifier.safeDrawingPadding().widthIn(max = 520.dp).fillMaxWidth().align(Alignment.Center)) {
            Box(Modifier.weight(1f)) {
                Box(Modifier.padding(start = 28.dp, top = introHeight)) { PageIndicator(pager) }
                HorizontalPager(pager, Modifier.fillMaxSize(), verticalAlignment = Alignment.Top,
                    flingBehavior = PagerDefaults.flingBehavior(pager, snapAnimationSpec = settle)) { page ->
                    val title = when (page) {
                        0 -> R.string.guide_welcome
                        1 -> R.string.guide_flow
                        else -> R.string.guide_share
                    }
                    val body = when (page) {
                        0 -> R.string.guide_slogan
                        1 -> R.string.guide_flow_body
                        else -> R.string.guide_share_body
                    }
                    Column(Modifier.fillMaxSize().padding(top = introHeight + 12.dp)
                        .verticalScroll(rememberScrollState()).padding(horizontal = 28.dp).padding(bottom = 18.dp)) {
                        Spacer(Modifier.height(if (compact) 12.dp else 24.dp))
                        val lines = stringResource(title).lines()
                        val style = when {
                            compact -> typography.headlineMedium
                            lines.any { it.length > 11 } -> typography.headlineLarge
                            else -> typography.displayMedium
                        }
                        lines.forEachIndexed { i, line ->
                            Text(line, Modifier.pageLine(pager, page, i * .12f), style = style)
                        }
                        Spacer(Modifier.height(if (compact) 8.dp else 20.dp))
                        Text(stringResource(body), Modifier.pageLine(pager, page, .22f),
                            color = MaterialTheme.colorScheme.onSurfaceVariant, style = typography.bodyLarge)
                        if (page == 0) Text(stringResource(R.string.guide_badges),
                            Modifier.pageLine(pager, page, .26f).padding(top = 12.dp),
                            color = MaterialTheme.colorScheme.primary, style = typography.labelLarge)
                    }
                }
            }
            Row(Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = if (compact) 12.dp else 24.dp),
                horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                TextButton(onStart, Modifier.weight(1f, fill = false)) { Text(stringResource(R.string.guide_skip)) }
                GuideButton(if (pager.currentPage == 2) R.string.guide_setup else R.string.guide_next,
                    modifier = Modifier.widthIn(min = 152.dp, max = 184.dp)) {
                    if (!pager.isScrollInProgress) {
                        if (pager.currentPage == 2) onStart()
                        else scope.launch { pager.animateScrollToPage(pager.currentPage + 1, animationSpec = settle) }
                    }
                }
            }
        }
    }
}
