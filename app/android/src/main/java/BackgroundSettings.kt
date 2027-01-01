package app.uniclipboard.engine

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.core.net.toUri

@Composable
internal fun BackgroundConfirm(title: Int, body: Int, dismiss: () -> Unit, confirm: () -> Unit) {
    AlertDialog(onDismissRequest = dismiss, title = { Text(stringResource(title)) },
        text = { Text(stringResource(body)) },
        confirmButton = { TextButton(confirm) { Text(stringResource(R.string.bg_continue)) } },
        dismissButton = { TextButton(dismiss) { Text(stringResource(R.string.cancel)) } })
}

private enum class BackgroundPrompt { Start, StopNotification, Upload, Battery, Notifications, Method }

@Composable
internal fun BackgroundSettings(host: HostSync, enabled: Boolean,
                               onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit) {
    val context = LocalContext.current
    val active = host.background && !host.paused
    var prompt by remember { mutableStateOf<BackgroundPrompt?>(null) }
    var requesting by remember { mutableStateOf(false) }
    var guide by remember { mutableStateOf(false) }
    var choose by remember { mutableStateOf(false) }
    fun visit(target: Destination) = onAction(SectionAction.Visit(target))
    fun set(option: HostOption, value: Boolean) = save(SettingChange.Host(option, value))
    val battery = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        onAction(SectionAction.Refresh)
        if (guide) {
            guide = false
            prompt = BackgroundPrompt.Method
        }
    }
    // Play builds remove the exemption permission and always open the system list.
    // Other channels ask only after explicit confirmation or a tap on the battery setting.
    @android.annotation.SuppressLint("BatteryLife")
    fun power() {
        val intent = if (host.unrestricted || BuildConfig.CHANNEL == "play")
            Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
        else Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, "package:${context.packageName}".toUri())
        try {
            battery.launch(intent)
        } catch (_: RuntimeException) {
            guide = false
            visit(Destination.AppInfo)
        }
    }
    var awaiting by remember { mutableStateOf<HostOption?>(null) }
    val notification = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        requesting = false
        if (awaiting != null) {
            if (granted) onAction(SectionAction.Refresh)
            else prompt = BackgroundPrompt.Notifications
            if (!granted) {
                guide = false
                awaiting = null
            }
        }
    }
    // Read fresh permission and configuration state before applying the requested option.
    fun start(option: HostOption) {
        guide = option == HostOption.Background && !host.paused
        if (!host.notificationGranted && Build.VERSION.SDK_INT >= 33 && !(option == HostOption.Background && host.paused && !host.persistent)) {
            requesting = true
            awaiting = option
            notification.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else set(option, true)
    }
    LaunchedEffect(host, enabled, requesting, awaiting, guide) {
        if (!enabled || requesting) return@LaunchedEffect
        val pending = awaiting
        if (pending != null && host.notificationGranted) {
            awaiting = null
            set(pending, true)
        } else if (guide && active && prompt == null) {
            if (!host.unrestricted) prompt = BackgroundPrompt.Battery
            else {
                guide = false
                prompt = BackgroundPrompt.Method
            }
        }
    }
    Group {
        SettingRow(stringResource(R.string.sec_background), backgroundLabel(host), "layers",
            enabled = enabled, checked = active) {
            if (active) set(HostOption.Background, false)
            else if (host.paused) start(HostOption.Background)
            else prompt = BackgroundPrompt.Start
        }
    }
    Note(stringResource(if (host.paused) R.string.bg_paused else if (active) R.string.access_help else R.string.sec_bg_hint))
    AccessMethod(host, enabled, onAction, save, choose) { choose = it }
    Group(R.string.bg_directions) {
        ClipboardSwitches(host, enabled, save)
        SettingRow(stringResource(R.string.sec_bg_receive), enabled = enabled && active && host.applyReceived,
            checked = active && host.applyReceived && host.download) { set(HostOption.Download, !host.download) }
        SettingRow(stringResource(R.string.sec_bg_send), enabled = enabled && active && host.capture,
            checked = active && host.capture && host.upload) {
            if (host.upload) set(HostOption.Upload, false) else prompt = BackgroundPrompt.Upload
        }
        SettingRow(stringResource(R.string.bg_cellular), stringResource(R.string.bg_wifi_hint),
            checked = !host.wifiOnly, enabled = enabled && active) { set(HostOption.Wifi, !host.wifiOnly) }
    }
    SmsSettings(host, enabled, onAction, save)
    Group(R.string.bg_reliable) {
        SettingRow(stringResource(R.string.bg_notification), stringResource(R.string.bg_notification_help),
            checked = active && host.persistent, enabled = enabled && active) {
            if (host.persistent) prompt = BackgroundPrompt.StopNotification else start(HostOption.Notification)
        }
        SettingRow(stringResource(R.string.bg_power), stringResource(R.string.bg_power_help),
            checked = host.unrestricted, enabled = enabled) { power() }
        SettingRow(stringResource(R.string.bg_recents), stringResource(R.string.bg_recents_help),
            checked = host.hidden, enabled = enabled) { set(HostOption.Recents, !host.hidden) }
        SettingRow(stringResource(R.string.sec_notifications), icon = "notifications") { visit(Destination.Notifications) }
        SettingRow(stringResource(R.string.sec_open_settings), icon = "settings") { visit(Destination.AppInfo) }
    }
    fun close() {
        prompt = null
        guide = false
        awaiting = null
    }
    when (prompt) {
        BackgroundPrompt.Start -> BackgroundConfirm(R.string.sec_background, R.string.bg_start, ::close) {
            prompt = null
            start(HostOption.Background)
        }
        BackgroundPrompt.Upload -> BackgroundConfirm(R.string.sec_bg_send, R.string.bg_upload_help, ::close) {
            close()
            set(HostOption.Upload, true)
        }
        BackgroundPrompt.StopNotification -> BackgroundConfirm(R.string.bg_notification, R.string.bg_warning, ::close) {
            close()
            set(HostOption.Notification, false)
        }
        BackgroundPrompt.Battery -> BackgroundConfirm(R.string.bg_power, R.string.bg_power_help, {
            guide = false
            prompt = BackgroundPrompt.Method
        }) {
            prompt = null
            power()
        }
        BackgroundPrompt.Notifications -> BackgroundConfirm(R.string.sec_notifications, R.string.sec_bg_hint, ::close) {
            close()
            visit(Destination.Notifications)
        }
        BackgroundPrompt.Method -> LaunchedEffect(enabled) {
            if (enabled) {
                close()
                choose = true
            }
        }
        null -> Unit
    }
}
