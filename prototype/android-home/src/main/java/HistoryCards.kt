package app.uniclipboard.engine

import android.net.Uri
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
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
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import kotlin.math.ceil

// React Native rounds the scaled type size up to device pixels before measuring.
@Composable
internal fun scaled(size: Float) = with(LocalDensity.current) { ceil(size.sp.toPx()).toSp() }

internal fun relative(timestamp: Long): String {
    val seconds = (System.currentTimeMillis() - timestamp) / 1000
    return when {
        seconds < 5 -> "刚刚"
        seconds < 60 -> "${seconds}秒前"
        seconds < 3600 -> "${seconds / 60}分钟前"
        seconds < 86400 -> "${seconds / 3600}小时前"
        seconds < 604800 -> "${seconds / 86400}天前"
        else -> Instant.ofEpochMilli(timestamp).atZone(ZoneId.systemDefault()).let { "${it.monthValue}/${it.dayOfMonth}" }
    }
}

internal fun Entry.byteLabel(): String = if (bytes < 1024) "$bytes.0 B"
    else String.format(Locale.ROOT, "%.1f KB", bytes / 1024.0)

internal fun Preview.domain(): String? {
    val url = text.trim()
    if (url.any { it.isWhitespace() } || !(url.startsWith("https://") || url.startsWith("http://"))) return null
    return Uri.parse(url).host?.removePrefix("www.")
}

internal fun Entry.label(preview: Preview) = when {
    image -> "图片"
    preview.domain() != null -> "链接"
    else -> "文本"
}

internal enum class Layout(val title: String, val icon: String) {
    ListView("列表", "list-outline"), Compact("紧凑列表", "reorder-four-outline"), Grid("网格", "grid-outline")
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun HistoryCard(history: History, row: Entry, latest: Boolean, layout: Layout,
                         copied: Boolean, open: () -> Unit, copy: () -> Unit, hold: () -> Unit) {
    var preview by remember(row) { mutableStateOf(Preview()) }
    LaunchedEffect(row) {
        preview = runCatching { history.preview(row) }.getOrDefault(Preview("无法预览"))
    }
    val grid = layout == Layout.Grid
    val shape = when {
        grid -> RoundedCornerShape(12.dp)
        latest -> RoundedCornerShape(20.dp, 20.dp, 4.dp, 4.dp)
        else -> RoundedCornerShape(4.dp)
    }
    val c = MaterialTheme.colorScheme
    val interaction = Modifier.semantics {
        customActions = listOf(CustomAccessibilityAction("复制") { copy(); true })
    }.combinedClickable(onClick = open, onDoubleClick = copy, onLongClick = hold,
        onLongClickLabel = "更多操作", role = Role.Button)
    val frame = if (grid) Modifier.aspectRatio(1f).shadow(1.dp, shape) else Modifier.fillMaxWidth()
    Box(frame.clip(shape).background(c.surfaceContainerLow).then(interaction)) {
        if (grid) GridBody(row, preview, latest) else ListBody(row, preview, layout == Layout.Compact)
        if (copied) {
            Row(Modifier.align(Alignment.TopEnd).padding(8.dp).background(c.primary, CircleShape)
                .height(24.dp).padding(horizontal = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Glyph("checkmark", 14, c.onPrimary)
                Text(" 已复制", color = c.onPrimary, style = MaterialTheme.typography.labelMedium)
            }
        }
    }
}

@Composable
private fun GridBody(row: Entry, preview: Preview, latest: Boolean) {
    val c = MaterialTheme.colorScheme
    val domain = preview.domain()
    val overlay = row.image || domain != null
    val text = preview.text.trim()
    Box(Modifier.fillMaxSize()) {
        if (row.image) Picture(preview)
        if (domain != null) LinkBackground(domain)
        val padding = if (overlay) 10.dp else 12.dp
        Column(Modifier.fillMaxSize().padding(padding)) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text(row.label(preview), fontSize = scaled(11f), lineHeight = 16.sp,
                    color = if (overlay) Color.White else c.onSurfaceVariant,
                    fontWeight = if (overlay) FontWeight.Medium else FontWeight.Normal)
                Text(relative(row.time), fontSize = scaled(11f), lineHeight = 16.sp,
                    color = if (overlay) Color.White.copy(.8f) else c.outline)
            }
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
                row.image -> Spacer(Modifier.weight(1f))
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
            if (latest) Box(Modifier.align(Alignment.End).size(6.dp)
                .background(if (overlay) Color.White else c.primary, CircleShape))
        }
    }
}

@Composable
private fun BoxScope.Picture(preview: Preview) {
    Canvas(Modifier.matchParentSize()) {
        val step = 16.dp.toPx()
        drawRect(Color(0x40A6A6A6))
        for (i in 0..(size.width / step).toInt()) for (j in 0..(size.height / step).toInt()) {
            if ((i + j) % 2 == 0) drawRect(Color(0x40D9D9D9), Offset(i * step, j * step), Size(step, step))
        }
    }
    preview.bitmap?.let { Image(it.asImageBitmap(), "图片预览", Modifier.matchParentSize(),
        alignment = Alignment { size, space, _ -> androidx.compose.ui.unit.IntOffset(
            (space.width - size.width) / 2, (space.height - size.height) / 2) }, contentScale = ContentScale.Fit) }
    Box(Modifier.fillMaxWidth().height(36.dp)
        .background(Brush.verticalGradient(listOf(Color.Black.copy(.45f), Color.Transparent))))
    Box(Modifier.align(Alignment.BottomCenter).fillMaxWidth().height(28.dp)
        .background(Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(.35f)))))
}

// Mirror the unsigned 31-based hash and HSL stops in src/utils/domainColor.ts.
private fun domainColors(domain: String): List<Color> {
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
private fun ListBody(row: Entry, preview: Preview, compact: Boolean) {
    val c = MaterialTheme.colorScheme
    val link = preview.domain() != null
    val bitmap = preview.bitmap
    val label = if (row.image) "图片" else preview.text.substringAfter("://", preview.text)
    val bg = when { row.image -> Color(0xFFC4EFC6); link -> Color(0xFFD3E3FD); else -> c.primaryContainer }
    val fg = when { row.image -> Color(0xFF002107); link -> Color(0xFF041E49); else -> c.onPrimaryContainer }
    Row(Modifier.fillMaxWidth().heightIn(min = if (compact) 52.dp else 76.dp)
        .padding(horizontal = 16.dp, vertical = if (compact) 0.dp else 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
        val icon = when { row.image -> "image-outline"; link -> "link-outline"; else -> "text-outline" }
        if (compact) Glyph(icon, 20, fg) else Box(Modifier.size(40.dp).background(bg, RoundedCornerShape(12.dp)),
            contentAlignment = Alignment.Center) { Glyph(icon, 20, fg) }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(if (compact) label.replace('\n', ' ') else label, fontSize = 15.sp, lineHeight = 21.sp,
                maxLines = if (compact) 1 else 2, overflow = TextOverflow.Ellipsis)
            if (!compact && row.image) Text(row.byteLabel(), style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
            if (!compact) Text("本机 · ${relative(row.time)}", style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
        }
        if (compact) Text(relative(row.time), style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
        else if (bitmap != null) Image(bitmap.asImageBitmap(), "缩略图", Modifier.size(52.dp)
            .clip(RoundedCornerShape(10.dp)), contentScale = ContentScale.Crop)
    }
}
