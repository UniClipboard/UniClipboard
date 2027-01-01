package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp

@Composable
internal fun DevicesPage(
    data: SectionData, loading: Boolean, saving: Boolean,
    onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit,
) {
    val enabled = !loading && !saving
    val trusted = data.devices.filter { it.trusted }
    val pending = data.devices.filter { it.pending }
    var help by remember { mutableStateOf<Int?>(null) }
    if (!BuildConfig.LAB) {
        // Opening the method picker or scanner does not consume a device revision.
        DeviceStatus(data, enabled = !saving, onAction = onAction)
    } else {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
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
        data.suggestions.forEach { candidate ->
            key(candidate.id, candidate.backend) {
                SettingRow(candidate.name.ifBlank { stringResource(R.string.sec_device_unknown) },
                    stringResource(if (candidate.requested) R.string.near_wait else R.string.pair_join),
                    icon = "devices", enabled = enabled && !BuildConfig.LAB && !candidate.requested) {
                    onAction(PairingAction.Suggest(candidate))
                }
            }
        }
    }
    Group(R.string.sec_local) {
        EditRow(R.string.sec_name, data.name, enabled, "smartphone") { save(SettingChange.Name(it)) }
        SettingRow(stringResource(R.string.sec_identity), icon = "content-copy", enabled = enabled) {
            onAction(SectionAction.CopyIdentity)
        }
    }
    if (BuildConfig.LAB) Note(stringResource(R.string.sec_pair_help))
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
