package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.*
import androidx.compose.ui.geometry.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.*
import androidx.compose.ui.layout.*
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import kotlin.math.abs
import kotlin.math.ceil

private class Viewport { var coordinates: LayoutCoordinates? = null }
private const val chunkSize = 64

@Composable
internal fun TokenFlow(tokens: List<Token>, chars: Boolean, selection: MutableState<Set<Int>>, runs: List<Run>) {
    val c = MaterialTheme.colorScheme
    val bounds = remember(tokens) { mutableMapOf<Int, Rect>() }
    val single by rememberUpdatedState(runs.singleOrNull())
    val haptic = LocalHapticFeedback.current
    val band = remember(tokens, runs) { BooleanArray(tokens.size).apply {
        var n = 0
        for ((i, token) in tokens.withIndex()) {
            while (n < runs.size && runs[n].end <= token.start) n++
            if (n == runs.size) break
            this[i] = token.start >= runs[n].start && '\n' !in token.value
        }
    } }
    // One shared gesture plane spans the visible chunks. Drop coordinates on lazy disposal.
    val viewport = remember { Viewport() }
    LazyColumn(
        modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp)
            .onGloballyPositioned { viewport.coordinates = it }
            .pointerInput(tokens) {
                val tolerance = 3.dp.toPx()
                fun hit(p: Offset): Int? {
                    for ((index, rect) in bounds) {
                        if (p.y >= rect.top - tolerance && p.y <= rect.bottom + tolerance &&
                            p.x >= rect.left - tolerance && p.x <= rect.right + tolerance) return index
                    }
                    return null
                }
                fun handle(i: Int, start: Boolean): Offset? = bounds[i]?.let {
                    Offset(if (start) it.left else it.right, it.bottom + 14.dp.toPx())
                }
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                    val origin = down.position
                    val run = single
                    val start = run?.let { handle(it.first, true) }
                    val end = run?.let { handle(it.last, false) }
                    val radius = 24.dp.toPx()
                    val ds = start?.minus(origin)?.getDistance() ?: Float.MAX_VALUE
                    val de = end?.minus(origin)?.getDistance() ?: Float.MAX_VALUE
                    val adjusting = run != null && minOf(ds, de) <= radius
                    val anchor = if (adjusting) {
                        if (ds < de) run!!.last else run!!.first
                    } else hit(origin) ?: return@awaitEachGesture
                    val base = if (adjusting) emptySet() else selection.value
                    val remove = anchor in base
                    var last = origin
                    var range = adjusting
                    val painted = mutableSetOf<Int>()
                    var previous: Int? = null
                    fun paint(p: Offset) {
                        val i = hit(p) ?: if (range) bounds.minByOrNull { (_, rect) ->
                            val dx = p.x - p.x.coerceIn(rect.left, rect.right)
                            val dy = p.y - p.y.coerceIn(rect.top, rect.bottom)
                            dx * dx + dy * dy
                        }?.key ?: return else return
                        if (previous == i) return
                        previous = i
                        val affected = if (range) {
                            (minOf(anchor, i)..maxOf(anchor, i)).filter { tokens[it].selectable }
                        } else {
                            if (!painted.add(i)) return
                            painted
                        }
                        selection.value = if (remove) base - affected else base + affected
                    }
                    if (!adjusting) {
                        val swipe = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
                            while (true) {
                                val pointer = awaitPointerEvent(PointerEventPass.Initial).changes.singleOrNull()
                                    ?: return@withTimeoutOrNull false
                                if (!pointer.pressed || pointer.isConsumed) return@withTimeoutOrNull false
                                val delta = pointer.position - origin
                                if (abs(delta.y) > 12.dp.toPx()) return@withTimeoutOrNull false
                                if (abs(delta.x) > 10.dp.toPx()) {
                                    pointer.consume()
                                    break
                                }
                            }
                            true
                        }
                        if (swipe == false) return@awaitEachGesture
                        range = swipe == null
                        if (range) haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                        paint(origin)
                    } else down.consume()
                    while (true) {
                        val pointer = awaitPointerEvent(PointerEventPass.Initial).changes.singleOrNull() ?: break
                        if (pointer.isConsumed || pointer.id != down.id) break
                        pointer.consume()
                        val p = pointer.position
                        if (range) paint(if (adjusting) p - Offset(0f, 24.dp.toPx()) else p)
                        else {
                            val steps = ceil((p - last).getDistance() / 12.dp.toPx()).toInt().coerceAtLeast(1)
                            for (step in 1..steps) paint(last + (p - last) * (step.toFloat() / steps))
                        }
                        last = p
                        if (!pointer.pressed) break
                    }
                }
            },
        contentPadding = PaddingValues(top = 4.dp, bottom = 264.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        items((tokens.size + chunkSize - 1) / chunkSize) { chunk ->
            val start = chunk * chunkSize
            val endExclusive = minOf(start + chunkSize, tokens.size)
            DisposableEffect(start, endExclusive, bounds) {
                onDispose { for (index in start until endExclusive) bounds.remove(index) }
            }
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp)) {
                for (index in start until endExclusive) {
                    val token = tokens[index]
                    if (token.blank) {
                        if ('\n' in token.value) Spacer(Modifier.fillMaxWidth().height(
                            ((token.value.count { it == '\n' } - 1).coerceAtMost(2) * 12).dp))
                        continue
                    }
                    val marked = band[index]
                    val left = marked && band.getOrNull(index - 1) == true
                    val right = marked && band.getOrNull(index + 1) == true
                    val first = single?.first == index
                    val last = single?.last == index
                    val l = if (left) 0.dp else 10.dp
                    val r = if (right) 0.dp else 10.dp
                    val bg = when {
                        marked -> c.primary
                        token.selectable -> c.surfaceContainer
                        else -> Color.Transparent
                    }
                    val selected = index in selection.value
                    val target = if (!token.selectable) Modifier else Modifier.onGloballyPositioned { child ->
                        val parent = viewport.coordinates
                        if (parent != null && parent.isAttached) {
                            val position = parent.localPositionOf(child, Offset.Zero)
                            bounds[index] = Rect(position, child.size.toSize())
                        }
                    }.semantics { this.selected = selected }.clickable(role = Role.Button) {
                        // Several taps may arrive before the next composition.
                        val current = selection.value
                        selection.value = if (index in current) current - index else current + index
                    }
                    Box(Modifier.height(40.dp).widthIn(min = if (chars) 40.dp else 14.dp)
                        .zIndex(if (first || last) 1f else 0f).drawBehind {
                            if (left && bounds[index]?.left != 0f) {
                                drawRect(c.primary, Offset(-6.dp.toPx(), 0f), Size(7.dp.toPx(), size.height))
                                drawRect(c.onPrimary.copy(.34f), Offset(-3.dp.toPx(), 10.dp.toPx()), Size(1.dp.toPx(), 20.dp.toPx()))
                            }
                        }.drawWithContent {
                            drawContent()
                            fun knob(x: Float) {
                                drawLine(c.primary, Offset(x, size.height - 2.dp.toPx()), Offset(x, size.height + 14.dp.toPx()), 4.dp.toPx())
                                drawCircle(c.primary, 8.dp.toPx(), Offset(x, size.height + 14.dp.toPx()))
                            }
                            if (first) knob(0f)
                            if (last) knob(size.width)
                        }.clip(RoundedCornerShape(l, r, r, l)).background(bg).then(target)
                        .padding(horizontal = if (token.selectable) 10.dp else 0.dp), Alignment.Center) {
                        Text(token.value, fontSize = scaled(17f), lineHeight = 22.sp, maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            color = if (marked) c.onPrimary else if (token.selectable) c.onSurface else c.onSurfaceVariant)
                    }
                }
            }
        }
    }
}
