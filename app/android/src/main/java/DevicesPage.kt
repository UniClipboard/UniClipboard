package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

@Composable
internal fun DevicesPage(data: SectionData, enabled: Boolean, onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit) {
    val c = MaterialTheme.colorScheme
    val trusted = data.devices.filter { it.trusted }
    val pending = data.devices.filter { it.pending }
    val online = trusted.count { it.online }
    val title = when {
        pending.isNotEmpty() -> R.string.sec_needs_review
        trusted.isEmpty() -> R.string.sec_first
        online == 0 -> R.string.sec_none_online
        else -> R.string.sec_ready
    }
    var help by remember { mutableStateOf<Int?>(null) }
    Column(Modifier.fillMaxWidth().background(c.primaryContainer, RoundedCornerShape(28.dp)).padding(20.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            Box(Modifier.size(58.dp).background(c.primary, RoundedCornerShape(22.dp)), Alignment.Center) {
                Glyph("devices", 32, c.onPrimary, material = true)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(stringResource(title), color = c.onPrimaryContainer, fontSize = 20.sp, fontWeight = FontWeight.Medium)
                Text(if (trusted.isEmpty()) stringResource(R.string.sec_first_hint)
                    else "${stringResource(R.string.sec_online)}  $online / ${trusted.size}",
                    color = c.onPrimaryContainer, style = MaterialTheme.typography.bodyMedium)
            }
        }
        if (!BuildConfig.LAB) {
            Button({ onAction(PairingAction.Show) }, Modifier.fillMaxWidth(), enabled = enabled) {
                Text(stringResource(R.string.pair_show))
            }
            FilledTonalButton({ onAction(PairingAction.Input()) }, Modifier.fillMaxWidth(), enabled = enabled) {
                Text(stringResource(R.string.pair_enter))
            }
            OutlinedButton({ onAction(PairingAction.Scan) }, Modifier.fillMaxWidth(), enabled = enabled) {
                Text(stringResource(R.string.pair_scan), color = c.onPrimaryContainer)
            }
        } else Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Button({ help = R.string.sec_scan_help }, Modifier.weight(1f), contentPadding = PaddingValues(10.dp)) {
                Glyph("qr-code-scanner", 19, material = true)
                Spacer(Modifier.width(6.dp))
                Text(stringResource(R.string.sec_scan))
            }
            FilledTonalButton({ help = R.string.sec_code_help }, Modifier.weight(1f), contentPadding = PaddingValues(10.dp)) {
                Glyph("dialpad", 19, material = true)
                Spacer(Modifier.width(6.dp))
                Text(stringResource(R.string.sec_code))
            }
        }
    }
    help?.let { hint ->
        AlertDialog(onDismissRequest = { help = null },
            title = { Text(stringResource(if (hint == R.string.sec_scan_help) R.string.sec_scan else R.string.sec_code)) },
            text = { Text(stringResource(hint) + "\n\n" + stringResource(R.string.sec_pair_help)) },
            dismissButton = {
                TextButton({
                    help = null
                    onAction(SectionAction.Visit(Destination.DeviceGuide))
                }) { Text(stringResource(R.string.sec_guide)) }
            },
            confirmButton = { TextButton({ help = null }) { Text(stringResource(R.string.done)) } })
    }
    if (pending.isNotEmpty()) Group(R.string.sec_pending) {
        pending.forEach { DeviceListRow(it, true, onAction) }
    }
    if (trusted.any { !it.pending }) Group(R.string.sec_trusted) {
        trusted.filterNot { it.pending }.forEach { DeviceListRow(it, false, onAction) }
    }
    if (data.suggestions.isNotEmpty()) Group(R.string.sec_suggested) {
        data.suggestions.forEach { SettingRow(it.ifBlank { stringResource(R.string.sec_device_unknown) }, icon = "devices") }
    }
    Group(R.string.sec_local) {
        EditRow(R.string.sec_name, data.name, enabled, "smartphone") { save(SettingChange.Name(it)) }
        SettingRow(stringResource(R.string.sec_identity), icon = "content-copy", enabled = enabled) {
            onAction(SectionAction.CopyIdentity)
        }
    }
    Note(stringResource(if (BuildConfig.LAB) R.string.sec_pair_help else R.string.pair_review))
}

@Composable
private fun DeviceListRow(device: DeviceRow, pending: Boolean, onAction: (HomeAction) -> Unit) {
    val name = device.name.ifBlank { stringResource(R.string.sec_device_unknown) }
    val kind = stringResource(when (device.kind) {
        "computer" -> R.string.sec_computer
        "phone" -> R.string.sec_phone
        "tablet" -> R.string.sec_tablet
        else -> R.string.sec_device_unknown
    })
    val status = stringResource(when {
        pending -> R.string.sec_pending
        device.paths.none { it.enabled && it.authorized } -> R.string.sec_paused
        device.online -> R.string.sec_connected
        else -> R.string.sec_offline
    })
    SettingRow(name, listOf(kind, device.os, status).filter(String::isNotBlank).joinToString(" · "),
        avatar = { PeerCat(device.fingerprint, Modifier.size(40.dp)) }) {
        onAction(SectionAction.Device(device.id))
    }
}

@Composable
internal fun DeviceDetails(device: DeviceRow?, enabled: Boolean, save: (SettingChange) -> Unit) {
    if (device == null) {
        Note(stringResource(R.string.sec_missing))
        return
    }
    Group {
        if (device.trusted) EditRow(R.string.sec_rename, device.name, enabled, "devices") {
            save(SettingChange.Rename(device.id, device.revision, it))
        } else SettingRow(device.name, stringResource(R.string.sec_pending), "devices")
        if (device.fingerprint.isNotBlank()) SettingRow(stringResource(R.string.sec_fingerprint), device.fingerprint)
    }
    Group(R.string.sec_route) {
        device.paths.forEach { path ->
            val label = when (path.backend) {
                "engine:lan" -> stringResource(R.string.sec_lan)
                "builtin.tailcat" -> stringResource(R.string.sec_direct)
                else -> stringResource(R.string.sec_route)
            }
            if (device.trusted && path.authorized) {
                SettingRow(label, stringResource(if (path.connected) R.string.sec_connected else R.string.sec_offline),
                    enabled = enabled, checked = path.enabled) { save(SettingChange.Binding(path, !path.enabled)) }
            } else SettingRow(label, stringResource(R.string.sec_pending))
        }
    }
    if (!BuildConfig.LAB) DeviceReview(device, enabled, save)
    if (device.pending) Note(stringResource(if (BuildConfig.LAB || !device.canReviewCode)
        R.string.sec_pair_help else R.string.pair_review))
}
