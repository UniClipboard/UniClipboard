package app.uniclipboard.engine

import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource

@Composable
internal fun SettingsPage(state: SectionState, data: SectionData, onAction: (HomeAction) -> Unit) {
    val res = LocalResources.current
    val open: (SettingPage) -> Unit = { onAction(SectionAction.Page(it)) }
    val host = data.hostSync
    val enabled = !state.loading && !state.saving && host != null
    val save: (SettingChange) -> Unit = { onAction(SectionAction.Save(data.revision, it)) }
    Group(R.string.sec_cloud) {
        HubRow(SettingPage.Account, stringResource(R.string.sec_account_status), open)
    }
    Group(R.string.sec_clipboard_sync) {
        ClipboardSwitches(host, enabled, save, refreshing = state.loading && !state.saving)
        HubRow(SettingPage.Sync, data.name.ifBlank { stringResource(R.string.sec_sync_hint) }, open)
    }
    Note(stringResource(if (host == null) R.string.sec_profile else R.string.sec_automatic_hint))
    Group(R.string.sec_general) {
        HubRow(SettingPage.History, if (data.maxItems == 0) stringResource(R.string.sec_unlimited)
            else res.getQuantityString(R.plurals.sec_items, data.maxItems, data.maxItems), open)
        HubRow(SettingPage.Background, backgroundLabel(host), open)
        HubRow(SettingPage.Clipboard, host?.let { statusLabel(it.capture) } ?: stringResource(R.string.sec_permission_hint), open)
        val themes = ThemeChoice.entries.map { res.getString(it.label) }
        OptionRow(R.string.sec_theme, themes[state.theme.ordinal], themes, "palette") {
            onAction(SectionAction.Theme(ThemeChoice.entries[it]))
        }
        val tags = listOf("", "zh-CN", "en", "ru", "pt-BR")
        val languages = listOf(stringResource(R.string.sec_system), "简体中文", "English", "Русский", "Português (Brasil)")
        val language = tags.indexOfFirst { it.isNotEmpty() && it.substringBefore('-') == state.language.substringBefore('-') }
        OptionRow(R.string.sec_language, languages[language.coerceAtLeast(0)], languages, "public") {
            onAction(SectionAction.Language(tags[it]))
        }
        HubRow(SettingPage.Storage, formatBytes(data.maxBytes), open)
        HubRow(SettingPage.External, stringResource(R.string.ext_summary), open)
        HubRow(SettingPage.Network, runtimeLabel(data.runtime), open)
    }
    Group(R.string.sec_support) {
        SettingRow(stringResource(R.string.sec_desktop), stringResource(R.string.sec_desktop_hint), "devices") {
            onAction(SectionAction.Visit(Destination.Desktop))
        }
        HubRow(SettingPage.Diagnostics, stringResource(R.string.sec_log_hint), open)
    }
    Group(R.string.sec_other) {
        HubRow(SettingPage.Privacy, stringResource(R.string.sec_telemetry), open)
        HubRow(SettingPage.About, state.updates.available?.display ?: BuildConfig.VERSION_NAME, open)
        HubRow(SettingPage.Developer, stringResource(R.string.sec_policy) + " · " + stringResource(R.string.frames_title), open)
    }
}

@Composable
private fun HubRow(page: SettingPage, description: String, open: (SettingPage) -> Unit) {
    SettingRow(stringResource(page.title), description, page.icon) { open(page) }
}

@Composable
internal fun runtimeLabel(value: String) = stringResource(when (value) {
    "active" -> R.string.sec_active
    "suspended" -> R.string.sec_suspended
    "sync_disabled" -> R.string.sec_sync_disabled
    "not_running" -> R.string.sec_not_running
    else -> R.string.unavailable
})

@Composable
internal fun ClipboardSwitches(
    host: HostSync?, enabled: Boolean, save: (SettingChange) -> Unit, refreshing: Boolean = false,
) {
    val apply = host?.applyReceived == true
    val capture = host?.capture == true
    SettingRow(stringResource(R.string.sec_apply), icon = "file-download",
        enabled = enabled && host != null, checked = apply, keepSwitchColor = refreshing && host != null) {
        save(SettingChange.Host(HostOption.Apply, !apply))
    }
    SettingRow(stringResource(R.string.sec_push), icon = "file-upload",
        enabled = enabled && host != null, checked = capture, keepSwitchColor = refreshing && host != null) {
        save(SettingChange.Host(HostOption.Capture, !capture))
    }
}

@Composable
internal fun backgroundLabel(host: HostSync?) = stringResource(when {
    host == null -> R.string.sec_background_hint
    !host.background -> R.string.sec_off
    host.paused -> R.string.sec_suspended
    !host.persistent -> R.string.bg_light
    host.running -> R.string.sec_active
    else -> R.string.sec_not_running
})
