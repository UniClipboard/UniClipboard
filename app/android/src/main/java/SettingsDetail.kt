package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp

private const val MIB = 1024L * 1024
private const val GIB = MIB * 1024

internal fun formatBytes(size: Long): String {
    val units = listOf("B", "KiB", "MiB", "GiB", "TiB")
    var value = size.toDouble()
    var index = 0
    while (value >= 1024 && index < units.lastIndex) {
        value /= 1024
        index++
    }
    return java.text.DecimalFormat("0.#").format(value) + " " + units[index]
}

@Composable
internal fun SettingsDetail(page: SettingPage, data: SectionData, enabled: Boolean,
                            onAction: (HomeAction) -> Unit, save: (SettingChange) -> Unit, section: SectionState) {
    val authorizing = section.authorizing
    val visit: (Destination) -> Unit = { onAction(SectionAction.Visit(it)) }
    val host = data.hostSync
    when (page) {
        SettingPage.Account -> {
            Group {
                SettingRow(stringResource(R.string.sec_account_status), data.signedIn?.let {
                    stringResource(if (it) R.string.sec_signed else R.string.sec_signed_out)
                } ?: "…", "account-circle")
                SettingRow(stringResource(R.string.sec_relay), statusLabel(data.relay), "cloud")
            }
            if (host != null && data.signedIn != null) {
                var confirm by remember(data.signedIn) { mutableStateOf(false) }
                Group {
                    if (data.signedIn) SettingRow(stringResource(R.string.cloud_logout), enabled = enabled) {
                        confirm = true
                    } else SettingRow(stringResource(if (authorizing) R.string.cancel else R.string.cloud_login),
                        enabled = enabled) {
                        onAction(if (authorizing) SectionAction.CancelLogin else SectionAction.Login)
                    }
                }
                if (confirm) AlertDialog(onDismissRequest = { confirm = false },
                    title = { Text(stringResource(R.string.cloud_logout)) },
                    text = { Text(stringResource(R.string.cloud_logout_hint)) },
                    confirmButton = {
                        TextButton(enabled = enabled, onClick = {
                            confirm = false
                            save(SettingChange.Logout)
                        }) { Text(stringResource(R.string.cloud_logout)) }
                    },
                    dismissButton = {
                        TextButton(onClick = { confirm = false }) { Text(stringResource(R.string.cancel)) }
                    })
                if (!data.signedIn) Note(stringResource(R.string.sec_account_hint))
            }
        }
        SettingPage.Sync -> {
            Group {
                EditRow(R.string.sec_name, data.name, enabled, "smartphone") { save(SettingChange.Name(it)) }
                for (option in SyncOption.entries) {
                    val checked = option in data.sync
                    SettingRow(stringResource(option.label), enabled = enabled, checked = checked) {
                        save(SettingChange.Sync(option, !checked))
                    }
                }
            }
            if (host == null) Note(stringResource(R.string.sec_profile))
        }
        SettingPage.History -> HistorySettings(data, enabled, save)
        SettingPage.Storage -> StorageSettings(data, enabled, save)
        SettingPage.Network -> {
            Group {
                SettingRow(stringResource(R.string.sec_runtime), runtimeLabel(data.runtime), "wifi")
                SettingRow(stringResource(R.string.sec_relay), statusLabel(data.relay), "cloud")
                SettingRow(stringResource(R.string.sec_relay_guide), icon = "open-in-new") { visit(Destination.RelayGuide) }
            }
            TransportSettings(data, enabled, save)
        }
        SettingPage.Background -> {
            Group {
                if (host == null) {
                    SettingRow(stringResource(R.string.sec_background), backgroundLabel(null), "layers")
                } else {
                    val checked = host.background && !host.paused
                    SettingRow(stringResource(R.string.sec_background), backgroundLabel(host), "layers",
                        enabled = enabled, checked = checked) {
                        if (!checked && !host.notificationGranted) visit(Destination.Notifications)
                        else save(SettingChange.Host(HostOption.Background, !checked))
                    }
                    SettingRow(stringResource(R.string.sec_bg_receive), checked = host.download, enabled = enabled) {
                        save(SettingChange.Host(HostOption.Download, !host.download))
                    }
                    SettingRow(stringResource(R.string.sec_bg_send), checked = host.upload, enabled = enabled) {
                        save(SettingChange.Host(HostOption.Upload, !host.upload))
                    }
                    SettingRow(stringResource(R.string.sec_wifi), checked = host.wifiOnly, enabled = enabled) {
                        save(SettingChange.Host(HostOption.Wifi, !host.wifiOnly))
                    }
                }
                SettingRow(stringResource(R.string.sec_notifications), icon = "notifications") { visit(Destination.Notifications) }
                SettingRow(stringResource(R.string.sec_open_settings), icon = "settings") { visit(Destination.AppInfo) }
            }
            if (host == null) Note(stringResource(R.string.sec_profile))
            else Note(stringResource(R.string.sec_bg_hint))
        }
        SettingPage.Clipboard -> {
            Group {
                ClipboardSwitches(host, enabled, save)
                SettingRow(stringResource(R.string.sec_open_settings), icon = "settings") { visit(Destination.AppInfo) }
            }
            if (host != null) AccessSettings(host, enabled, onAction, save)
            Note(stringResource(R.string.sec_manual))
        }
        SettingPage.Diagnostics -> Group {
            SettingRow(stringResource(R.string.sec_runtime), runtimeLabel(data.runtime), "wifi")
            SettingRow(stringResource(R.string.sec_level), data.localLog ?: "…", "description")
            SettingRow(stringResource(R.string.sec_remote_level), data.remoteLog ?: "…", "cloud")
            SettingRow(stringResource(R.string.sec_page_size),
                formatBytes(remember { android.system.Os.sysconf(android.system.OsConstants._SC_PAGESIZE) }), "memory")
        }
        SettingPage.Privacy -> {
            Group {
                val choice = data.telemetry
                SettingRow(stringResource(R.string.sec_telemetry), icon = "privacy-tip",
                    enabled = enabled && host != null && choice != null, checked = choice?.configured) {
                    if (choice != null) save(SettingChange.Telemetry(!choice.configured))
                }
                SettingRow(stringResource(R.string.sec_effective), choice?.let { statusLabel(it.effective) } ?: "…")
                SettingRow(stringResource(R.string.sec_capture), statusLabel(host?.capture == true), "content-paste")
                SettingRow(stringResource(R.string.sec_open_settings), icon = "settings") { visit(Destination.AppInfo) }
            }
            Note(stringResource(R.string.access_diagnostics))
        }
        SettingPage.External -> ExternalSettings(section.external, enabled, onAction)
        SettingPage.About -> {
            Column(Modifier.fillMaxWidth().padding(12.dp), horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Leading("content-paste")
                Text("UniClipboard", style = MaterialTheme.typography.headlineSmall)
                if (BuildConfig.CHANNEL == "dev") {
                    Text(stringResource(R.string.sec_test_build), color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            UpdateSettings(section.updates, onAction)
            Group {
                SettingRow(stringResource(R.string.sec_version), installedVersion)
                SettingRow(stringResource(R.string.sec_os), "Android " + android.os.Build.VERSION.RELEASE)
                SettingRow(stringResource(R.string.sec_project), icon = "open-in-new") { visit(Destination.Project) }
                SettingRow(stringResource(R.string.sec_close_app), icon = "info") { visit(Destination.AppInfo) }
            }
        }
        SettingPage.Developer -> TransportSettings(data, enabled, save)
    }
}

@Composable
private fun HistorySettings(data: SectionData, enabled: Boolean, save: (SettingChange) -> Unit) {
    val res = LocalResources.current
    Group {
        SettingRow(stringResource(R.string.sec_cleanup), enabled = enabled, checked = data.cleanup) {
            save(SettingChange.Cleanup(!data.cleanup))
        }
        val days = (listOf(0, 7, 30, 90, 180, 365) + data.days).distinct().sorted()
        val items = (listOf(0, 100, 200, 500, 1000, 2000, 5000, 10000) + data.maxItems).distinct().sorted()
        fun label(id: Int, n: Int) = if (n == 0) res.getString(R.string.sec_unlimited) else res.getQuantityString(id, n, n)
        OptionRow(R.string.sec_retention, label(R.plurals.sec_days, data.days),
            days.map { label(R.plurals.sec_days, it) }, enabled = enabled) { save(SettingChange.Days(days[it])) }
        OptionRow(R.string.sec_max_items, label(R.plurals.sec_items, data.maxItems),
            items.map { label(R.plurals.sec_items, it) }, enabled = enabled) { save(SettingChange.MaxItems(items[it])) }
    }
    Group(R.string.sec_exclude) {
        val builtins = mapOf("starred" to R.string.sec_starred, "pinned" to R.string.sec_pinned)
        for ((tag, title) in builtins) {
            val checked = tag in data.excluded
            SettingRow(stringResource(title), checked = checked, enabled = enabled) {
                save(SettingChange.Excluded(if (checked) data.excluded - tag else data.excluded + tag))
            }
        }
        val custom = data.excluded.filterNot { it in builtins }
        EditRow(R.string.sec_custom, custom.joinToString(), enabled, allowEmpty = true) { input ->
            val tags = input.split(',', '，').map { it.trim() }.filter { it.isNotEmpty() && it !in builtins }
            save(SettingChange.Excluded(data.excluded.filter { it in builtins } + tags))
        }
    }
    Note(stringResource(R.string.sec_excluded_hint))
}

@Composable
private fun StorageSettings(data: SectionData, enabled: Boolean, save: (SettingChange) -> Unit) {
    data.usage?.let { usage ->
        Group {
            SettingRow(stringResource(R.string.sec_usage), formatBytes(usage.total), "storage")
            SettingRow(stringResource(R.string.sec_database), formatBytes(usage.database))
            SettingRow(stringResource(R.string.sec_cache), formatBytes(usage.cache))
            SettingRow(stringResource(R.string.sec_stored), formatBytes(usage.files))
        }
    }
    var confirm by remember { mutableStateOf(false) }
    Group {
        val sizes = (listOf(GIB, 2 * GIB, 4 * GIB, 8 * GIB) + data.maxBytes).distinct().sorted()
        OptionRow(R.string.sec_storage_limit, formatBytes(data.maxBytes), sizes.map(::formatBytes), enabled = enabled) {
            save(SettingChange.Storage(sizes[it]))
        }
        val limits = (listOf(0L, 10 * MIB, 25 * MIB, 50 * MIB, 100 * MIB) + data.fileBytes).distinct().sorted()
        val off = statusLabel(false)
        fun limit(n: Long) = if (n == 0L) off else formatBytes(n)
        OptionRow(R.string.sec_file_limit, limit(data.fileBytes), limits.map(::limit), enabled = enabled) {
            save(SettingChange.FileLimit(limits[it]))
        }
        SettingRow(stringResource(R.string.sec_clear_previews), enabled = enabled) { confirm = true }
    }
    if (confirm) AlertDialog(onDismissRequest = { confirm = false },
        title = { Text(stringResource(R.string.sec_preview_confirm)) }, confirmButton = {
            TextButton({ confirm = false; save(SettingChange.ClearPreviews) }) { Text(stringResource(R.string.sec_clear_previews)) }
        }, dismissButton = { TextButton({ confirm = false }) { Text(stringResource(R.string.cancel)) } })
}

@Composable
private fun TransportSettings(data: SectionData, enabled: Boolean, save: (SettingChange) -> Unit) {
    val policy = data.policy
    Group(R.string.sec_policy) {
        SettingRow(stringResource(R.string.sec_enable_policy),
            if (!policy.enabled) stringResource(R.string.sec_policy_default) else null,
            checked = policy.enabled, enabled = enabled) { save(SettingChange.Policy(policy.enable(!policy.enabled))) }
        if (policy.enabled) {
            for (channel in Channel.entries) {
                val next = policy.toggle(channel)
                SettingRow(stringResource(channel.label), checked = channel in policy.channels,
                    enabled = enabled && next != policy) { save(SettingChange.Policy(next)) }
            }
            SettingRow(stringResource(R.string.sec_policy_reset), enabled = enabled) { save(SettingChange.Policy(RoutePolicy())) }
        }
    }
    if (policy.enabled && policy.channels.size == 1) Note(stringResource(R.string.sec_at_least))
    if (policy.enabled && Channel.Cloud in policy.channels && !data.relay) Note(stringResource(R.string.sec_policy_hint))
}
