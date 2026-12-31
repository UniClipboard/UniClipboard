package app.uniclipboard.engine

import androidx.compose.runtime.Composable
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
    val labels = ClipboardAccessMethod.entries.map { method ->
        stringResource(when (method) {
            ClipboardAccessMethod.OVERLAY_POLLING -> R.string.access_poll
            ClipboardAccessMethod.OVERLAY_EVENT -> R.string.access_event
            ClipboardAccessMethod.SHIZUKU -> R.string.access_shizuku
        })
    }
    val step = host.accessStep()
    Group {
        OptionRow(R.string.access_method, labels[host.method.ordinal], labels, enabled = enabled) {
            save(SettingChange.Access(ClipboardAccessMethod.entries[it]))
        }
        val label = stringResource(step.label)
        when (step) {
            AccessStep.Overlay -> SettingRow(label, enabled = enabled) {
                onAction(SectionAction.Visit(Destination.Overlay))
            }
            AccessStep.Open -> SettingRow(label, enabled = enabled) { save(SettingChange.OpenShizuku) }
            AccessStep.Grant -> SettingRow(label, enabled = enabled) { save(SettingChange.RequestShizuku) }
            else -> SettingRow(label)
        }
        SettingRow(stringResource(R.string.sec_refresh), enabled = enabled) { onAction(SectionAction.Refresh) }
    }
    if (step == AccessStep.Logs) Note(requireNotNull(host.setupCommand))
    Note(stringResource(R.string.access_help))
    Group {
        SettingRow(stringResource(R.string.access_sms), enabled = enabled, checked = host.smsEnabled) {
            if (host.smsPermission) save(SettingChange.Sms(!host.smsEnabled))
            else onAction(SectionAction.RequestSms)
        }
    }
    Note(stringResource(R.string.access_sms_help))
}
