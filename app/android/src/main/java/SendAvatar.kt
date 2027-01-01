package app.uniclipboard.engine

import androidx.compose.animation.core.*
import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.draw.*
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.semantics.*
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*

private data class TileStyle(
    val radius: Int, val innerRadius: Int, val surface: Color, val text: Color, val border: Color = Color.Transparent
)

@Composable
internal fun PeerTile(peer: Peer, receipt: Receipt?, multi: Boolean, checked: Boolean, cancelling: Boolean,
                      tap: () -> Unit, hold: () -> Unit) {
    val res = LocalResources.current
    val c = MaterialTheme.colorScheme
    val phase = receipt?.state
    val success = phase == Delivery.Received
    val stored = phase == Delivery.Stored
    val failed = receipt != null && !receipt.busy && !receipt.accepted
    val dark = c.surface.luminance() < .5f
    val ring = when {
        cancelling || failed -> c.error
        success -> if (dark) Color(0xff88d98e) else Color(0xff146c2e)
        stored -> if (dark) Color(0xffa8c7fa) else Color(0xff0b57d0)
        else -> c.primary
    }
    val style = when {
        cancelling -> TileStyle(16, 12, c.errorContainer, c.onErrorContainer, c.error)
        checked -> TileStyle(16, 16, c.primaryContainer, c.onPrimaryContainer, c.primary)
        success -> if (dark) TileStyle(20, 16, Color(0xff00531d), Color(0xffc4efc6))
            else TileStyle(20, 16, Color(0xffc4efc6), Color(0xff002107))
        stored -> if (dark) TileStyle(20, 16, Color(0xff0842a0), Color(0xffd3e3fd))
            else TileStyle(20, 16, Color(0xffd3e3fd), Color(0xff041e49))
        failed -> TileStyle(16, 12, c.errorContainer, c.onErrorContainer)
        receipt != null -> TileStyle(18, 14, c.surfaceContainer, c.onSurface)
        else -> TileStyle(24, 14, c.surfaceContainerLowest, c.onSurface)
    }
    val status = when {
        cancelling -> res.getString(R.string.cancel_again)
        phase == Delivery.Failed && !multi -> res.getString(R.string.send_retry)
        receipt != null -> receipt.label(res)
        peer.connected -> res.getString(R.string.connected)
        peer.relay -> res.getString(R.string.relay)
        else -> res.getString(R.string.offline)
    }
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val scale by animateFloatAsState(if (pressed) .97f else 1f, tween(110), label = "Recipient press")
    val shape = RoundedCornerShape(style.radius.dp)
    Box(Modifier.fillMaxWidth().graphicsLayer {
        scaleX = scale
        scaleY = scale
        alpha = if (!peer.available && receipt == null) .56f else 1f
    }.clip(shape).background(style.surface).border(1.5.dp, style.border, shape)
        .semantics { if (multi) toggleableState = ToggleableState(checked) }
        .combinedClickable(interactionSource = interaction, indication = ripple(),
            role = if (multi) Role.Checkbox else Role.Button, onClick = tap, onLongClick = hold)) {
        Column(Modifier.fillMaxWidth().padding(10.dp, 14.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(7.dp)) {
            SendAvatar(peer, receipt, style, cancelling, ring, checked)
            Text(peer.name, color = style.text, fontSize = 14.sp, lineHeight = 18.sp,
                fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val tinted = cancelling || checked || failed || success || stored
            Text(status, Modifier.background(if (tinted) style.text.copy(alpha = .08f) else c.surfaceContainerHigh,
                CircleShape).padding(8.dp, 2.dp), color = if (tinted) style.text else c.onSurfaceVariant,
                fontSize = 11.sp, lineHeight = 15.sp, fontWeight = FontWeight.SemiBold,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (multi) {
            val box = RoundedCornerShape(6.dp)
            Box(Modifier.align(Alignment.TopEnd).padding(10.dp).size(20.dp)
                .background(if (checked) c.primary else Color.Transparent, box)
                .border(1.8.dp, if (checked) c.primary else c.outlineVariant, box), Alignment.Center) {
                if (checked) Glyph("checkmark", 12, c.onPrimary)
            }
        }
    }
}

@Composable
private fun SendAvatar(peer: Peer, receipt: Receipt?, style: TileStyle, cancelling: Boolean, ring: Color, checked: Boolean) {
    val c = MaterialTheme.colorScheme
    val target = when {
        receipt == null -> 0f
        !receipt.busy -> 1f
        else -> (receipt.percent ?: 0).coerceIn(0, 100) / 100f
    }
    val progress by animateFloatAsState(target, tween(if (target == 0f) 120 else 220,
        easing = EaseOutCubic), label = "Transfer progress")
    val badge = when {
        cancelling -> "close"
        receipt?.state == Delivery.Received -> "checkmark"
        receipt?.state == Delivery.Stored -> "cloud-outline"
        receipt?.state == Delivery.Rejected || receipt?.state == Delivery.TooLarge || receipt?.state == Delivery.Cancelled -> "close"
        receipt != null && !receipt.busy -> "alert-circle-outline"
        peer.kind == "computer" -> "laptop-outline"
        peer.kind == "phone" -> "phone-portrait-outline"
        peer.kind == "tablet" -> "tablet-portrait-outline"
        else -> "devices"
    }
    val result = cancelling || (receipt != null && !receipt.busy)
    val track = c.surfaceContainerHighest
    Box(Modifier.size(66.dp).drawWithCache {
        val stroke = 4.dp.toPx()
        val path = avatarTrack(size.width, stroke, style.innerRadius.dp.toPx())
        val measure = PathMeasure().apply { setPath(path, true) }
        val segment = Path()
        val pen = Stroke(stroke, cap = StrokeCap.Round)
        onDrawBehind {
            drawPath(path, track, style = pen)
            if (receipt != null && progress > 0f) {
                segment.reset()
                measure.getSegment(0f, measure.length * progress, segment)
                drawPath(segment, ring, style = pen)
            }
        }
    }, Alignment.Center) {
        val fill = when {
            cancelling -> ring
            checked || receipt != null -> c.surfaceContainerLowest
            else -> c.surfaceContainerHigh
        }
        Box(Modifier.size(52.dp).background(fill, RoundedCornerShape(style.innerRadius.dp)), Alignment.Center) {
            if (cancelling) Glyph("close", 25, Color.White)
            else PeerCat(peer.fingerprint, Modifier.size(37.dp), peer.id)
            Box(Modifier.align(Alignment.BottomEnd).offset(1.dp, 1.dp).size(18.dp)
                .background(if (result) ring else c.primaryContainer, CircleShape)
                .border(1.8.dp, style.surface, CircleShape), Alignment.Center) {
                Glyph(badge, 10, if (result) Color.White else c.onPrimaryContainer, material = badge == "devices")
            }
        }
    }
}

// Clockwise from twelve o'clock. The centerline and the inset avatar share all four corner centers.
internal fun avatarTrack(size: Float, stroke: Float, innerRadius: Float): Path = Path().apply {
    val a = stroke / 2
    val b = size - a
    val diameter = 2 * innerRadius + size * (14f / 66f) - stroke
    moveTo(size / 2, a)
    arcTo(Rect(b - diameter, a, b, a + diameter), -90f, 90f, false)
    arcTo(Rect(b - diameter, b - diameter, b, b), 0f, 90f, false)
    arcTo(Rect(a, b - diameter, a + diameter, b), 90f, 90f, false)
    arcTo(Rect(a, a, a + diameter, a + diameter), 180f, 90f, false)
    close()
}
