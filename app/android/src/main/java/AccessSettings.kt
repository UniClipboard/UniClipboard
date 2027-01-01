package app.uniclipboard.engine

import androidx.compose.runtime.*
import androidx.compose.material3.*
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
    val step = host.accessStep()
    val configure = accessAction(host, onAction, save)
    if (choose) MethodSheet(host.method, enabled, { choose = false }) {
        choose = false
        save(SettingChange.Access(it))
    }
    Group {
        SettingRow(stringResource(R.string.access_method), stringResource(host.method.title),
            enabled = enabled) { choose = true }
        SettingRow(stringResource(step.label), enabled = enabled, click = configure)
        SettingRow(stringResource(R.string.sec_refresh), enabled = enabled) { onAction(SectionAction.Refresh) }
    }
    if (step == AccessStep.Logs) {
        Note(requireNotNull(host.setupCommand))
        OutlinedButton({ onAction(SectionAction.CopySetup) }, enabled = enabled) { Text(stringResource(R.string.copy)) }
    }
    if (!host.background || host.paused) Note(stringResource(R.string.access_help))
    SmsSettings(host, enabled, onAction, save)
}

@Composable
internal fun accessAction(host: HostSync, onAction: (HomeAction) -> Unit,
                          save: (SettingChange) -> Unit): (() -> Unit)? {
    val step = host.accessStep()
    var restriction by remember(host.method, step) { mutableStateOf(false) }
    if (restriction && step == AccessStep.Restricted)
        BackgroundConfirm(R.string.access_shizuku, R.string.bg_miui, { restriction = false }) {
            restriction = false
            save(SettingChange.ResolveRestriction)
        }
    return when (step) {
        AccessStep.Overlay -> ({ onAction(SectionAction.Visit(Destination.Overlay)) })
        AccessStep.Open -> ({ save(SettingChange.OpenShizuku) })
        AccessStep.Grant -> ({ save(SettingChange.RequestShizuku) })
        AccessStep.Restricted -> ({ restriction = true })
        AccessStep.Failed -> ({
            if (host.method == ClipboardAccessMethod.SHIZUKU) save(SettingChange.OpenShizuku)
            else onAction(SectionAction.Refresh)
        })
        else -> null
    }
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
