package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.*
import androidx.compose.ui.graphics.*
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineBreak
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.net.toUri
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import kotlin.math.ceil

// React Native rounds the scaled type size up to device pixels before measuring.
@Composable
internal fun scaled(size: Float) = with(LocalDensity.current) { ceil(size.sp.toPx()).toSp() }

internal fun relative(res: android.content.res.Resources, timestamp: Long): String {
    val seconds = (System.currentTimeMillis() - timestamp) / 1000
    return when {
        seconds < 5 -> res.getString(R.string.now)
        seconds < 60 -> res.getString(R.string.seconds, seconds)
        seconds < 3600 -> res.getString(R.string.minutes, seconds / 60)
        seconds < 86400 -> res.getString(R.string.hours, seconds / 3600)
        seconds < 604800 -> res.getString(R.string.days, seconds / 86400)
        else -> Instant.ofEpochMilli(timestamp).atZone(ZoneId.systemDefault()).let { "${it.monthValue}/${it.dayOfMonth}" }
    }
}

internal fun Entry.byteLabel(): String = if (bytes < 1024) "$bytes.0 B"
    else String.format(Locale.ROOT, "%.1f KB", bytes / 1024.0)

internal fun Preview.domain(): String? {
    val url = text.trim()
    if (url.any { it.isWhitespace() } || !(url.startsWith("https://") || url.startsWith("http://"))) return null
    return url.toUri().host?.removePrefix("www.")
}

internal fun Entry.label(preview: Preview) = label(preview.domain())

private fun Entry.label(domain: String?) = when {
    file -> R.string.file
    image -> R.string.image
    domain != null -> R.string.link
    else -> R.string.text
}

internal enum class Layout(val title: Int, val icon: String) {
    ListView(R.string.list, "list-outline"), Compact(R.string.compact, "reorder-four-outline"), Grid(R.string.grid, "grid-outline")
}

@OptIn(ExperimentalFoundationApi::class)
internal data class HistoryCardState(val row: Entry, val preview: Preview, val latest: Boolean,
                                    val layout: Layout, val copied: Boolean, val selected: Boolean?)

@Composable
internal fun HistoryCard(
    state: HistoryCardState, delete: () -> Unit, open: () -> Unit, copy: () -> Unit, hold: () -> Unit,
    modifier: Modifier = Modifier
) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val (row, preview, latest, layout, copied, selected) = state
    val grid = layout == Layout.Grid
    val shape = remember(grid, latest) {
        when {
            grid -> RoundedCornerShape(12.dp)
            latest -> RoundedCornerShape(20.dp, 20.dp, 4.dp, 4.dp)
            else -> RoundedCornerShape(4.dp)
        }
    }
    val c = MaterialTheme.colorScheme
    val interaction = if (selected != null) {
        // A horizontal drag ending inside a wide row must not count as a checkbox click.
        Modifier.pointerInput(Unit) {
            detectHorizontalDragGestures { change, _ -> change.consume() }
        }.toggleable(value = selected, role = Role.Checkbox) { open() }
    } else Modifier.semantics {
        customActions = listOf(CustomAccessibilityAction(res.getString(R.string.copy)) { copy(); true }) +
            if (grid) emptyList() else listOf(CustomAccessibilityAction(res.getString(R.string.delete)) { delete(); true })
    }.combinedClickable(onClick = open, onDoubleClick = copy, onLongClick = hold,
        onLongClickLabel = res.getString(R.string.more_actions), role = Role.Button)
    // The shadow layer already clips the grid. Avoid a second graphics layer per card.
    val frame = if (grid) Modifier.aspectRatio(1f).shadow(1.dp, shape, clip = true)
        else Modifier.fillMaxWidth().clip(shape)
    val body: @Composable () -> Unit = {
        val border = if (grid && selected == true) Modifier.border(2.dp, c.primary, shape) else Modifier
        Box(Modifier.then(border).background(if (!grid && selected == true) c.primaryContainer else c.surfaceContainerLow)
            .then(interaction).then(if (grid && selected == true) Modifier.padding(2.dp) else Modifier)) {
            if (grid) {
                GridBody(row, preview, latest)
                if (selected != null) Box(Modifier.padding(8.dp).background(c.surfaceContainerLowest, CircleShape)) {
                    SelectionIcon(selected)
                }
            } else ListBody(row, preview, layout == Layout.Compact, selected, copied && selected == null)
            if (grid) androidx.compose.animation.AnimatedVisibility(copied && selected == null,
                modifier = Modifier.align(Alignment.TopEnd).padding(8.dp),
                enter = fadeIn(motion.fastEffectsSpec()), exit = fadeOut(motion.fastEffectsSpec())) {
                Row(Modifier.background(c.primary, CircleShape).height(24.dp).padding(start = 6.dp, end = 8.dp)
                    .semantics { liveRegion = LiveRegionMode.Polite },
                    horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Glyph("checkmark", 14, c.onPrimary)
                    Text(res.getString(R.string.copied), color = c.onPrimary, style = MaterialTheme.typography.labelMedium)
                }
            }
        }
    }
    Box(modifier.then(frame)) {
        if (!grid && selected == null) SwipeRow(copy, delete, body) else body()
    }
}

