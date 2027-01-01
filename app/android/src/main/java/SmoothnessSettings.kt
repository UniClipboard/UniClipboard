package app.uniclipboard.engine

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import java.text.NumberFormat

@Composable
internal fun SmoothnessSettings(snapshot: SmoothnessSnapshot, onAction: (HomeAction) -> Unit) {
    val locale = LocalResources.current.configuration.locales[0]
    val numbers = remember(locale) { NumberFormat.getNumberInstance(locale).apply { maximumFractionDigits = 2 } }
    fun number(value: Double) = numbers.format(value)
    Group(R.string.frames_title) {
        Column(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainerLow).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                FilledTonalButton({ onAction(SectionAction.RefreshFrames) }) {
                    Text(stringResource(R.string.frames_refresh))
                }
                OutlinedButton({ onAction(SectionAction.ResetFrames) }, enabled = snapshot.overall != null) {
                    Text(stringResource(R.string.frames_reset))
                }
            }
            val rate = snapshot.refreshHz
            FrameMetric(R.string.frames_rate, if (rate == null) "—" else "${number(rate)} Hz · ${number(1000 / rate)} ms")
            val stats = snapshot.overall
            if (stats == null) Text(stringResource(R.string.frames_empty))
            else {
                FrameMetric(R.string.frames_total, numbers.format(stats.frames))
                FrameMetric(R.string.frames_hitch, "${number(stats.hitchMsPerSecond)} ms/s")
                FrameMetric(R.string.frames_jank, "${number(stats.jankyPercent)}%")
                FrameMetric(R.string.frames_percentiles, "${number(stats.p95Ms)} / ${number(stats.p99Ms)} ms")
                FrameMetric(R.string.frames_frozen, numbers.format(stats.frozen))
            }
        }
    }
    Note(stringResource(R.string.frames_note))
    if (snapshot.pages.isNotEmpty()) Group(R.string.frames_pages) {
        for ((label, stats) in snapshot.pages) {
            SettingRow(stringResource(label), stringResource(R.string.frames_summary, numbers.format(stats.frames),
                number(stats.hitchMsPerSecond), number(stats.jankyPercent)))
        }
    }
}

@Composable
private fun FrameMetric(label: Int, value: String) {
    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(stringResource(label), Modifier.padding(end = 8.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = MaterialTheme.typography.titleMedium)
    }
}
