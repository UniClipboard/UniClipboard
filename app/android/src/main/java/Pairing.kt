package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first

// Never put tickets in saved state, navigation arguments or generated toString methods.
internal sealed interface PairingPanel {
    class Suggest(val candidate: Suggestion) : PairingPanel
    class Input(val initial: String) : PairingPanel
    class Code(val value: String, val expires: Long) : PairingPanel
    data object Working : PairingPanel
    data object Failed : PairingPanel
    data object Review : PairingPanel
    data object Timeout : PairingPanel
}

internal sealed interface PairingAction : SectionAction {
    class Input(val initial: String = "") : PairingAction
    class Join(val value: String) : PairingAction
    data object Nearby : PairingAction
    data object Denied : PairingAction
    class Suggest(val candidate: Suggestion) : PairingAction
    class Request(val panel: PairingPanel.Suggest) : PairingAction
    data object Scan : PairingAction
    data object Show : PairingAction
    data object Cancel : PairingAction
    data object Close : PairingAction
}

internal fun pairingInput(raw: String): String? {
    val text = raw.trim()
    if (text.startsWith("unic-pair:") && text.length > "unic-pair:".length) return text
    val code = text.filterNot { it.isWhitespace() || it == '-' }
    return if (code.length == 6 && code.all { it in '0'..'9' }) code.take(3) + "-" + code.drop(3) else null
}

@Composable
internal fun PairingDialog(panel: PairingPanel, onAction: (HomeAction) -> Unit) {
    val close = { onAction(PairingAction.Close) }
    if (panel is NearbyView) {
        NearbyDialog(panel, close, onAction)
        return
    }
    var draft by remember(panel) { mutableStateOf((panel as? PairingPanel.Input)?.initial.orEmpty()) }
    AlertDialog(onDismissRequest = close, properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn),
        title = { Text(stringResource(R.string.pair_title)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                when (panel) {
                    is PairingPanel.Code -> {
                        var remaining by remember(panel) { mutableLongStateOf(0) }
                        LaunchedEffect(panel) {
                            do {
                                remaining = (panel.expires - System.currentTimeMillis()).coerceAtLeast(0)
                                if (remaining > 0) delay(minOf(remaining, 1000L))
                            } while (remaining > 0)
                            close()
                        }
                        if (remaining > 0) {
                            Text(panel.value, style = MaterialTheme.typography.headlineLarge)
                            Text("${(remaining + 999) / 1000} s")
                        }
                        Text(stringResource(R.string.pair_review))
                    }
                    is PairingPanel.Input -> {
                        if (panel.initial.isBlank()) {
                            val focus = remember { FocusRequester() }
                            val keyboard = LocalSoftwareKeyboardController.current
                            val window = LocalWindowInfo.current
                            LaunchedEffect(panel) {
                                snapshotFlow { window.isWindowFocused }.first { it }
                                focus.requestFocus()
                                keyboard?.show()
                            }
                            OutlinedTextField(draft, { draft = it }, Modifier.focusRequester(focus), singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                            visualTransformation = PasswordVisualTransformation(),
                            label = { Text(stringResource(R.string.pair_enter)) })
                        }
                        Text(stringResource(R.string.pair_review))
                    }
                    is NearbyView -> Unit
                    is PairingPanel.Suggest -> {
                        Text(panel.candidate.name, style = MaterialTheme.typography.titleMedium)
                        Text(stringResource(R.string.candidate_hint))
                    }
                    PairingPanel.Working -> CircularProgressIndicator()
                    PairingPanel.Review -> Text(stringResource(R.string.pair_review))
                    PairingPanel.Failed -> Text(stringResource(R.string.pair_failed))
                    PairingPanel.Timeout -> Text(stringResource(R.string.pair_timeout))
                }
            }
        }, confirmButton = {
            when (panel) {
                is PairingPanel.Suggest -> TextButton({ onAction(PairingAction.Request(panel)) }) {
                    Text(stringResource(R.string.pair_join))
                }
                is PairingPanel.Input -> TextButton({ onAction(PairingAction.Join(draft)) },
                    enabled = pairingInput(draft) != null) { Text(stringResource(R.string.pair_join)) }
                is PairingPanel.Code -> TextButton({ onAction(PairingAction.Cancel) }) {
                    Text(stringResource(R.string.pair_cancel))
                }
                else -> Unit
            }
        }, dismissButton = { TextButton(close) { Text(stringResource(R.string.close)) } })
}

@Composable
internal fun DeviceReview(device: DeviceRow, enabled: Boolean, save: (SettingChange) -> Unit) {
    var confirm by remember(device) { mutableStateOf<Int?>(null) }
    if (device.canReviewCode || device.trusted) Group {
        if (device.canReviewCode) SettingRow(stringResource(R.string.pair_approve), enabled = enabled) {
            confirm = R.string.pair_approve
        }
        if (device.trusted) SettingRow(stringResource(R.string.pair_forget), enabled = enabled) {
            confirm = R.string.pair_forget
        }
    }
    confirm?.let { title ->
        val approve = title == R.string.pair_approve
        AlertDialog(onDismissRequest = { confirm = null },
            title = { Text(stringResource(title)) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(device.name)
                    Text(device.fingerprint)
                    Text(stringResource(if (approve) R.string.pair_verify else R.string.pair_remove))
                }
            },
            confirmButton = {
                TextButton({
                    confirm = null
                    save(if (approve) SettingChange.Approve(device) else SettingChange.Forget(device))
                }, enabled = enabled) { Text(stringResource(title)) }
            },
            dismissButton = { TextButton({ confirm = null }) { Text(stringResource(R.string.cancel)) } })
    }
}
