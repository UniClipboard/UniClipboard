package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun BackgroundSheet(
    title: Int, dismiss: () -> Unit, closeLabel: Int = R.string.done,
    closeRequested: Boolean = false, footer: @Composable (canAct: () -> Boolean) -> Unit = {},
    content: @Composable ColumnScope.() -> Unit,
) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var closing by remember { mutableStateOf(false) }
    if (closeRequested || closing) {
        LaunchedEffect(sheet) {
            sheet.hide()
            if (!sheet.isVisible) dismiss()
        }
    }
    ModalBottomSheet(dismiss, sheetState = sheet,
        sheetGesturesEnabled = !closing && !closeRequested,
        containerColor = MaterialTheme.colorScheme.surfaceContainer) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp).padding(bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(stringResource(title), Modifier.weight(1f).semantics { heading() },
                    style = MaterialTheme.typography.titleLarge)
                TextButton({ closing = true }) { Text(stringResource(closeLabel)) }
            }
            Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(16.dp), content = content)
            footer { !closing && !closeRequested && sheet.targetValue != SheetValue.Hidden }
        }
    }
}

@Composable
internal fun DirectionGroup(title: Int, icon: String, automatic: Int, background: Int,
                            enabled: Boolean, active: Boolean, automaticOn: Boolean, backgroundOn: Boolean,
                            toggleAutomatic: () -> Unit, toggleBackground: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Glyph(icon, 18, colors.primary, material = true)
            Text(stringResource(title), Modifier.semantics { heading() },
                style = MaterialTheme.typography.labelLarge, color = colors.primary)
        }
        Surface(shape = RoundedCornerShape(24.dp), color = colors.surface) {
            Column {
                DirectionSwitch(automatic, automaticOn, enabled, toggleAutomatic)
                HorizontalDivider(Modifier.padding(horizontal = 20.dp), color = colors.outlineVariant)
                DirectionSwitch(background, backgroundOn, enabled && active && automaticOn, toggleBackground)
            }
        }
    }
}

@Composable
private fun DirectionSwitch(title: Int, checked: Boolean, enabled: Boolean, toggle: () -> Unit) {
    Row(Modifier.fillMaxWidth().toggleable(checked, enabled, Role.Switch) { toggle() }
        .heightIn(min = 76.dp).padding(horizontal = 20.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(title), Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        Switch(checked, null, enabled = enabled)
    }
}

internal val ClipboardAccessMethod.title: Int get() = when (this) {
    ClipboardAccessMethod.SHIZUKU -> R.string.access_shizuku
    ClipboardAccessMethod.OVERLAY_EVENT -> R.string.access_event
    ClipboardAccessMethod.OVERLAY_POLLING -> R.string.access_poll
}

@Composable
internal fun MethodSheet(current: ClipboardAccessMethod, enabled: Boolean, dismiss: () -> Unit,
                         select: (ClipboardAccessMethod) -> Unit) {
    var selected by remember(current) { mutableStateOf(current) }
    val colors = MaterialTheme.colorScheme
    val compact = with(LocalDensity.current) { LocalWindowInfo.current.containerSize.height.toDp() < 520.dp * fontScale }
    val details = when (selected) {
        ClipboardAccessMethod.SHIZUKU -> R.string.bg_shizuku
        ClipboardAccessMethod.OVERLAY_EVENT -> R.string.bg_event
        ClipboardAccessMethod.OVERLAY_POLLING -> R.string.bg_poll
    }
    BackgroundSheet(R.string.access_method, dismiss, R.string.cancel, footer = { canAct ->
        if (!compact) key(selected) {
            Text(stringResource(details), Modifier.heightIn(max = 128.dp).verticalScroll(rememberScrollState()),
                minLines = 4, style = MaterialTheme.typography.bodyMedium, color = colors.onSurfaceVariant)
        }
        Button({ if (canAct()) select(selected) }, Modifier.fillMaxWidth().heightIn(min = 52.dp),
            enabled = enabled && selected != current && canAct()) {
            Text(if (selected == current) stringResource(R.string.bg_current)
                else stringResource(R.string.bg_switch, stringResource(selected.title)))
        }
    }) {
        if (!compact) Text(stringResource(R.string.bg_choose), style = MaterialTheme.typography.bodyMedium)
        Column(Modifier.selectableGroup(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            for (method in ClipboardAccessMethod.entries.reversed()) {
                val picked = method == selected
                val summary = when (method) {
                    ClipboardAccessMethod.SHIZUKU -> R.string.bg_shizuku_short
                    ClipboardAccessMethod.OVERLAY_EVENT -> R.string.bg_event_short
                    ClipboardAccessMethod.OVERLAY_POLLING -> R.string.bg_poll_short
                }
                Surface(shape = RoundedCornerShape(22.dp), color = colors.surface,
                    border = if (picked) BorderStroke(2.dp, colors.primary) else null) {
                    Row(Modifier.fillMaxWidth().selectable(picked, enabled, Role.RadioButton) { selected = method }
                        .heightIn(min = 86.dp).padding(horizontal = 20.dp, vertical = 14.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text(stringResource(method.title), Modifier.weight(1f, fill = false),
                                    style = MaterialTheme.typography.titleMedium)
                                if (method == current) Text(stringResource(R.string.bg_current),
                                    Modifier.background(colors.secondaryContainer, RoundedCornerShape(12.dp))
                                        .padding(horizontal = 8.dp, vertical = 3.dp),
                                    color = colors.onSecondaryContainer, style = MaterialTheme.typography.labelMedium)
                            }
                            Text(stringResource(summary), style = MaterialTheme.typography.bodyMedium,
                                color = colors.onSurfaceVariant)
                        }
                        RadioButton(picked, null, enabled = enabled)
                    }
                }
                if (compact && picked) Text(stringResource(details), style = MaterialTheme.typography.bodyMedium,
                    color = colors.onSurfaceVariant)
            }
        }
    }
}

@Composable
internal fun AdbSheet(command: String?, enabled: Boolean, dismiss: () -> Unit, onAction: (HomeAction) -> Unit) {
    var displayed by remember { mutableStateOf(command.orEmpty()) }
    if (command != null) SideEffect { displayed = command }
    BackgroundSheet(R.string.bg_adb_title, dismiss, closeRequested = command == null, footer = { canAct ->
        Button({ if (canAct()) onAction(SectionAction.Refresh) }, Modifier.fillMaxWidth().heightIn(min = 52.dp),
            enabled = enabled && canAct()) { Text(stringResource(R.string.bg_check)) }
    }) {
        Group {
            SettingRow(stringResource(R.string.bg_overlay_ready), icon = "check-circle")
            SettingRow(stringResource(R.string.bg_connect), stringResource(R.string.bg_usb), "smartphone")
            SettingRow(stringResource(R.string.bg_command), stringResource(R.string.access_logs), "content-paste")
        }
        Text(command ?: displayed, style = MaterialTheme.typography.bodyMedium)
        OutlinedButton({ onAction(SectionAction.CopySetup) }, enabled = enabled && command != null) {
            Text(stringResource(R.string.bg_copy))
        }
    }
}
