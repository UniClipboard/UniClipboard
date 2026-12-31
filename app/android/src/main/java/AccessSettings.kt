package app.uniclipboard.engine

import androidx.compose.runtime.*
import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.res.stringResource

internal enum class AccessStep(val label: Int) {
    Overlay(R.string.access_grant_overlay), Logs(R.string.access_logs),
    Open(R.string.access_shizuku_open), Grant(R.string.access_shizuku_grant),
    Restricted(R.string.access_restricted), Connecting(R.string.access_connecting),
    Failed(R.string.access_error), Ready(R.string.access_ready)
}

internal fun HostSync.accessStep() = when {
    authorization == "incompatible" -> AccessStep.Restricted
    authorization == "unavailable" && method == ClipboardAccessMethod.SHIZUKU -> AccessStep.Open
    authorization == "unauthorized" -> if (method == ClipboardAccessMethod.SHIZUKU)
        AccessStep.Grant else AccessStep.Overlay
    authorization != "ready" -> AccessStep.Failed
    monitor == "connecting" -> AccessStep.Connecting
    monitor == "setup-required" && method == ClipboardAccessMethod.OVERLAY_EVENT &&
        !setupCommand.isNullOrBlank() -> AccessStep.Logs
    monitor == "ready" -> AccessStep.Ready
    else -> AccessStep.Failed
}

@Composable
internal fun AccessSettings(host: HostSync, enabled: Boolean,
                           onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit) {
    var choose by remember { mutableStateOf(false) }
    AccessMethod(host, enabled, onAction, save, choose) { choose = it }
    SmsSettings(host, enabled, onAction, save)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AccessMethod(host: HostSync, enabled: Boolean, onAction: (HomeAction) -> Unit,
                          save: (SettingChange) -> Unit, choose: Boolean, show: (Boolean) -> Unit) {
    val labels = ClipboardAccessMethod.entries.map { method ->
        stringResource(when (method) {
            ClipboardAccessMethod.OVERLAY_POLLING -> R.string.access_poll
            ClipboardAccessMethod.OVERLAY_EVENT -> R.string.access_event
            ClipboardAccessMethod.SHIZUKU -> R.string.access_shizuku
        })
    }
    val step = host.accessStep()
    val details = listOf(R.string.bg_poll, R.string.bg_event, R.string.bg_shizuku)
    var restriction by remember(host.method) { mutableStateOf(false) }
    if (choose) ModalBottomSheet({ show(false) }, sheetState = rememberModalBottomSheetState(true)) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(18.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Text(stringResource(R.string.access_method), style = MaterialTheme.typography.headlineSmall)
            var selected by remember { mutableStateOf(host.method) }
            Group {
                ClipboardAccessMethod.entries.forEach { method ->
                    SettingRow(labels[method.ordinal], avatar = { RadioButton(method == selected, null) }) {
                        selected = method
                    }
                }
            }
            Text(stringResource(details[selected.ordinal]), style = MaterialTheme.typography.bodyMedium)
            Button({
                show(false)
                if (selected != host.method) save(SettingChange.Access(selected))
            }, Modifier.fillMaxWidth(), enabled = enabled) {
                Text(stringResource(if (selected == host.method) R.string.bg_current else R.string.bg_continue))
            }
        }
    }
    if (restriction && step == AccessStep.Restricted)
        BackgroundConfirm(R.string.access_shizuku, R.string.bg_miui, { restriction = false }) {
            restriction = false
            save(SettingChange.ResolveRestriction)
        }
    Group {
        SettingRow(stringResource(R.string.access_method), labels[host.method.ordinal], enabled = enabled) { show(true) }
        val label = stringResource(step.label)
        when (step) {
            AccessStep.Overlay -> SettingRow(label, enabled = enabled) {
                onAction(SectionAction.Visit(Destination.Overlay))
            }
            AccessStep.Open -> SettingRow(label, enabled = enabled) { save(SettingChange.OpenShizuku) }
            AccessStep.Grant -> SettingRow(label, enabled = enabled) { save(SettingChange.RequestShizuku) }
            AccessStep.Restricted -> SettingRow(label, enabled = enabled) { restriction = true }
            AccessStep.Failed -> SettingRow(label, enabled = enabled) {
                if (host.method == ClipboardAccessMethod.SHIZUKU) save(SettingChange.OpenShizuku)
                else onAction(SectionAction.Refresh)
            }
            else -> SettingRow(label)
        }
        SettingRow(stringResource(R.string.sec_refresh), enabled = enabled) { onAction(SectionAction.Refresh) }
    }
    if (step == AccessStep.Logs) {
        Note(requireNotNull(host.setupCommand))
        OutlinedButton({ onAction(SectionAction.CopySetup) }, enabled = enabled) { Text(stringResource(R.string.copy)) }
    }
    if (!host.background || host.paused) Note(stringResource(R.string.access_help))
}

@Composable
internal fun SmsSettings(host: HostSync, enabled: Boolean, onAction: (HomeAction) -> Unit,
                         save: (SettingChange) -> Unit) {
    Group {
        SettingRow(stringResource(R.string.access_sms), enabled = enabled, checked = host.smsEnabled) {
            if (host.smsPermission) save(SettingChange.Sms(!host.smsEnabled))
            else onAction(SectionAction.RequestSms)
        }
    }
    Note(stringResource(R.string.access_sms_help))
}
