package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun SectionContent(home: HomeUiState, rootScroll: ScrollState, onAction: (HomeAction) -> Unit) {
    val state = home.section
    val device = state.data?.devices?.find { it.id == state.selectedDevice }
    val title = state.page?.title ?: state.tab.label
    val scroll = if (state.atRoot) rootScroll else key(state.page, state.selectedDevice) { rememberScrollState() }
    val busy = state.loading || state.saving
    state.pairing?.let { PairingDialog(it, onAction) }
    state.reports?.let { ReportSheet(it, onAction) }
    Column(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding().imePadding()) {
        Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(end = 4.dp),
            verticalAlignment = Alignment.CenterVertically) {
            if (!state.atRoot) Action("arrow-back", stringResource(R.string.back)) { onAction(SectionAction.Back) }
            Text(stringResource(title), Modifier.weight(1f).padding(start = if (state.atRoot) 20.dp else 4.dp)
                .semantics { heading() }, style = if (state.atRoot) MaterialTheme.typography.headlineMedium
                else MaterialTheme.typography.titleLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (busy) CircularProgressIndicator(Modifier.padding(14.dp).size(20.dp), strokeWidth = 2.dp)
            else if (home.ready) Action("refresh", stringResource(R.string.sec_refresh)) { onAction(SectionAction.Refresh) }
        }
        if (home.failed || state.failed) {
            Column(Modifier.fillMaxWidth().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(stringResource(R.string.sec_refresh_error))
                Button({ onAction(if (home.failed) HomeAction.Retry else SectionAction.Refresh) }) {
                    Text(stringResource(R.string.reload))
                }
            }
        } else if (!home.ready || state.data == null) {
            if (!busy) Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
        } else key(state.tab, state.page, state.selectedDevice) {
            Column(Modifier.fillMaxSize().verticalScroll(scroll).padding(horizontal = 16.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp)) {
                val save: (SettingChange) -> Unit = { onAction(SectionAction.Save(state.data.revision, it)) }
                when {
                    state.selectedDevice != null -> DeviceDetails(device, !busy, save)
                    state.tab == AppTab.Devices -> DevicesPage(state.data, state.loading, state.saving, onAction, save)
                    state.page != null -> SettingsDetail(state.page, state.data, !busy, onAction, save, state)
                    else -> SettingsPage(state, state.data, onAction)
                }
                Spacer(Modifier.height(if (state.atRoot) 96.dp else 12.dp))
            }
        }
    }
}

@Composable
internal fun Group(title: Int? = null, content: @Composable ColumnScope.() -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (title != null) Text(stringResource(title), Modifier.padding(start = 14.dp).semantics { heading() },
            color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.labelLarge)
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(24.dp)),
            verticalArrangement = Arrangement.spacedBy(2.dp), content = content)
    }
}

@Composable
internal fun Leading(icon: String) {
    val c = MaterialTheme.colorScheme
    Box(Modifier.size(40.dp).background(c.secondaryContainer, CircleShape), Alignment.Center) {
        Glyph(icon, 22, c.onSecondaryContainer, material = true)
    }
}

@Composable
internal fun SettingRow(
    title: String, summary: String? = null, icon: String? = null, enabled: Boolean = true,
    checked: Boolean? = null, avatar: (@Composable () -> Unit)? = null,
    keepSwitchColor: Boolean = false, trailing: (@Composable () -> Unit)? = null, click: (() -> Unit)? = null,
) {
    val c = MaterialTheme.colorScheme
    val interaction = when {
        checked != null -> Modifier.toggleable(checked, enabled && click != null, Role.Switch) { click?.invoke() }
        click != null -> Modifier.clickable(enabled = enabled, role = Role.Button, onClick = click)
        else -> Modifier
    }
    Row(Modifier.fillMaxWidth().background(c.surfaceContainerLow, RoundedCornerShape(4.dp))
        .then(interaction).heightIn(min = 64.dp).padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
        if (avatar != null) avatar() else if (icon != null) Leading(icon)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.bodyLarge, color = c.onSurface,
                maxLines = if (avatar != null && LocalDensity.current.fontScale <= 1.3f) 1 else Int.MAX_VALUE,
                overflow = TextOverflow.Ellipsis)
            if (!summary.isNullOrBlank()) Text(summary, style = MaterialTheme.typography.bodyMedium,
                color = c.onSurfaceVariant, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
        // The row owns input and accessibility. A transient read must not dim a known value.
        if (checked != null) Switch(checked, null, enabled = (enabled || keepSwitchColor) && click != null)
        else if (trailing != null) trailing()
        else if (click != null) Glyph("chevron-forward", 18, c.onSurfaceVariant)
    }
}

@Composable
internal fun OptionRow(title: Int, value: String, options: List<String>, icon: String? = null,
                       enabled: Boolean = true, select: (Int) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    Box {
        SettingRow(stringResource(title), value, icon, enabled) { expanded = true }
        DropdownMenu(expanded, { expanded = false }) {
            options.forEachIndexed { i, text ->
                DropdownMenuItem(text = { Text(text) }, onClick = { expanded = false; select(i) },
                    trailingIcon = { if (value == text) Glyph("checkmark", 20, MaterialTheme.colorScheme.primary) })
            }
        }
    }
}

@Composable
internal fun EditRow(title: Int, value: String, enabled: Boolean, icon: String? = null,
                     allowEmpty: Boolean = false, save: (String) -> Unit) {
    var draft by remember(value) { mutableStateOf<String?>(null) }
    SettingRow(stringResource(title), value.takeIf { it.isNotBlank() }, icon, enabled) { draft = value }
    draft?.let { text ->
        AlertDialog(onDismissRequest = { draft = null }, title = { Text(stringResource(title)) },
            text = {
                OutlinedTextField(text, { draft = it }, singleLine = true,
                    placeholder = { Text(stringResource(if (allowEmpty) R.string.sec_custom else R.string.sec_name_hint)) })
            }, confirmButton = {
                TextButton({ draft = null; save(text.trim()) }, enabled = enabled && (allowEmpty || text.isNotBlank())) {
                    Text(stringResource(R.string.save))
                }
            }, dismissButton = { TextButton({ draft = null }) { Text(stringResource(R.string.cancel)) } })
    }
}

@Composable
internal fun statusLabel(enabled: Boolean) = stringResource(if (enabled) R.string.sec_on else R.string.sec_off)

@Composable
internal fun Note(text: String) {
    Text(text, Modifier.padding(horizontal = 14.dp), style = MaterialTheme.typography.bodyMedium,
        color = MaterialTheme.colorScheme.onSurfaceVariant)
}