@Composable
private fun SelectionIcon(checked: Boolean) {
    val c = MaterialTheme.colorScheme
    Glyph(if (checked) "checkmark-circle" else "ellipse-outline", 24, if (checked) c.primary else c.onSurfaceVariant)
}

// A text preview arriving after subscription usually leaves both header labels unchanged.
@Composable
private fun GridHeader(label: String, time: String, overlay: Boolean) {
    val c = MaterialTheme.colorScheme
    val style = LocalTextStyle.current.copy(fontSize = scaled(11f), lineHeight = 16.sp)
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        BasicText(label, Modifier.weight(1f).padding(end = 4.dp),
            style = style.copy(color = if (overlay) Color.White else c.onSurfaceVariant,
                fontWeight = if (overlay) FontWeight.Medium else FontWeight.Normal),
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        BasicText(time, style = style.copy(color = if (overlay) Color.White.copy(.8f) else c.outline),
            maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun GridBody(row: Entry, preview: Preview, latest: Boolean) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val domain = remember(preview.text) { preview.domain() }
    val showImage = row.image || preview.bitmap != null
    val overlay = showImage || domain != null
    val text = remember(preview.text) { preview.text.trim() }
    Box(Modifier.fillMaxSize()) {
        if (showImage) Picture(preview)
        if (domain != null) LinkBackground(domain)
        val padding = if (overlay) 10.dp else 12.dp
        Column(Modifier.fillMaxSize().padding(padding)) {
            GridHeader(res.getString(row.label(domain)), relative(res, row.time), overlay)
            when {
                domain != null -> {
                    Spacer(Modifier.weight(1f))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(16.dp).background(Color.White.copy(.92f), RoundedCornerShape(4.dp)),
                            contentAlignment = Alignment.Center) {
                            Text(domain.take(1).uppercase(), fontSize = 9.sp, lineHeight = 11.sp,
                                fontWeight = FontWeight.ExtraBold, color = domainColors(domain).first())
                        }
                        Text(domain, Modifier.weight(1f).padding(start = 6.dp), color = Color.White.copy(.8f),
                            fontSize = scaled(10f), lineHeight = 14.sp, maxLines = 1)
                    }
                    Text(text.substringAfter("://"), Modifier.padding(top = 5.dp, bottom = 1.dp),
                        fontWeight = FontWeight.SemiBold, color = Color.White, fontSize = scaled(12.5f), letterSpacing = 0.sp,
                        lineHeight = 17.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                row.file && preview.bitmap == null -> {
                    Box(Modifier.weight(1f).fillMaxWidth(), Alignment.Center) { DocumentIcon(text) }
                    Text(row.byteLabel(), color = c.onSurfaceVariant, fontSize = 11.sp, lineHeight = 16.sp)
                }
                showImage -> {
                    Spacer(Modifier.weight(1f))
                    if (row.file) Text(text, color = Color.White, style = MaterialTheme.typography.labelMedium,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                text.isEmpty() -> Spacer(Modifier.weight(1f))
                text.length <= 26 -> Box(Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                    Text(text, fontSize = scaled(17f), lineHeight = 24.sp, fontWeight = FontWeight.SemiBold,
                        letterSpacing = .2.sp, maxLines = 4, overflow = TextOverflow.Ellipsis)
                }
                else -> Box(Modifier.weight(1f).padding(top = 8.dp, bottom = 6.dp)) {
                    Text(text.take(400), Modifier.offset(y = .5.dp), fontSize = scaled(13f), lineHeight = 18.5.sp,
                        style = LocalTextStyle.current.copy(lineBreak = LineBreak.Paragraph))
                    Box(Modifier.fillMaxWidth().height(22.dp).align(Alignment.BottomCenter)
                        .background(Brush.verticalGradient(listOf(Color.Transparent, c.surfaceContainerLow))))
                }
            }
            if (latest) Box(Modifier.align(Alignment.End).offset(y = if (row.file && !showImage) (-10).dp else 0.dp).size(6.dp)
                .background(if (overlay) Color.White else c.primary, CircleShape))
        }
    }
}

@Composable
private fun BoxScope.Picture(preview: Preview) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val bitmap = preview.bitmap
    val frame = Modifier.matchParentSize().drawWithCache {
        // Fit leaves the background visible whenever the aspect ratios differ.
        val covered = bitmap != null && !bitmap.hasAlpha() &&
            bitmap.width * size.height == bitmap.height * size.width
        val checks = if (covered) null else checkerPattern(16.dp.toPx())
        val top = 36.dp.roundToPx().toFloat().coerceAtMost(size.height)
        val bottom = 28.dp.roundToPx().toFloat().coerceAtMost(size.height)
        val header = Brush.verticalGradient(listOf(Color.Black.copy(.45f), Color.Transparent), endY = top)
        val footer = Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(.35f)),
            startY = size.height - bottom, endY = size.height)
        onDrawWithContent {
            if (checks != null) {
                drawRect(Color(0x40A6A6A6))
                drawRect(checks)
            }
            drawContent()
            drawRect(header, size = Size(size.width, top))
            drawRect(footer, Offset(0f, size.height - bottom), Size(size.width, bottom))
        }
    }
    if (bitmap == null) Spacer(frame)
    else Image(remember(bitmap) { bitmap.asImageBitmap() }, res.getString(R.string.image_preview),
        frame, alignment = Alignment { size, space, _ ->
            androidx.compose.ui.unit.IntOffset((space.width - size.width) / 2, (space.height - size.height) / 2)
        }, contentScale = ContentScale.Fit)
}

// Share one small two-by-two tile. Scale the shader rather than rounding the
// cell size, so the grid stays aligned even at fractional display densities.
private val checkerTile by lazy {
    val tile = ImageBitmap(96, 96)
    val paint = Paint().apply { color = Color(0x40D9D9D9) }
    Canvas(tile).apply {
        drawRect(0f, 0f, 48f, 48f, paint)
        drawRect(48f, 48f, 96f, 96f, paint)
    }
    tile
}

private fun checkerPattern(step: Float): Brush {
    val scale = 2 * step / checkerTile.width
    val shader = ImageShader(checkerTile, TileMode.Repeated, TileMode.Repeated)
    shader.setLocalMatrix(android.graphics.Matrix().apply { setScale(scale, scale) })
    return ShaderBrush(shader)
}

// Mirror the unsigned 31-based hash and HSL stops in src/utils/domainColor.ts.
internal fun domainColors(domain: String): List<Color> {
    val hue = (domain.hashCode().toUInt() % 360u).toFloat()
    return listOf(Color.hsl(hue, .52f, .46f), Color.hsl((hue + 42) % 360, .56f, .36f))
}

@Composable
private fun BoxScope.LinkBackground(domain: String) {
    Box(Modifier.matchParentSize().background(Brush.linearGradient(domainColors(domain))))
    Box(Modifier.fillMaxWidth().height(36.dp)
        .background(Brush.verticalGradient(listOf(Color.Black.copy(.5f), Color.Transparent))))
    Box(Modifier.align(Alignment.BottomCenter).fillMaxWidth().fillMaxHeight(.62f)
        .background(Brush.verticalGradient(0f to Color.Transparent, .55f to Color.Black.copy(.5f),
            1f to Color.Black.copy(.78f))))
}

@Composable
private fun ListBody(row: Entry, preview: Preview, compact: Boolean, selected: Boolean?, copied: Boolean) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val link = preview.domain() != null
    val bitmap = preview.bitmap
    val label = if (row.image && !row.file) res.getString(R.string.image) else preview.text.substringAfter("://", preview.text)
    val bg = when { row.image -> Color(0xFFC4EFC6); link -> Color(0xFFD3E3FD); else -> c.primaryContainer }
    val fg = when { row.image -> Color(0xFF002107); link -> Color(0xFF041E49); else -> c.onPrimaryContainer }
    Row(Modifier.fillMaxWidth().heightIn(min = if (compact) 52.dp else 76.dp)
        .padding(horizontal = 16.dp, vertical = if (compact) 0.dp else 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
        val icon = when { row.file -> "document-outline"; row.image -> "image-outline"; link -> "link-outline"; else -> "text-outline" }
        if (selected != null) Box(Modifier.size(if (compact) 24.dp else 40.dp), Alignment.Center) {
            SelectionIcon(selected)
        } else if (compact) Glyph(icon, 20, fg) else Box(Modifier.size(40.dp).background(bg, RoundedCornerShape(12.dp)),
            contentAlignment = Alignment.Center) { Glyph(icon, 20, fg) }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(if (compact) label.replace('\n', ' ') else label, fontSize = 15.sp, lineHeight = 21.sp,
                maxLines = if (compact) 1 else 2, overflow = TextOverflow.Ellipsis)
            if (!compact && !row.text) Text(row.byteLabel(), style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
            if (!compact && copied) ListCopied()
            else if (!compact) Text("${res.getString(row.source)} · ${relative(res, row.time)}", style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
        }
        if (compact && copied) ListCopied()
        else if (compact) Text(relative(res, row.time), style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
        else if (bitmap != null) Image(bitmap.asImageBitmap(), res.getString(R.string.thumbnail), Modifier.size(52.dp)
            .clip(RoundedCornerShape(10.dp)), contentScale = ContentScale.Crop)
    }
}

@Composable
private fun ListCopied() {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    Row(Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Glyph("checkmark", 14, c.primary)
        Text(res.getString(R.string.copied), style = MaterialTheme.typography.labelMedium, color = c.primary)
    }
}
