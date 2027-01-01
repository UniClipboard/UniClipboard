package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import java.text.DateFormat
import java.util.Date

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ReportSheet(panel: ReportPanel, onAction: (HomeAction) -> Unit) {
    ModalBottomSheet(
        onDismissRequest = { onAction(ReportAction.Dismiss) },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = MaterialTheme.colorScheme.surfaceContainerLow,
    ) {
        ReportContent(panel, onAction)
    }
}

@Composable
private fun ReportContent(panel: ReportPanel, onAction: (HomeAction) -> Unit) {
    val row = panel.selected
    val preview = panel.preview
    val enabled = !panel.busy
    val colors = MaterialTheme.colorScheme
    val date = remember { DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.SHORT) }
    var confirming by remember(panel) { mutableStateOf(false) }
    fun send(operation: ReportOperation) = onAction(ReportAction.Command(panel, operation))
    val scroll = key(panel.index, preview != null) { rememberScrollState() }
    Column(Modifier.fillMaxWidth().verticalScroll(scroll).padding(horizontal = 24.dp).padding(bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Text(stringResource(R.string.report_title), style = MaterialTheme.typography.headlineSmall)
        when {
            preview != null -> {
                ReportPreview(preview)
                Button({ send(ReportOperation.Upload) }, Modifier.fillMaxWidth().heightIn(min = 48.dp)
                    .testTag("support-report-upload"), enabled = enabled) {
                    Glyph("file-upload", 20, material = true)
                    Spacer(Modifier.width(8.dp))
                    Text(stringResource(R.string.report_upload))
                }
            }
            row != null -> {
                Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(24.dp), color = colors.primaryContainer) {
                    Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (row.deleting) Text(stringResource(R.string.report_deleting))
                        else if (row.id.isBlank()) Text(stringResource(R.string.report_unconfirmed))
                        else {
                            Text(stringResource(R.string.report_send_id))
                            Text(row.id, Modifier.testTag("support-report-id"), style = MaterialTheme.typography.titleLarge)
                            Text(stringResource(R.string.report_expires, date.format(Date(row.expires))))
                        }
                    }
                }
                if (row.deleting) {
                    Button({ send(ReportOperation.Delete) }, Modifier.fillMaxWidth(), enabled = enabled) {
                        Text(stringResource(R.string.report_retry_delete))
                    }
                } else {
                    val copy = row.id.isNotBlank()
                    val sheet = LocalView.current
                    Button({
                        if (copy) onAction(ReportAction.Command(panel, ReportOperation.Copy) {
                            sheet.isAttachedToWindow && sheet.hasWindowFocus()
                        }) else send(ReportOperation.Check)
                    },
                        Modifier.fillMaxWidth(), enabled = enabled) {
                        Text(stringResource(if (copy) R.string.report_copy else R.string.report_check))
                    }
                    if (row.retry) OutlinedButton({ send(ReportOperation.Retry) }, Modifier.fillMaxWidth(), enabled = enabled) {
                        Text(stringResource(R.string.report_retry))
                    }
                    TextButton({ confirming = true }, enabled = enabled) {
                        Text(stringResource(R.string.report_delete), color = colors.error)
                    }
                }
            }
            !panel.busy -> {
                Button({ send(ReportOperation.Prepare) }, Modifier.fillMaxWidth()) {
                    Text(stringResource(R.string.report_new))
                }
                if (panel.records.isNotEmpty()) Group(R.string.report_history) {
                    panel.records.forEachIndexed { index, item ->
                        val title = when {
                            item.deleting -> stringResource(R.string.report_deleting)
                            item.id.isBlank() -> stringResource(R.string.report_pending)
                            else -> item.id
                        }
                        SettingRow(title, date.format(Date(item.created)), "description") {
                            onAction(ReportAction.Command(panel, ReportOperation.Select, index))
                        }
                    }
                }
            }
        }
        if (panel.busy) {
            LinearProgressIndicator(Modifier.fillMaxWidth())
            Note(stringResource(R.string.report_working))
        } else panel.status?.let { Note(stringResource(it)) }
        if ((row != null || preview != null) && panel.records.isNotEmpty()) {
            OutlinedButton({ send(ReportOperation.History) }, Modifier.fillMaxWidth(), enabled = enabled) {
                Text(stringResource(R.string.report_history))
            }
        }
    }
    if (confirming) AlertDialog(
        onDismissRequest = { confirming = false },
        title = { Text(stringResource(R.string.report_delete_title)) },
        text = { Text(stringResource(R.string.report_delete_info)) },
        confirmButton = {
            TextButton({ confirming = false; send(ReportOperation.Delete) }) {
                Text(stringResource(R.string.report_delete), color = colors.error)
            }
        },
        dismissButton = { TextButton({ confirming = false }) { Text(stringResource(R.string.cancel)) } },
    )
}

@Composable
private fun ReportPreview(preview: ReportSummary) {
    val colors = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(stringResource(R.string.report_window), style = MaterialTheme.typography.bodyLarge)
        Text(stringResource(R.string.report_summary, preview.count, formatBytes(preview.bytes)),
            Modifier.testTag("support-report-summary"), style = MaterialTheme.typography.titleMedium, color = colors.primary)
        if (preview.partial) Text(stringResource(R.string.report_partial))
    }
    HorizontalDivider()
    Detail("lock", R.string.report_privacy)
    Detail("group", R.string.report_recipient)
    Detail("access-time", R.string.report_retention)
}

@Composable
private fun Detail(icon: String, label: Int) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Glyph(icon, 20, MaterialTheme.colorScheme.primary, material = true)
        Text(stringResource(label), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
