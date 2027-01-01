package app.uniclipboard.engine

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import org.json.JSONObject

internal data class ExternalConfig(
    val enabled: Boolean, val host: String, val port: String,
    val read: Boolean, val write: Boolean, val listening: Boolean = false, val bindError: Boolean = false,
) {
    fun encode() = JSONObject().put("enabled", enabled).put("listen", "$host:$port")
        .put("allow_read", read).put("allow_write", write).toString()

    companion object {
        fun validPort(value: String) = value.matches(Regex("[1-9][0-9]{0,4}")) && value.toInt() <= 65535

        fun parse(raw: String): ExternalConfig {
            val json = JSONObject(raw)
            val listen = json.getString("listen")
            return ExternalConfig(json.getBoolean("enabled"), listen.substringBeforeLast(':'),
                listen.substringAfterLast(':'), json.getBoolean("allow_read"), json.getBoolean("allow_write"),
                json.optBoolean("listening"), json.optString("listen_error").isNotEmpty())
        }
    }
}

// Identity binds confirmations to one visible snapshot. Never stringify the secret.
internal class ExternalPanel(val config: ExternalConfig? = null, val token: String? = null, val failed: Boolean = false) {
    companion object { val Empty = ExternalPanel() }
}

internal sealed class ExternalAction(val owner: ExternalPanel) : SectionAction {
    class Save(owner: ExternalPanel, val next: ExternalConfig) : ExternalAction(owner)
    class Token(owner: ExternalPanel, val rotate: Boolean) : ExternalAction(owner)
    class Hide(owner: ExternalPanel) : ExternalAction(owner)
    class Refresh(owner: ExternalPanel) : ExternalAction(owner)

    fun command(): String? = when (this) {
        is Refresh -> owner.config?.takeIf { it.bindError }?.encode() ?: "status"
        is Hide -> null
        is Token -> if (owner.config == null) null else if (rotate) "rotate" else "show"
        is Save -> if (owner.config != null && ExternalConfig.validPort(next.port) &&
            next.host in listOf("127.0.0.1", "localhost", "[::1]", "0.0.0.0")) next.encode() else null
    }
}

private enum class Prompt { Host, Enable, Port, Rotate }

@Composable
internal fun ExternalSettings(panel: ExternalPanel, enabled: Boolean, dispatch: (HomeAction) -> Unit) {
    val config = panel.config
    var prompt by remember(panel) { mutableStateOf<Prompt?>(null) }
    fun save(next: ExternalConfig) = dispatch(ExternalAction.Save(panel, next))
    val status = when {
        panel.failed -> R.string.ext_error
        config == null -> R.string.ext_loading
        config.bindError -> R.string.ext_bind
        config.listening -> R.string.ext_listening
        config.enabled -> R.string.ext_paused
        else -> R.string.ext_off
    }
    Group {
        if (config != null) {
            SettingRow(stringResource(R.string.ext_enabled), enabled = enabled, checked = config.enabled) {
                if (!config.enabled && config.host == "0.0.0.0") prompt = Prompt.Enable
                else save(config.copy(enabled = !config.enabled))
            }
            SettingRow(stringResource(R.string.ext_allow_read), enabled = enabled, checked = config.read) {
                save(config.copy(read = !config.read))
            }
            SettingRow(stringResource(R.string.ext_allow_write), enabled = enabled, checked = config.write) {
                save(config.copy(write = !config.write))
            }
        }
        SettingRow(stringResource(R.string.ext_refresh), stringResource(status), enabled = enabled) {
            dispatch(ExternalAction.Refresh(panel))
        }
    }
    Note(stringResource(R.string.ext_summary))
    if (config == null) return
    Group {
        SettingRow(stringResource(R.string.ext_host), config.host, enabled = enabled) { prompt = Prompt.Host }
        SettingRow(stringResource(R.string.ext_port), config.port, enabled = enabled) { prompt = Prompt.Port }
        SettingRow(stringResource(R.string.ext_show), enabled = enabled) { dispatch(ExternalAction.Token(panel, false)) }
        SettingRow(stringResource(R.string.ext_rotate), enabled = enabled) { prompt = Prompt.Rotate }
    }
    Note(stringResource(R.string.ext_warning))
    panel.token?.let { secret ->
        val hide = { dispatch(ExternalAction.Hide(panel)) }
        AlertDialog(onDismissRequest = hide,
            properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn),
            title = { Text(stringResource(R.string.ext_token)) },
            text = { Text(secret, Modifier.verticalScroll(rememberScrollState())) },
            confirmButton = { TextButton(hide) { Text(stringResource(R.string.ext_hide)) } })
    }
    val kind = prompt ?: return
    var port by remember(kind) { mutableStateOf(config.port) }
    val valid = ExternalConfig.validPort(port)
    val title = when (kind) {
        Prompt.Host -> R.string.ext_host
        Prompt.Port -> R.string.ext_port
        Prompt.Rotate -> R.string.ext_rotate
        Prompt.Enable -> R.string.ext_enabled
    }
    AlertDialog(onDismissRequest = { prompt = null }, title = { Text(stringResource(title)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                if (kind == Prompt.Port) {
                    OutlinedTextField(port, { port = it }, singleLine = true, isError = !valid,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
                    if (!valid) Text(stringResource(R.string.ext_invalid), color = MaterialTheme.colorScheme.error)
                } else {
                    Text(stringResource(if (kind == Prompt.Rotate) R.string.ext_revoke else R.string.ext_warning))
                    if (kind == Prompt.Host) for (host in listOf("127.0.0.1", "0.0.0.0")) {
                        TextButton({ prompt = null; save(config.copy(host = host)) }, enabled = enabled) { Text(host) }
                    }
                }
            }
        }, confirmButton = {
            if (kind != Prompt.Host) TextButton({
                prompt = null
                when (kind) {
                    Prompt.Rotate -> dispatch(ExternalAction.Token(panel, true))
                    Prompt.Enable -> save(config.copy(enabled = true))
                    Prompt.Port -> save(config.copy(port = port))
                    Prompt.Host -> Unit
                }
            }, enabled = enabled && (kind != Prompt.Port || valid)) {
                Text(stringResource(if (kind == Prompt.Port) R.string.save else title))
            }
        }, dismissButton = { TextButton({ prompt = null }) { Text(stringResource(R.string.cancel)) } })
}
