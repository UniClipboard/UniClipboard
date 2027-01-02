package app.uniclipboard.engine

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.toggleable
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri

@Composable
internal fun BackgroundConfirm(title: Int, body: Int, dismiss: () -> Unit, confirm: () -> Unit) {
    AlertDialog(onDismissRequest = dismiss, title = { Text(stringResource(title)) },
        text = { Text(stringResource(body)) },
        confirmButton = { TextButton(confirm) { Text(stringResource(R.string.bg_continue)) } },
        dismissButton = { TextButton(dismiss) { Text(stringResource(R.string.cancel)) } })
}

@Composable
private fun BackgroundStatus(host: HostSync, enabled: Boolean, directions: String, toggle: () -> Unit) {
    val active = host.background && !host.paused
    val colors = MaterialTheme.colorScheme
    Row(Modifier.fillMaxWidth().background(colors.primaryContainer)
        .toggleable(active, enabled, Role.Switch) { toggle() }
        .heightIn(min = 84.dp).padding(16.dp), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp)) {
        Surface(shape = androidx.compose.foundation.shape.CircleShape, color = colors.primary) {
            Box(Modifier.size(40.dp), contentAlignment = Alignment.Center) { Glyph("layers", 22, material = true) }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(stringResource(R.string.bg_sync), style = MaterialTheme.typography.titleMedium,
                color = colors.onPrimaryContainer)
            val status = when {
                host.paused -> stringResource(R.string.bg_paused)
                !active -> stringResource(R.string.sec_bg_hint)
                !host.persistent || !host.running -> backgroundLabel(host)
                else -> backgroundLabel(host) + " · " + directions
            }
            Text(status, style = MaterialTheme.typography.bodyMedium, color = colors.onPrimaryContainer)
        }
        Switch(active, null, enabled = enabled)
    }
}

@Composable
private fun BackgroundAdvice(message: Int, action: Int, enabled: Boolean, click: () -> Unit) {
    Row(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainerHigh).padding(16.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(message), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        Button(click, enabled = enabled, contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp)) {
            Text(stringResource(action))
        }
    }
}

private enum class Panel { Directions, Network, Sms, System, Method, Adb }

private enum class BackgroundPrompt { Start, StopNotification, Upload, Battery, Notifications, Method }

