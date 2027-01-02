@file:OptIn(androidx.compose.material3.ExperimentalMaterial3ExpressiveApi::class, androidx.compose.material3.ExperimentalMaterial3Api::class)

package app.uniclipboard.engine

import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.border
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.flow.first

@Composable
private fun ColumnScope.PairingIllustration(icon: String) {
    Surface(Modifier.align(Alignment.CenterHorizontally).padding(bottom = 12.dp).size(152.dp),
        shape = CircleShape, color = MaterialTheme.colorScheme.primary.copy(alpha = .09f), contentColor = MaterialTheme.colorScheme.primary) {
        Box(contentAlignment = Alignment.Center) { Glyph(icon, 76, material = true) }
    }
}

@Composable
internal fun GuideRadar(view: NearbyView, dispatch: (HomeAction) -> Unit) {
    val color = MaterialTheme.colorScheme.primary
    Box(Modifier.fillMaxWidth().height(264.dp), contentAlignment = Alignment.Center) {
        for (diameter in listOf(130.dp, 196.dp, 264.dp)) {
            Spacer(Modifier.size(diameter).border(1.dp, color.copy(alpha = .18f), CircleShape))
        }
        if (view.peers.isEmpty()) CircularProgressIndicator(Modifier.size(196.dp), strokeWidth = 2.dp)
        if (view.label.isNotBlank()) Surface(shape = MaterialTheme.shapes.extraLarge,
            color = color.copy(alpha = .09f), contentColor = color) {
            Column(Modifier.padding(horizontal = 18.dp, vertical = 8.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(stringResource(R.string.guide_self), style = MaterialTheme.typography.labelSmall)
                Text(view.label, style = MaterialTheme.typography.titleLarge)
            }
        }
        view.peers.singleOrNull()?.let { peer ->
            Button({ dispatch(NearbyChoice.Select(view, peer)) },
                Modifier.align(Alignment.TopEnd).padding(16.dp), enabled = view.status == "ready") { Text(peer.label) }
        }
    }
    Text(stringResource(if (view.peers.isEmpty()) R.string.guide_searching else R.string.guide_check),
        Modifier.fillMaxWidth().padding(vertical = 12.dp), textAlign = TextAlign.Center)
    if (view.peers.size > 1) view.peers.forEach { peer ->
        key(peer.handle) {
            OutlinedButton({ dispatch(NearbyChoice.Select(view, peer)) }, Modifier.fillMaxWidth(),
                enabled = view.status == "ready") { Text(peer.label) }
        }
    }
}

@Composable
internal fun GuidePairing(
    step: GuideStep, section: SectionState, ready: Boolean, dispatch: (HomeAction) -> Unit,
    refresh: () -> Unit, navigate: (GuideStep) -> Unit
) {
    val panel = section.pairing
    val context = LocalContext.current
    val enabled = ready && !section.saving
    val data = section.data
    val permission = "android.permission.ACCESS_LOCAL_NETWORK"
    val permissionNeeded = Build.VERSION.SDK_INT >= 37 &&
        context.checkSelfPermission(permission) != PackageManager.PERMISSION_GRANTED
    val access = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        dispatch(if (it) PairingAction.Nearby else PairingAction.Denied)
    }
    fun move(next: GuideStep) {
        if (section.saving) return
        dispatch(PairingAction.Close)
        if (!section.atRoot) dispatch(SectionAction.Tab(AppTab.Devices))
        navigate(next)
    }
    val later = { move(GuideStep.Permissions) }
    val cross = { move(GuideStep.Cross) }
    val nearby = { move(GuideStep.Nearby) }
    val back = { move(if (BuildConfig.CHANNEL == "fdroid") GuideStep.Intro else GuideStep.Privacy) }
    if (step == GuideStep.Cross) {
        val selected = section.selectedDevice
        val device = data?.devices?.find { it.id == selected }
        if (selected != null) {
            val connected = device?.online == true && !device.canReviewCode
            GuidePage(if (connected) R.string.sec_connected else R.string.pair_title,
                if (connected) R.string.guide_success else R.string.pair_review,
                cross, actions = {
                    if (!connected) TextButton(refresh) { Text(stringResource(R.string.sec_refresh)) }
                    GuideButton(R.string.guide_next, enabled, click = later)
                }) {
                if (connected) PairingIllustration("check-circle")
                if (device != null) {
                    Text(device.name, style = MaterialTheme.typography.titleLarge)
                    if (device.canReviewCode) DeviceReview(device, enabled && !section.loading && !section.failed) {
                        dispatch(SectionAction.Save(data.revision, it))
                    } else if (!connected) Text(stringResource(if (device.trusted) R.string.guide_paired else R.string.near_wait))
                } else Text(stringResource(R.string.pair_timeout))
            }
        } else {
            GuidePage(R.string.sec_direct, R.string.guide_cross_body, nearby, later, actions = {
                if (section.failed) TextButton(refresh) { Text(stringResource(R.string.sec_refresh)) }
                TextButton(nearby) { Text(stringResource(R.string.guide_return_near)) }
            }) {
                Column {
                    GuideRow("qr-code-scanner", R.string.pair_scan, R.string.guide_scan_hint, enabled = enabled) {
                        dispatch(PairingAction.Scan)
                    }
                    GuideRow("dialpad", R.string.guide_code, R.string.guide_ticket, enabled = enabled) {
                        dispatch(PairingAction.Input())
                    }
                    GuideRow("phone-android", R.string.pair_show, R.string.guide_show_hint, enabled = enabled) {
                        dispatch(PairingAction.Show)
                    }
                }
                data?.devices?.filter { it.canReviewCode }?.forEach { row ->
                    SettingRow(row.name, stringResource(R.string.pair_approve), "devices", enabled = enabled) {
                        dispatch(SectionAction.Device(row.id))
                    }
                }
                if (section.failed) Text(stringResource(R.string.pair_failed))
            }
        }
        if (panel != null && panel !is NearbyView) PairingDialog(panel, dispatch)
        return
    }
    val onDevices = section.tab == AppTab.Devices
    var interrupted by remember { mutableStateOf(false) }
    LaunchedEffect(ready, onDevices) {
        if (ready && onDevices && panel == null && !permissionNeeded) {
            interrupted = false
            dispatch(PairingAction.Nearby)
        }
    }
    val retry: () -> Unit = { if (permissionNeeded) access.launch(permission) else dispatch(PairingAction.Nearby) }
    // Keep a single secure window and radar while the tab changes and discovery starts.
    // A closed window must not look like a new scan after focus loss.
    val discovery = when {
        panel is NearbyView && panel.status in setOf("scanning", "ready", "connecting", "review") -> panel
        panel == PairingPanel.Working || (panel == null && !interrupted && !permissionNeeded && ready) ->
            remember { NearbyView("scanning") }
        else -> null
    }
    if (discovery != null) {
        Dialog(onDismissRequest = back, properties = DialogProperties(usePlatformDefaultWidth = false,
            decorFitsSystemWindows = false, securePolicy = SecureFlagPolicy.SecureOn)) {
            val window = LocalWindowInfo.current
            LaunchedEffect(window) {
                snapshotFlow { window.isWindowFocused }.first { it }
                snapshotFlow { window.isWindowFocused }.first { !it }
                interrupted = true
                dispatch(PairingAction.Close)
            }
            GuideDiscovery(discovery, dispatch, back, later, cross)
        }
    } else if ((panel as? NearbyView)?.status == "connected") {
        GuidePage(R.string.sec_connected, R.string.guide_success, back, actions = {
            GuideButton(R.string.guide_next, click = later)
        }) { PairingIllustration("check-circle") }
    } else {
        val message = when ((panel as? NearbyView)?.status) {
            "permission" -> R.string.near_permission
            "unsupported" -> R.string.near_unsupported
            "expired" -> R.string.near_expired
            "duplicate" -> R.string.near_duplicate
            else -> if (permissionNeeded) R.string.near_permission else R.string.near_unavailable
        }
        val blocked = message == R.string.near_permission
        GuidePage(if (blocked) R.string.guide_blocked else R.string.near_title,
            if (blocked) R.string.guide_blocked_body else message, back, later, actions = {
            GuideButton(R.string.guide_cross, click = cross)
            if (blocked && panel is NearbyView && panel.status == "permission" &&
                (Build.VERSION.SDK_INT < 37 || permissionNeeded)) {
                TextButton({ dispatch(SectionAction.Visit(Destination.AppInfo)) }) {
                    Text(stringResource(R.string.sec_open_settings))
                }
            } else if (message != R.string.near_unsupported) {
                TextButton(if (ready) retry else refresh) {
                    Text(stringResource(if (blocked && permissionNeeded) R.string.guide_allow else R.string.sec_refresh))
                }
            }
        }) {
            PairingIllustration("devices")
            Text(stringResource(R.string.guide_fallback), Modifier.padding(horizontal = 30.dp).fillMaxWidth(),
                textAlign = TextAlign.Center)
        }
    }
}

