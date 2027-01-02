package app.uniclipboard.engine

import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.*
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch

internal fun syncHeading(data: SectionData): Int = when {
    data.devices.any { it.displayStatus == PeerStatus.Pending } -> R.string.sec_needs_review
    data.devices.none { it.trusted } -> R.string.sec_first
    SyncOption.Enabled !in data.sync || data.runtime == "sync_disabled" -> R.string.sec_sync_disabled
    data.runtime == "suspended" -> R.string.sec_suspended
    data.runtime == "not_running" -> R.string.sec_not_running
    data.devices.any { it.displayStatus == PeerStatus.Online } -> R.string.sec_ready
    data.devices.filter { it.trusted }.all { it.displayStatus == PeerStatus.Paused } -> R.string.peer_paused
    else -> R.string.sec_none_online
}

@Composable
internal fun DeviceStatus(data: SectionData, enabled: Boolean, onAction: (HomeAction) -> Unit) {
    val c = MaterialTheme.colorScheme
    val res = androidx.compose.ui.platform.LocalResources.current
    val context = LocalContext.current
    val heading = syncHeading(data)
    val active = heading == R.string.sec_ready
    val accent = if (active) c.tertiary else c.primary
    val tint = if (active) c.tertiaryContainer else c.primaryContainer
    val trusted = data.devices.filter { it.trusted }
    val description = when (heading) {
        R.string.sec_first -> res.getString(R.string.sec_first_hint)
        R.string.sec_needs_review -> res.getString(R.string.device_review_hint)
        else -> res.getString(R.string.device_count, trusted.count { it.displayStatus == PeerStatus.Online }, trusted.size)
    }
    var choosing by remember { mutableStateOf(false) }
    val permission = "android.permission.ACCESS_LOCAL_NETWORK"
    val access = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        onAction(if (it) PairingAction.Nearby else PairingAction.Denied)
    }
    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(28.dp))
        .background(Brush.linearGradient(listOf(tint.copy(alpha = .72f), c.surfaceContainerHigh)))
        .padding(20.dp), verticalArrangement = Arrangement.spacedBy(18.dp)) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(res.getString(heading), style = MaterialTheme.typography.titleLarge,
                    fontWeight = FontWeight.SemiBold, color = c.onSurface)
                Text(description, style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
            }
            DeviceArtwork(active, accent)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Button({ choosing = true }, Modifier.weight(1f).heightIn(min = 50.dp), enabled = enabled,
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp)) {
                Glyph("add", 22, material = true)
                Spacer(Modifier.width(6.dp))
                Text(res.getString(R.string.device_add))
            }
            FilledTonalIconButton({ onAction(PairingAction.Scan) }, Modifier.size(50.dp)
                .semantics { contentDescription = res.getString(R.string.pair_scan) }, enabled = enabled,
                colors = IconButtonDefaults.filledTonalIconButtonColors(containerColor = c.surface,
                    contentColor = c.primary)) { Glyph("qr-code-scanner", material = true) }
        }
    }
    if (choosing) PairingMethods({ choosing = false }) { action ->
        choosing = false
        if (action == PairingAction.Nearby && Build.VERSION.SDK_INT >= 37 &&
            context.checkSelfPermission(permission) != PackageManager.PERMISSION_GRANTED) access.launch(permission)
        else onAction(action)
    }
}

@Composable
private fun DeviceArtwork(active: Boolean, ink: Color) {
    val surface = MaterialTheme.colorScheme.surface
    Canvas(Modifier.width(88.dp).height(74.dp)) {
        scale(size.width / 88f, pivot = Offset.Zero) {
            drawCircle(ink.copy(alpha = .09f), 35f, Offset(46f, 37f))
            drawCircle(ink.copy(alpha = .14f), 28f, Offset(46f, 37f), style = Stroke(1f))
            drawRoundRect(ink, Offset(6f, 19f), Size(56f, 38f), CornerRadius(5f))
            drawRoundRect(surface, Offset(9f, 22f), Size(50f, 31f), CornerRadius(3f))
            drawRoundRect(ink, Offset(1f, 58f), Size(66f, 4f), CornerRadius(2f))
            drawRoundRect(ink, Offset(55f, 28f), Size(27f, 43f), CornerRadius(6f))
            drawRoundRect(surface, Offset(58f, 31f), Size(21f, 37f), CornerRadius(4f))
            drawLine(ink, Offset(66f, 65f), Offset(71f, 65f), 1.6f, StrokeCap.Round)
            for (x in listOf(34f, 68f)) {
                val y = if (x == 34f) 37f else 49f
                drawCircle(ink.copy(alpha = .14f), 8f, Offset(x, y))
                if (active) {
                    drawLine(ink, Offset(x - 4, y), Offset(x - 1, y + 3), 2f, StrokeCap.Round)
                    drawLine(ink, Offset(x - 1, y + 3), Offset(x + 4, y - 3), 2f, StrokeCap.Round)
                } else drawCircle(ink, 3f, Offset(x, y))
            }
            drawLine(ink, Offset(43f, 37f), Offset(53f, 37f), 1.5f, StrokeCap.Round,
                pathEffect = PathEffect.dashPathEffect(floatArrayOf(1f, 3f)))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PairingMethods(close: () -> Unit, choose: (PairingAction) -> Unit) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val scope = rememberCoroutineScope()
    val res = androidx.compose.ui.platform.LocalResources.current
    var leaving by remember { mutableStateOf(false) }
    fun select(action: PairingAction) {
        if (leaving) return
        leaving = true
        scope.launch {
            try {
                sheet.hide()
                if (!sheet.isVisible) choose(action)
            } finally {
                leaving = false
            }
        }
    }
    ModalBottomSheet(close, sheetState = sheet) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)
            .padding(bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Text(res.getString(R.string.device_add), Modifier.padding(start = 12.dp).semantics { heading() },
                style = MaterialTheme.typography.headlineSmall)
            Group {
                if (Build.VERSION.SDK_INT >= 34) {
                    SettingRow(res.getString(R.string.near_title), res.getString(R.string.method_near),
                        "radar") { select(PairingAction.Nearby) }
                }
                SettingRow(res.getString(R.string.pair_scan), res.getString(R.string.method_scan),
                    "qr-code-scanner") { select(PairingAction.Scan) }
                SettingRow(res.getString(R.string.pair_enter), res.getString(R.string.method_enter),
                    "dialpad") { select(PairingAction.Input()) }
                SettingRow(res.getString(R.string.pair_show), res.getString(R.string.method_show),
                    "qr-code") { select(PairingAction.Show) }
            }
            Note(res.getString(R.string.pair_review))
        }
    }
}