@Composable
internal fun BackgroundSettings(host: HostSync, enabled: Boolean,
                               onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit) {
    val context = LocalContext.current
    val active = host.background && !host.paused
    var prompt by remember { mutableStateOf<BackgroundPrompt?>(null) }
    var requesting by remember { mutableStateOf(false) }
    var guide by remember { mutableStateOf(false) }
    var panel by remember { mutableStateOf<Panel?>(null) }
    fun visit(target: Destination) = onAction(SectionAction.Visit(target))
    fun set(option: HostOption, value: Boolean) = save(SettingChange.Host(option, value))
    val battery = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        onAction(SectionAction.Refresh)
        if (guide) {
            guide = false
            prompt = BackgroundPrompt.Method
        }
    }
    fun power() {
        val intent = batterySettingsIntent(host.unrestricted, context.packageName)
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
    val step = host.accessStep()
    val configure = accessAction(host, onAction, save)
    val receive = active && host.applyReceived && host.download
    val send = active && host.capture && host.upload
    val directions = stringResource(when {
        receive && send -> R.string.bg_both
        receive -> R.string.bg_receive_only
        send -> R.string.bg_send_only
        else -> R.string.bg_neither
    })
    val dismiss = { panel = null }
    val logs = step == AccessStep.Logs
    val needsAccess = logs || configure != null
    Group {
        BackgroundStatus(host, enabled, directions) {
            if (active) set(HostOption.Background, false)
            else if (host.paused) start(HostOption.Background)
            else prompt = BackgroundPrompt.Start
        }
        when {
            logs -> BackgroundAdvice(R.string.bg_logs, R.string.bg_steps, enabled) { panel = Panel.Adb }
            configure != null -> BackgroundAdvice(step.label, R.string.bg_setup, enabled, configure)
            active && !host.unrestricted -> BackgroundAdvice(R.string.bg_optimized, R.string.bg_setup, enabled, ::power)
        }
    }
    Group(R.string.bg_reliable) {
        val status = if (needsAccess) R.string.bg_pending else step.label
        SettingRow(stringResource(R.string.access_method),
            stringResource(host.method.title) + " · " + stringResource(status), "content-paste", enabled) {
            panel = Panel.Method
        }
        SettingRow(stringResource(R.string.bg_notification), stringResource(R.string.bg_notification_help),
            icon = "notifications", checked = active && host.persistent, enabled = enabled && active) {
            if (host.persistent) prompt = BackgroundPrompt.StopNotification else start(HostOption.Notification)
        }
    }
    Group(R.string.bg_directions) {
        SettingRow(stringResource(R.string.bg_pair), directions, "layers", enabled) { panel = Panel.Directions }
        SettingRow(stringResource(R.string.bg_network), stringResource(if (host.wifiOnly) R.string.bg_wifi
            else R.string.bg_any), "network-cell", enabled) { panel = Panel.Network }
        SettingRow(stringResource(R.string.bg_sms), statusLabel(host.smsEnabled), "sms", enabled) { panel = Panel.Sms }
    }
    Group(R.string.more) {
        SettingRow(stringResource(R.string.bg_system), stringResource(R.string.bg_system_hint), "settings", enabled) {
            panel = Panel.System
        }
    }
    when (panel) {
        Panel.Method -> MethodSheet(host.method, enabled, dismiss) {
            dismiss()
            save(SettingChange.Access(it))
        }
        Panel.Adb -> AdbSheet(host.setupCommand.takeIf { logs }, enabled, dismiss, onAction)
        Panel.Directions -> BackgroundSheet(R.string.bg_pair, dismiss) {
            DirectionGroup(R.string.bg_receive, "file-download", R.string.sec_apply, R.string.sec_bg_receive,
                enabled, active, host.applyReceived, receive,
                toggleAutomatic = { set(HostOption.Apply, !host.applyReceived) },
                toggleBackground = { set(HostOption.Download, !host.download) })
            DirectionGroup(R.string.bg_send, "file-upload", R.string.sec_push, R.string.sec_bg_send,
                enabled, active, host.capture, send,
                toggleAutomatic = { set(HostOption.Capture, !host.capture) },
                toggleBackground = {
                    if (host.upload) set(HostOption.Upload, false) else prompt = BackgroundPrompt.Upload
                })
            if (!active || !host.capture) Note(stringResource(R.string.access_help))
        }
        Panel.Network -> BackgroundSheet(R.string.bg_network, dismiss) {
            Group {
                SettingRow(stringResource(R.string.bg_cellular), stringResource(R.string.bg_wifi_hint),
                    checked = !host.wifiOnly, enabled = enabled && active) { set(HostOption.Wifi, !host.wifiOnly) }
            }
        }
        Panel.Sms -> BackgroundSheet(R.string.bg_sms, dismiss) { SmsSettings(host, enabled, onAction, save) }
        Panel.System -> BackgroundSheet(R.string.bg_system, dismiss) {
            Group {
                SettingRow(stringResource(R.string.bg_power), stringResource(R.string.bg_power_help),
                    checked = host.unrestricted, enabled = enabled) { power() }
                SettingRow(stringResource(R.string.bg_recents), stringResource(R.string.bg_recents_help),
                    checked = host.hidden, enabled = enabled) { set(HostOption.Recents, !host.hidden) }
                SettingRow(stringResource(R.string.sec_notifications), icon = "notifications") { visit(Destination.Notifications) }
                SettingRow(stringResource(R.string.sec_open_settings), icon = "settings") { visit(Destination.AppInfo) }
            }
        }
        null -> Unit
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
                panel = Panel.Method
            }
        }
        null -> Unit
    }
}

// Play builds remove the exemption permission and always open the system list.
// Other channels ask only after confirmation or a tap on the battery setting.
@android.annotation.SuppressLint("BatteryLife")
internal fun batterySettingsIntent(unrestricted: Boolean, packageName: String): Intent =
    if (unrestricted || BuildConfig.CHANNEL == "play")
        Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
    else Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, "package:$packageName".toUri())
