package app.uniclipboard.engine

import android.Manifest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull
import android.app.Activity
import android.content.Intent
import android.view.Choreographer
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.LocalView
import androidx.lifecycle.compose.LifecycleResumeEffect

@Composable
private fun ObserveFrames(monitor: SmoothnessMonitor, page: Int) {
    val view = LocalView.current
    val currentPage by rememberUpdatedState(page)
    LifecycleResumeEffect(view, monitor) {
        val clock = Choreographer.getInstance()
        val callback = object : Choreographer.FrameCallback {
            override fun doFrame(frameTimeNanos: Long) {
                val display = view.display
                if (display != null) monitor.frame(frameTimeNanos, display.refreshRate, currentPage)
                else monitor.pause()
                clock.postFrameCallback(this)
            }
        }
        clock.postFrameCallback(callback)
        onPauseOrDispose {
            clock.removeFrameCallback(callback)
            monitor.pause()
        }
    }
}

@Composable
internal fun HomeRoute(model: HomeViewModel) {
    val context = LocalContext.current
    val focus = LocalFocusManager.current
    val resources = LocalResources.current
    val scanner = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val text = result.data?.getStringExtra("unic.qr.value")
        if (result.resultCode == Activity.RESULT_OK && text != null && pairingInput(text) != null) {
            model.onAction(PairingAction.Input(text), 0)
        } else if (result.resultCode != Activity.RESULT_CANCELED) {
            Toast.makeText(context, R.string.pair_failed, Toast.LENGTH_SHORT).show()
        }
    }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted && !BuildConfig.LAB && model.uiState.section.tab == AppTab.Devices) {
            val intent = Intent().setClassName(context, "app.uniclipboard.engine.PairingQRScannerActivity")
                .putExtra("unic.qr.cancel_label", resources.getString(R.string.cancel))
                .putExtra("unic.qr.hint", resources.getString(R.string.pair_scan))
            scanner.launch(intent)
        } else if (!granted) Toast.makeText(context, R.string.pair_failed, Toast.LENGTH_SHORT).show()
    }
    val sms = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        // Returning from a permission dialog never enables capture. A fresh user action is required.
        if (!granted) Toast.makeText(context, R.string.access_sms_denied, Toast.LENGTH_SHORT).show()
        model.onAction(SectionAction.Refresh, 0)
    }
    val send = model.send
    val state = model.uiState
    ObserveFrames(model.smoothness, state.framePage)
    val nextShare = model.nextShare
    val window = androidx.compose.ui.platform.LocalWindowInfo.current
    val canPresent = state.ready && !state.send.busy && state.send.panel == null &&
        !state.section.saving && !state.overlays.saving && !state.deleting
    // A bottom sheet owns a separate window until its dismissal completes.
    var scanPending by remember { mutableStateOf(false) }
    LaunchedEffect(scanPending, state.section.tab, state.ready) {
        if (!scanPending) return@LaunchedEffect
        if (state.ready && state.section.tab == AppTab.Devices) {
            val focused = withTimeoutOrNull(2000L) { snapshotFlow { window.isWindowFocused }.first { it } }
            withFrameNanos { }
            if (focused == true && window.isWindowFocused && model.canLaunch() &&
                model.uiState.section.pairing == null) permission.launch(Manifest.permission.CAMERA)
            else Toast.makeText(context, R.string.pair_failed, Toast.LENGTH_SHORT).show()
        }
        scanPending = false
    }
    val install = state.section.updates.pendingInstaller
    LaunchedEffect(install, canPresent, window.isWindowFocused) {
        if (install != null && canPresent && window.isWindowFocused) {
            withFrameNanos { }
            if (window.isWindowFocused && model.consumeInstaller(install)) {
                try {
                    context.startActivity(install)
                } catch (e: RuntimeException) {
                    Toast.makeText(context, R.string.action_failed, Toast.LENGTH_SHORT).show()
                }
            }
        }
    }
    LaunchedEffect(nextShare, canPresent, window.isWindowFocused) {
        if (nextShare != null && canPresent && window.isWindowFocused) {
            // Wait for the previous modal window to release focus and leave composition.
            withFrameNanos { }
            if (window.isWindowFocused) model.presentShare(nextShare)
        }
    }
    val choose by rememberUpdatedState(rememberPicker(send, state.ready))
    val timeout by rememberUpdatedState(
        LocalAccessibilityManager.current?.calculateRecommendedTimeoutMillis(1200L, containsText = true) ?: 1200L
    )
    LaunchedEffect(model, context) {
        model.effects.collect { effect ->
            when (effect) {
                is HomeEffect.Authorize -> if (model.canAuthorize(effect.attempt)) {
                    try {
                        context.startActivity(Intent(Intent.ACTION_VIEW, effect.attempt.authorization()))
                    } catch (e: RuntimeException) {
                        model.onAction(SectionAction.CancelLogin, 0)
                        Toast.makeText(context, R.string.action_failed, Toast.LENGTH_SHORT).show()
                    }
                }
                HomeEffect.RequestSms -> if (!BuildConfig.LAB && model.canLaunch() &&
                    model.uiState.section.page.accessPage) sms.launch(Manifest.permission.RECEIVE_SMS)
                HomeEffect.Scan -> if (!BuildConfig.LAB) scanPending = true
                HomeEffect.Recreate -> (context as? HomeActivity)?.recreate()
                is HomeEffect.Pick -> if (effect.request.owner === send.panel?.identity) choose(effect.request.kind)
                is HomeEffect.Launch -> if (model.canLaunch()) {
                    try {
                        context.startActivity(effect.intent)
                    } catch (e: RuntimeException) {
                        Toast.makeText(context, R.string.action_failed, Toast.LENGTH_SHORT).show()
                    }
                }
            }
        }
    }
    LaunchedEffect(send, state.send.panel?.identity, state.ready) {
        if (state.ready) state.send.panel?.let { send.observePeers(it.identity) }
    }
    val dispatch: (HomeAction) -> Unit = remember(model, focus) {
        { action ->
            if (action is HomeAction.Hold || action is HomeAction.Open) focus.clearFocus()
            model.onAction(action, timeout)
        }
    }
    if (model.showGuide) {
        FirstRun(state, dispatch, model::completeGuide)
    } else HomeContent(state, dispatch)
}
