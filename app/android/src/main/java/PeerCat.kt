package app.uniclipboard.engine

import androidx.compose.foundation.Canvas
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.*
import androidx.compose.ui.graphics.Color
import java.security.MessageDigest

// Pixel coordinates and feature order from Expo pairing/FingerprintCatSvg.tsx.
private val palette = mapOf(
    'c' to Color(0xffe8a45c),
    'd' to Color(0xffc9803a),
    'i' to Color(0xff2a2330),
    'p' to Color(0xfff4a6b7),
    'w' to Color(0xffffffff),
    'y' to Color(0xfff5c518),
    'r' to Color(0xffe5484d),
    'b' to Color(0xff3e7bfa),
    'v' to Color(0xff8e4ec6),
    'k' to Color(0xff4f4a56),
    'l' to Color(0xff39343f),
    'q' to Color(0xffd9d6d2),
    's' to Color(0xffb9bdc8),
    't' to Color(0xff777e8b),
    'a' to Color(0xffeed6ae),
    'h' to Color(0xffb08b63),
    'n' to Color(0xff6b4a3c),
)

internal fun catPixels(fingerprint: String, deviceId: String = ""): CharArray {
    val fp = fingerprint.filterNot(Char::isWhitespace)
    val input = when {
        fp.matches(Regex("[0-9a-fA-F]{32}")) ->
            "unic/fingerprint-cat/v1\u0000".toByteArray() + fp.chunked(2).map { it.toInt(16).toByte() }.toByteArray()
        deviceId.isNotBlank() -> ("unic/local-device-avatar-cat/v1\u0000" + deviceId.trim()).toByteArray()
        else -> return charArrayOf()
    }
    val hash = MessageDigest.getInstance("SHA-256").digest(input)
    val face = hash[0].toInt()
    val ears = (face shr 6) and 3
    val eyes = (face shr 4) and 3
    val mouthShape = (face shr 2) and 3
    val tail = face and 3
    val body = hash[1].toInt()
    val accessory = (body shr 6) and 3
    val coat = ((body shr 4) and 3) or ((body and 8) shr 1)
    val grid = CharArray(360)
    fun px(x: Int, y: Int, ink: Char) { grid[y * 20 + x] = ink }
    fun rect(x: Int, y: Int, w: Int, h: Int, ink: Char) {
        for (j in y until y + h) for (i in x until x + w) px(i, j, ink)
    }
    fun mirror(x: Int, y: Int, w: Int, h: Int, ink: Char) {
        rect(x, y, w, h, ink)
        rect(20 - x - w, y, w, h, ink)
    }
    // Tail
    if (tail == 0) {
        rect(16, 5, 2, 12, 'c')
        rect(15, 15, 1, 2, 'c')
    } else if (tail == 1) {
        rect(15, 14, 5, 2, 'c')
    } else if (tail == 2) {
        rect(15, 15, 4, 2, 'c')
        rect(18, 11, 2, 5, 'c')
        rect(16, 11, 3, 2, 'c')
    } else {
        rect(15, 15, 2, 2, 'c')
    }

    // Body & head
    rect(5, 12, 10, 6, 'c')
    rect(5, 17, 10, 1, 'd')
    rect(4, 4, 12, 8, 'c')

    // Ears
    if (ears == 0) {
        mirror(4, 3, 4, 1, 'c')
        mirror(4, 2, 3, 1, 'c')
        mirror(4, 1, 2, 1, 'c')
        mirror(4, 0, 1, 1, 'c')
        mirror(5, 2, 1, 2, 'p')
    } else if (ears == 1) {
        mirror(5, 0, 2, 1, 'c')
        mirror(4, 1, 4, 3, 'c')
        mirror(5, 2, 2, 1, 'p')
    } else if (ears == 2) {
        mirror(4, 3, 4, 1, 'c')
        mirror(3, 2, 5, 1, 'c')
        mirror(2, 1, 3, 1, 'c')
        mirror(2, 2, 1, 1, 'c')
        mirror(5, 2, 1, 1, 'p')
    } else {
        mirror(4, 0, 1, 1, 'c')
        mirror(6, 0, 1, 1, 'c')
        mirror(4, 1, 4, 3, 'c')
        mirror(5, 2, 2, 1, 'p')
    }
    for (i in grid.indices) {
        val x = i % 20
        val y = i / 20
        if (grid[i] !in "cd") continue
        grid[i] = when {
            coat == 7 && (y < 4 || x >= 16 || (x == 15 && y >= 12) || y >= 16) -> 'n'
            grid[i] == 'c' -> "kckwsaka"[coat]
            else -> "ldlqthlh"[coat]
        }
    }
    if (coat == 1) {
        rect(6, 4, 8, 2, 'd')
        rect(5, 14, 10, 1, 'd')
        rect(5, 16, 10, 1, 'd')
    } else if (coat == 2) {
        rect(4, 9, 12, 3, 'w')
        rect(6, 14, 8, 3, 'w')
    } else if (coat == 3) {
        rect(4, 4, 5, 5, 'k')
        rect(11, 14, 4, 4, 'k')
        rect(11, 4, 5, 5, 'c')
        rect(5, 12, 4, 6, 'c')
    } else if (coat == 4) {
        rect(4, 4, 3, 2, 't')
        rect(13, 4, 3, 2, 't')
        mirror(5, 14, 3, 2, 't')
    } else if (coat == 6) {
        rect(4, 4, 5, 2, 'c')
        rect(13, 9, 3, 3, 'c')
        rect(5, 12, 4, 6, 'c')
        rect(12, 15, 3, 3, 'c')
    } else if (coat == 7) {
        rect(5, 5, 10, 7, 'n')
    }

    val darkMouth = coat == 0 || coat == 6 || coat == 7
    val darkEyes = darkMouth || coat == 2
    val leftEye = if (darkEyes || coat == 3) 'w' else 'i'
    val rightEye = if (darkEyes) 'w' else 'i'
    val mouth = if (darkMouth) 'w' else 'i'
    fun eyeOpen(x: Int, ink: Char) {
        rect(x, 6, 2, 3, ink)
        px(x, 6, if (ink == 'w') 'i' else 'w')
    }
    fun eyeClosed(x: Int, ink: Char) {
        px(x - 1, 6, ink)
        px(x, 7, ink)
        px(x + 1, 7, ink)
        px(x + 2, 6, ink)
    }
    if (eyes == 0) {
        eyeOpen(6, leftEye)
        eyeOpen(12, rightEye)
    } else if (eyes == 1) {
        rect(5, 7, 4, 1, leftEye)
        rect(11, 7, 4, 1, rightEye)
    } else if (eyes == 2) {
        eyeClosed(6, leftEye)
        eyeClosed(12, rightEye)
    } else {
        eyeOpen(6, leftEye)
        eyeClosed(12, rightEye)
    }

    // Nose
    rect(9, 8, 2, 1, 'p')

    // Mouth
    if (mouthShape == 0) {
        px(7, 9, mouth)
        px(12, 9, mouth)
        rect(8, 10, 4, 1, mouth)
    } else if (mouthShape == 1) {
        rect(8, 9, 4, 3, mouth)
        rect(9, 11, 2, 1, 'p')
    } else if (mouthShape == 2) {
        px(7, 9, mouth)
        px(12, 9, mouth)
        rect(8, 10, 4, 1, mouth)
        rect(9, 11, 2, 1, 'p')
    } else {
        rect(8, 10, 4, 1, mouth)
    }

    // Accessory
    if (accessory == 1) {
        rect(6, 12, 8, 1, 'r')
        rect(9, 13, 2, 2, 'y')
        px(9, 13, 'w')
    } else if (accessory == 2) {
        rect(5, 12, 10, 2, 'b')
        rect(12, 14, 2, 3, 'b')
    } else if (accessory == 3) {
        rect(7, 12, 2, 2, 'v')
        rect(11, 12, 2, 2, 'v')
        rect(9, 12, 2, 2, 'r')
    }
    return grid
}

@Composable
internal fun PeerCat(fingerprint: String, modifier: Modifier, deviceId: String = "") {
    val pixels = remember(fingerprint, deviceId) { catPixels(fingerprint, deviceId) }
    if (pixels.isEmpty()) Glyph("phone-portrait-outline") else Canvas(modifier) {
        val unit = size.width / 20
        for ((i, code) in pixels.withIndex()) {
            val color = palette[code] ?: continue
            drawRect(color, Offset(i % 20 * unit, (i / 20 + 1) * unit), Size(unit, unit))
        }
    }
}