// Rendered inside the secure discovery window. Only the controller owns the approval decision.
@Composable
internal fun GuideDiscovery(panel: NearbyView, dispatch: (HomeAction) -> Unit,
    back: () -> Unit, later: () -> Unit, cross: () -> Unit) {
    if (panel.status == "review") {
        val review = panel.review
        key(review?.request, review?.device) {
            GuidePage(R.string.guide_verify, R.string.pair_review, back, actions = {
                if (review != null && !review.sent) {
                    if (review.cross != null) GuideButton(R.string.near_both) {
                        dispatch(NearbyChoice.Decide(panel, true, true))
                    }
                    OutlinedButton(onClick = { dispatch(NearbyChoice.Decide(panel, true)) },
                        modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp),
                        shapes = ButtonDefaults.shapesFor(ButtonDefaults.MediumContainerHeight)) {
                        Text(stringResource(R.string.near_allow))
                    }
                    TextButton({ dispatch(NearbyChoice.Decide(panel, false)) }) {
                        Text(stringResource(R.string.near_reject))
                    }
                }
            }) {
                when {
                    review == null -> LoadingIndicator(Modifier.align(Alignment.CenterHorizontally))
                    review.sent -> Text(stringResource(R.string.near_wait))
                    else -> {
                        Surface(shape = MaterialTheme.shapes.extraLarge,
                            color = MaterialTheme.colorScheme.primary.copy(alpha = .09f)) {
                            Column(Modifier.fillMaxWidth().padding(22.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                Text(review.device.name, style = MaterialTheme.typography.titleLarge,
                                    color = MaterialTheme.colorScheme.primary)
                                Text(stringResource(R.string.guide_fingerprint), style = MaterialTheme.typography.labelMedium)
                                Text(review.device.fingerprint, style = MaterialTheme.typography.titleLarge,
                                    textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.primary)
                            }
                        }
                        Text(stringResource(if (review.cross != null) R.string.guide_both_hint else R.string.near_verify),
                            Modifier.fillMaxWidth(), textAlign = TextAlign.Center, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
        }
        return
    }
    GuidePage(R.string.near_title, R.string.near_hint, back, later, actions = {
        val peer = panel.peers.singleOrNull()
        val height = ButtonDefaults.MediumContainerHeight
        if (peer != null && panel.status == "ready") {
            Button(onClick = { dispatch(NearbyChoice.Select(panel, peer)) },
                shapes = ButtonDefaults.shapesFor(height), modifier = Modifier.fillMaxWidth().heightIn(min = height)) {
                Text(stringResource(R.string.guide_connect, peer.label), style = ButtonDefaults.textStyleFor(height))
            }
        } else if (panel.peers.isEmpty()) {
            Text(stringResource(R.string.guide_network), style = MaterialTheme.typography.bodyMedium)
        }
        FilledTonalButton(onClick = cross, shapes = ButtonDefaults.shapesFor(height),
            colors = ButtonDefaults.filledTonalButtonColors(containerColor = MaterialTheme.colorScheme.primary.copy(alpha = .09f),
                contentColor = MaterialTheme.colorScheme.primary),
            modifier = Modifier.fillMaxWidth().heightIn(min = height)) {
            Text(stringResource(R.string.guide_cross), style = ButtonDefaults.textStyleFor(height))
        }
    }) {
        if (panel.status == "connecting") LoadingIndicator(Modifier.align(Alignment.CenterHorizontally))
        else GuideRadar(panel, dispatch)
    }
}
