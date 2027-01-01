package app.uniclipboard.engine

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp

private const val MIB = 1024L * 1024
private const val GIB = MIB * 1024

@Composable
internal fun StorageSettings(data: SectionData, enabled: Boolean, save: (SettingChange) -> Unit) {
    var confirm by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        StorageOverview(data.usage)
        Column(Modifier.padding(top = 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Group {
                StorageLimit(R.string.sec_storage_limit, data.maxBytes, listOf(GIB, 2 * GIB, 4 * GIB, 8 * GIB),
                    enabled) { save(SettingChange.Storage(it)) }
                SettingRow(stringResource(R.string.sec_clear_previews), enabled = enabled, trailing = {
                    Text(stringResource(R.string.sec_clear_action), color = MaterialTheme.colorScheme.primary,
                        style = MaterialTheme.typography.labelLarge)
                }) { confirm = true }
            }
            Note(stringResource(R.string.sec_storage_hint))
        }
        Group {
            StorageLimit(R.string.sec_file_limit, data.fileBytes, listOf(0L, 10 * MIB, 25 * MIB, 50 * MIB, 100 * MIB),
                enabled, stringResource(R.string.sec_files_disabled)) { save(SettingChange.FileLimit(it)) }
        }
    }
    if (confirm) AlertDialog(onDismissRequest = { confirm = false },
        title = { Text(stringResource(R.string.sec_preview_confirm)) },
        text = { Text(stringResource(R.string.sec_preview_message)) },
        confirmButton = {
            TextButton(enabled = enabled, onClick = {
                confirm = false
                save(SettingChange.ClearPreviews)
            }) { Text(stringResource(R.string.sec_storage_confirm)) }
        }, dismissButton = { TextButton({ confirm = false }) { Text(stringResource(R.string.cancel)) } })
}

@Composable
private fun StorageLimit(title: Int, current: Long, presets: List<Long>, enabled: Boolean,
                         disabled: String? = null, select: (Long) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    fun label(bytes: Long) = if (bytes == 0L && disabled != null) disabled else formatBytes(bytes)
    Box(contentAlignment = Alignment.BottomEnd) {
        SettingRow(stringResource(title), enabled = enabled, trailing = {
            Text(label(current), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Glyph("chevron-down", 18, MaterialTheme.colorScheme.onSurfaceVariant)
        }) { expanded = true }
        DropdownMenu(expanded, { expanded = false }) {
            for (bytes in (presets + current).distinct().sorted()) {
                DropdownMenuItem(text = { Text(label(bytes)) }, onClick = {
                    expanded = false
                    if (enabled && bytes != current) select(bytes)
                }, trailingIcon = {
                    if (bytes == current) Glyph("checkmark", 20, MaterialTheme.colorScheme.primary)
                })
            }
        }
    }
}

private data class Category(val title: Int, val bytes: Long?, val color: Color)

@Composable
private fun StorageOverview(usage: StorageUsage?) {
    val colors = MaterialTheme.colorScheme
    val other = usage?.run { (total - received - database - cache - (app ?: 0L)).coerceAtLeast(0L) }
    val categories = listOf(
        Category(R.string.sec_stored, usage?.received, colors.primary),
        Category(R.string.sec_database, usage?.database, colors.tertiary),
        Category(R.string.sec_cache, usage?.cache, colors.secondary),
        Category(R.string.sec_app_size, usage?.app, colors.primaryContainer),
        Category(R.string.sec_other_size, other, colors.outline),
    )
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(28.dp), color = colors.surfaceContainer) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Column {
                Text(usage?.let { formatBytes(it.total) } ?: "—", style = MaterialTheme.typography.headlineMedium)
                Text(stringResource(if (usage != null && usage.app == null) R.string.sec_local_usage else R.string.sec_usage),
                    color = colors.onSurfaceVariant)
            }
            val total = categories.sumOf { it.bytes ?: 0L }
            Row(Modifier.fillMaxWidth().height(12.dp).clip(CircleShape)
                .then(if (total == 0L) Modifier.background(colors.surfaceContainerHighest) else Modifier),
                horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                for (category in categories) {
                    val bytes = category.bytes ?: continue
                    if (bytes > 0) Spacer(Modifier.weight(bytes.toFloat() / total).fillMaxHeight().background(category.color))
                }
            }
            CompositionLocalProvider(LocalTextStyle provides MaterialTheme.typography.labelMedium) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    for (category in categories) {
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Spacer(Modifier.size(8.dp).background(category.color, CircleShape))
                            Text(stringResource(category.title), Modifier.weight(1f))
                            Text(category.bytes?.let(::formatBytes) ?: "—")
                        }
                    }
                }
            }
        }
    }
}
