package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.*
import androidx.compose.ui.graphics.*
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import java.time.*
import java.time.format.DateTimeFormatter

internal fun extension(name: String): String {
    val i = name.lastIndexOf('.')
    if (i <= 0) return ""
    return name.substring(i + 1).takeIf { it.matches(Regex("[a-zA-Z0-9]{1,5}")) }.orEmpty().uppercase()
}

// Expo utils/fileTypeColor.ts
private fun ink(type: String) = when (type.lowercase()) {
    "pdf" -> Color(0xFFE0383E)
    "doc", "docx", "rtf", "pages", "odt" -> Color(0xFF2B7CD3)
    "xls", "xlsx", "csv", "numbers", "ods" -> Color(0xFF217346)
    "ppt", "pptx", "key", "odp" -> Color(0xFFD24726)
    "zip", "rar", "7z", "tar", "gz", "bz2", "xz" -> Color(0xFF8E6E53)
    "mp4", "mov", "mkv", "avi", "webm", "m4v" -> Color(0xFFAF52DE)
    "mp3", "wav", "flac", "aac", "m4a", "ogg" -> Color(0xFFFF2D55)
    "png", "jpg", "jpeg", "gif", "webp", "heic", "svg", "bmp" -> Color(0xFF34C759)
    "js", "ts", "tsx", "jsx", "py", "rs", "go", "java", "kt", "swift", "c", "cpp", "h" -> Color(0xFF5856D6)
    "json", "xml", "yml", "yaml", "toml", "md", "txt", "log", "sh" -> Color(0xFF5AC8FA)
    else -> Color(0xFFFF9500)
}

@Composable
internal fun DocumentIcon(name: String) {
    val type = extension(name)
    val c = MaterialTheme.colorScheme
    Column(Modifier.size(94.dp, 112.dp).background(c.surfaceContainerLowest, RoundedCornerShape(6.dp))
        .border(Dp.Hairline, c.outlineVariant, RoundedCornerShape(6.dp))
        .drawBehindFold(c.surfaceContainerHighest).padding(7.dp), horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterVertically)) {
        Text(type.ifEmpty { "FILE" }, Modifier.background(ink(type), RoundedCornerShape(6.dp)).padding(8.dp, 3.dp),
            color = Color.White, fontWeight = FontWeight.Bold, fontSize = 11.sp, lineHeight = 14.sp)
        Text(if (type.isEmpty()) name else name.substringBeforeLast('.'), fontSize = 10.sp, lineHeight = 14.sp,
            maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}

private fun Modifier.drawBehindFold(color: Color) = drawBehind {
    val edge = 18.dp.toPx()
    drawPath(Path().apply {
        moveTo(size.width - edge, 0f)
        lineTo(size.width, edge)
        lineTo(size.width - edge, edge)
        close()
    }, color)
}

@Composable
internal fun DocumentDetail(modifier: Modifier, entry: Entry, preview: Preview) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val name = preview.text
    val type = extension(name)
    val time = Instant.ofEpochMilli(entry.time).atZone(ZoneId.systemDefault())
        .format(DateTimeFormatter.ofPattern("yyyy/MM/dd HH:mm:ss"))
    Column(modifier.padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        val bitmap = preview.bitmap
        if (bitmap != null) Image(bitmap.asImageBitmap(), res.getString(R.string.image), Modifier.heightIn(max = 200.dp))
        else Box(Modifier.size(88.dp, 108.dp).background(ink(type), RoundedCornerShape(14.dp)).padding(14.dp),
            Alignment.BottomCenter) {
            Text(type.ifEmpty { "FILE" }, fontSize = 18.sp, fontWeight = FontWeight.Bold, color = Color.White)
        }
        Text(name, style = MaterialTheme.typography.titleLarge, maxLines = 3, overflow = TextOverflow.Ellipsis)
        Text(entry.byteLabel(), style = MaterialTheme.typography.bodyMedium)
    }
    Spacer(Modifier.height(12.dp))
    Column(modifier) {
        for ((label, value) in listOf(res.getString(R.string.filename) to name, res.getString(R.string.kind) to type.ifEmpty { res.getString(R.string.file) },
            res.getString(R.string.availability) to (if (entry.available) res.getString(R.string.downloaded) else res.getString(R.string.unavailable)), res.getString(R.string.time) to time)) {
            if (label != res.getString(R.string.filename)) HorizontalDivider()
            Row(Modifier.fillMaxWidth().padding(20.dp, 12.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
                Text(value, Modifier.widthIn(max = 180.dp), maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelLarge)
            }
        }
    }
}
