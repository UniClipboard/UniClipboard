package app.uniclipboard.engine

import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.graphics.Rect
import java.io.File
import kotlin.math.roundToInt

// Match the mobile preview exporter. File MIME is often application/octet-stream.
internal fun supportsFilePreview(name: String, mime: String) =
    when (name.substringAfterLast('.', "").lowercase()) {
        "png", "jpg", "jpeg", "heic", "heif" -> true
        else -> systemPreviewMime(name) != null || mime == "image/heic" || mime == "image/heif"
    }

// The grid fits the whole image. The list crops a square 52 dp icon. Decode
// directly at preview size; the detail pane reads the original independently.
internal fun decodeThumbnail(file: File, layout: Layout, density: Float, detail: Boolean = false,
                             expectedMime: String? = null): Bitmap {
    require(layout != Layout.Compact)
    return ImageDecoder.decodeBitmap(ImageDecoder.createSource(file)) { decoder, info, _ ->
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        val width = info.size.width
        val height = info.size.height
        if (expectedMime != null) {
            require(info.mimeType == expectedMime && width > 0 && height > 0 && width <= 16_000_000 / height)
        }
        val grid = layout == Layout.Grid
        val edge = if (detail) 1024 else if (grid) 384 else (52 * density).roundToInt().coerceAtLeast(1)
        val source = if (grid) maxOf(width, height) else minOf(width, height)
        val scale = minOf(1.0, edge.toDouble() / source)
        val w = (width * scale).roundToInt().coerceAtLeast(1)
        val h = (height * scale).roundToInt().coerceAtLeast(1)
        if (scale < 1.0) decoder.setTargetSize(w, h)
        if (!grid && w != h) {
            val side = minOf(w, h)
            val x = (w - side) / 2
            val y = (h - side) / 2
            decoder.crop = Rect(x, y, x + side, y + side)
        }
    }
}
