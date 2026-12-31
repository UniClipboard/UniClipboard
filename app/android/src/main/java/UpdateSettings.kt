package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp

@Composable
internal fun UpdateSettings(state: UpdateState, dispatch: (HomeAction) -> Unit) {
    if (!updateChecks) return
    var confirmBeta by remember { mutableStateOf(false) }
    val cancel = state.cancelPrompt
    Group {
        val offer = state.available
        val progress = state.progress
        val label = when {
            state.checking -> stringResource(R.string.up_update_checking)
            progress != null -> stringResource(R.string.up_download_downloading, (progress * 100).toInt())
            offer != null -> stringResource(R.string.up_update_updateto, offer.display)
            else -> stringResource(R.string.up_update_check)
        }
        SettingRow(label, enabled = !state.busy || progress != null) {
            dispatch(if (offer == null) UpdateAction.Check else UpdateAction.Show)
        }
        if (progress != null) SettingRow(stringResource(R.string.up_canceldownload_title)) { dispatch(UpdateAction.AskCancel) }
        if (BuildConfig.CHANNEL == "direct") {
            SettingRow(stringResource(R.string.up_autocheck_label), checked = state.auto, enabled = !state.busy) {
                dispatch(UpdateAction.Auto)
            }
        }
        SettingRow(stringResource(R.string.up_updatetobeta_label), checked = state.beta, enabled = !state.busy) {
            if (state.beta) dispatch(UpdateAction.Beta) else confirmBeta = true
        }
    }
    if (confirmBeta || cancel) {
        val dismiss = { confirmBeta = false; if (cancel) dispatch(UpdateAction.Keep) }
        AlertDialog(onDismissRequest = dismiss, title = {
            Text(stringResource(if (cancel) R.string.up_canceldownload_title else R.string.up_updatetobeta_confirmtitle))
        }, text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (cancel) Text(stringResource(R.string.up_canceldownload_message))
                else {
                    Text(stringResource(R.string.up_updatetobeta_description))
                    Text(stringResource(R.string.up_updatetobeta_warning), color = MaterialTheme.colorScheme.error)
                    Text(stringResource(R.string.up_updatetobeta_backup))
                }
            }
        }, confirmButton = {
            TextButton({
                dispatch(if (cancel) UpdateAction.Cancel else UpdateAction.Beta)
                confirmBeta = false
            }) { Text(stringResource(if (cancel) R.string.up_canceldownload_confirm else R.string.up_updatetobeta_confirm)) }
        }, dismissButton = {
            TextButton(dismiss) {
                Text(stringResource(if (cancel) R.string.up_canceldownload_dismiss else R.string.up_updatetobeta_cancel))
            }
        })
    }
}

@Composable
internal fun UpdateDialog(state: UpdateState, dispatch: (HomeAction) -> Unit) {
    val offer = state.available ?: return
    if (!state.dialog) return
    val hide = { dispatch(UpdateAction.Hide) }
    val progress = state.progress
    AlertDialog(onDismissRequest = hide, title = {
        Text(stringResource(R.string.up_update_available, offer.display))
    }, text = {
        Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (progress != null) {
                LinearProgressIndicator(progress = { progress }, modifier = Modifier.fillMaxWidth())
                Text(if (progress >= 1f) stringResource(R.string.up_download_preparinginstall)
                    else stringResource(R.string.up_download_downloading, (progress * 100).toInt()))
                Text(stringResource(R.string.up_download_progresshint))
            } else {
                Text(stringResource(R.string.up_download_currentversion, installedVersion))
                if (offer.apk == null) Text(stringResource(R.string.up_download_nosuitableapk))
                if (BuildConfig.CHANNEL == "dev") Text(stringResource(R.string.sec_test_build))
                if (offer.notes.isNotBlank()) Text(stringResource(R.string.up_download_releasenotes, offer.notes))
            }
        }
    }, confirmButton = {
        if (progress == null && offer.apk != null && BuildConfig.CHANNEL == "direct") {
            TextButton({ dispatch(UpdateAction.Direct) }) { Text(stringResource(R.string.up_download_r2)) }
            TextButton({ dispatch(UpdateAction.GitHub) }) { Text(stringResource(R.string.up_download_github)) }
        }
    }, dismissButton = {
        TextButton(hide) { Text(stringResource(if (progress == null) R.string.cancel else R.string.up_download_hideprogress)) }
    })
}
