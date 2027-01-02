package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp

@Composable
internal fun DevicesPage(
    data: SectionData, loading: Boolean, saving: Boolean,
    onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit,
) {
    val enabled = !loading && !saving
    val (pending, trusted) = data.devices.partition { it.displayStatus == PeerStatus.Pending }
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
        pending.forEach { DeviceListRow(it, onAction) }
    }
    if (trusted.isNotEmpty()) Group(R.string.sec_trusted) {
        trusted.forEach { DeviceListRow(it, onAction) }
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
private fun DeviceListRow(device: DeviceRow, onAction: (HomeAction) -> Unit) {
    val name = device.name.ifBlank { stringResource(R.string.sec_device_unknown) }
    val status = device.displayStatus
    val colors = MaterialTheme.colorScheme
    val dot = when (status) {
        PeerStatus.Online -> Color(0xFF34C759)
        PeerStatus.Connecting -> Color(0xFF2684FF)
        PeerStatus.Pending -> Color(0xFFFF9500)
        else -> colors.outline
    }
    val metadata = deviceMetadata(device)
    SettingRow(name, stringResource(status.label), avatar = {
        Box(Modifier.size(40.dp).semantics { contentDescription = metadata }, contentAlignment = Alignment.Center) {
            PeerCat(device.fingerprint, Modifier.size(40.dp), device.id)
            Box(Modifier.align(Alignment.BottomEnd).offset(2.dp, 2.dp).size(14.dp)
                .background(colors.surfaceContainerLow, CircleShape).padding(2.dp).background(dot, CircleShape))
        }
    }) { onAction(SectionAction.Device(device.id)) }
}

@Composable
private fun deviceMetadata(device: DeviceRow): String {
    val kind = stringResource(when (device.kind) {
        "computer" -> R.string.sec_computer
        "phone" -> R.string.sec_phone
        "tablet" -> R.string.sec_tablet
        else -> R.string.sec_device_unknown
    })
    return listOf(kind, device.os).filter(String::isNotBlank).joinToString(" · ")
}

@Composable
internal fun DeviceDetails(device: DeviceRow?, enabled: Boolean, save: (SettingChange) -> Unit) {
    if (device == null) {
        Note(stringResource(R.string.sec_missing))
        return
    }
    Group {
        Note(deviceMetadata(device) + " · " + stringResource(device.displayStatus.label))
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
                SettingRow(label, stringResource(if (path.displayStatus == PeerStatus.Online)
                    R.string.sec_connected else path.displayStatus.label),
                    enabled = enabled, checked = path.enabled) { save(SettingChange.Binding(path, !path.enabled)) }
            } else SettingRow(label, stringResource(R.string.sec_pending))
        }
    }
    if (!BuildConfig.LAB) DeviceReview(device, enabled, save)
    if (device.pending) Note(stringResource(if (BuildConfig.LAB || !device.canReviewCode)
        R.string.sec_pair_help else R.string.pair_review))
}
