package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.*

@Composable
private fun content(history: History, entry: Entry): Preview {
    var value by remember(entry) { mutableStateOf(Preview()) }
    LaunchedEffect(entry) {
        value = runCatching {
            if (entry.image) history.preview(entry) else Preview(history.fullText(entry))
        }.getOrDefault(Preview("无法读取详情"))
    }
    return value
}

private fun Preview.summary() = "${text.codePointCount(0, text.length)} 字符    ${text.lines().size} 行"

@Composable
internal fun Detail(history: History, entry: Entry, copied: Boolean, close: () -> Unit, copy: () -> Unit,
                    unavailable: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val preview = content(history, entry)
    val label = entry.label(preview)
    val bitmap = preview.bitmap
    var select by remember { mutableStateOf(false) }
    Box(Modifier.fillMaxSize().background(c.surface).statusBarsPadding().navigationBarsPadding()) {
        Column {
            Row(Modifier.fillMaxWidth().height(64.dp).padding(horizontal = 4.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Action("arrow-back", "返回", close)
                Text(label, Modifier.weight(1f).padding(start = 4.dp), style = MaterialTheme.typography.titleLarge)
                Action("ellipsis-vertical", "更多", unavailable)
            }
            Column(Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)
                .padding(bottom = 110.dp)) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(40.dp).background(c.surfaceContainerHighest, CircleShape), Alignment.Center) {
                        Glyph("phone-portrait-outline", 20)
                    }
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text("本机", style = MaterialTheme.typography.titleMedium)
                        Text("${relative(entry.time)} · ${entry.byteLabel()}", style = MaterialTheme.typography.bodyMedium,
                            color = c.onSurfaceVariant)
                    }
                    Row(Modifier.height(32.dp).background(c.primaryContainer, RoundedCornerShape(8.dp))
                        .padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically) {
                        Glyph(if (entry.image) "image-outline" else "text-outline", 16, c.onPrimaryContainer)
                        Text(" $label", color = c.onPrimaryContainer, style = MaterialTheme.typography.labelLarge)
                    }
                }
                Spacer(Modifier.height(12.dp))
                val panel = Modifier.fillMaxWidth().clip(RoundedCornerShape(20.dp)).background(c.surfaceContainerLow)
                if (bitmap != null) {
                    Image(bitmap.asImageBitmap(), "图片", panel.aspectRatio(bitmap.width.toFloat() / bitmap.height))
                    Row(Modifier.fillMaxWidth().padding(top = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for ((key, value) in listOf("尺寸" to "${bitmap.width} × ${bitmap.height}", "格式" to "PNG",
                            "大小" to entry.byteLabel())) {
                            Column(Modifier.weight(1f).background(c.surfaceContainerLow, RoundedCornerShape(12.dp)).padding(12.dp)) {
                                Text(key, style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                                Text(value, style = MaterialTheme.typography.labelLarge)
                            }
                        }
                    }
                } else {
                    Box(panel.padding(20.dp)) {
                        if (select) SelectionContainer { Text(preview.text, lineHeight = 26.sp) }
                        else Text(preview.text, lineHeight = 26.sp)
                    }
                    Text(preview.summary(), Modifier.padding(start = 4.dp, top = 12.dp),
                        style = MaterialTheme.typography.bodySmall, color = c.onSurfaceVariant)
                }
            }
        }
        Row(Modifier.align(Alignment.BottomCenter).padding(bottom = 32.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Surface(shape = CircleShape, shadowElevation = 3.dp, color = c.surfaceContainerHigh) {
                Row(Modifier.height(64.dp).padding(horizontal = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (entry.image) Action("download-outline", "保存", unavailable)
                    else Action("text-outline", "选择文本") { select = !select }
                    Action("paper-plane-outline", "发送到", unavailable)
                    Action("share-outline", "分享", unavailable)
                }
            }
            Surface(copy, Modifier.height(64.dp), shape = RoundedCornerShape(20.dp), color = c.primary,
                shadowElevation = 3.dp) {
                Row(Modifier.padding(start = 20.dp, end = 24.dp), horizontalArrangement = Arrangement.spacedBy(10.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Glyph(if (copied) "checkmark" else "copy-outline", 22)
                    Text("复制", style = MaterialTheme.typography.titleMedium)
                }
            }
        }
    }
}

@Composable
internal fun ContextOverlay(history: History, row: Entry, close: () -> Unit, detail: () -> Unit, copy: () -> Unit,
                            unavailable: () -> Unit) {
    val preview = content(history, row)
    val c = MaterialTheme.colorScheme
    Box(Modifier.fillMaxSize().background(Color.Black.copy(.44f))
        .clickable(interactionSource = null, indication = null, onClick = close).statusBarsPadding().navigationBarsPadding().padding(horizontal = 16.dp)) {
        Row(Modifier.fillMaxWidth().padding(top = 7.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Surface(color = c.surfaceContainerHigh, shape = CircleShape, shadowElevation = 6.dp) {
                Row(Modifier.height(38.dp).padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Glyph("laptop-outline", 16)
                    Text("  本机 · ${relative(row.time)}  ", fontSize = 12.sp)
                    Text("#builtin:" + when (row.label(preview)) { "图片" -> "image"; "链接" -> "link"; else -> "text" },
                        Modifier.background(c.surfaceContainerHighest, CircleShape).padding(horizontal = 8.dp),
                        fontWeight = FontWeight.SemiBold, fontSize = 11.sp)
                }
            }
            Spacer(Modifier.weight(1f))
            for (icon in listOf("pin-outline", "close")) {
                Surface(if (icon == "close") close else unavailable, Modifier.size(38.dp),
                    color = c.surfaceContainerHigh, shape = CircleShape, shadowElevation = 6.dp) {
                    Box(contentAlignment = Alignment.Center) { Glyph(icon, 18) }
                }
            }
        }
        Surface(detail, Modifier.align(Alignment.Center).offset(y = (-44).dp).padding(horizontal = 2.dp),
            shape = RoundedCornerShape(20.dp), color = c.surfaceContainerLow, shadowElevation = 10.dp) {
            Column(Modifier.fillMaxWidth()) {
                Box(Modifier.align(Alignment.CenterHorizontally).padding(vertical = 8.dp).size(36.dp, 4.dp)
                    .background(c.outline, CircleShape))
                val bitmap = preview.bitmap
                if (bitmap == null) Text(preview.text, Modifier.padding(horizontal = 16.dp).padding(bottom = 12.dp),
                    lineHeight = 22.sp, maxLines = 6)
                else Image(bitmap.asImageBitmap(), "图片", Modifier.fillMaxWidth().heightIn(max = 240.dp))
                HorizontalDivider()
                Row(Modifier.padding(horizontal = 14.dp).height(42.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(if (row.image) row.byteLabel() else preview.summary(), Modifier.weight(1f),
                        style = MaterialTheme.typography.bodySmall)
                    Text("查看详情", style = MaterialTheme.typography.labelMedium, color = c.primary)
                    Glyph("chevron-forward", 16, c.primary)
                }
            }
        }
        Surface(Modifier.align(Alignment.BottomCenter).padding(bottom = 16.dp), color = c.surfaceContainerHigh,
            shape = RoundedCornerShape(32.dp), shadowElevation = 6.dp) {
            Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for ((icon, label) in listOf("copy-outline" to "复制", "paper-plane-outline" to "发送到")) {
                        Surface(if (label == "复制") copy else unavailable, Modifier.weight(1f).height(46.dp),
                            color = if (label == "复制") c.primary else c.primaryContainer, shape = CircleShape) {
                            Row(horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                                Glyph(icon, 18)
                                Text("  $label", style = MaterialTheme.typography.labelLarge)
                            }
                        }
                    }
                    for (delete in listOf(false, true)) {
                        Surface(unavailable, Modifier.size(46.dp), shape = RoundedCornerShape(16.dp),
                            color = if (delete) c.errorContainer else c.surfaceContainerLow) {
                            Box(contentAlignment = Alignment.Center) {
                                Glyph(if (delete) "trash-outline" else "ellipsis-horizontal", 18)
                            }
                        }
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    for ((icon, title) in listOf("text-outline" to "选择文本", "checkmark-circle-outline" to "选择",
                        "clipboard-outline" to "复制为纯文本")) {
                        Surface(if (title == "复制为纯文本" && !row.image) copy else unavailable,
                            Modifier.weight(4f + title.length).height(36.dp), shape = RoundedCornerShape(12.dp),
                            color = c.surfaceContainerLow, border = BorderStroke(1.dp, c.outlineVariant)) {
                            Row(horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                                Glyph(icon, 16)
                                Text(" $title", fontSize = 12.sp, maxLines = 1)
                            }
                        }
                    }
                    IconButton(unavailable, Modifier.size(36.dp)) { Glyph("share-outline", 16) }
                }
            }
        }
    }
}
