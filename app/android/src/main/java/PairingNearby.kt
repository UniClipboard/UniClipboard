package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalWindowInfo
import kotlinx.coroutines.flow.first
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel as Inbox
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import org.json.JSONArray
import org.json.JSONObject

internal class Observation(val label: String, val handle: String)

internal class LanReview(val device: DeviceRow, val request: String, val sent: Boolean) {
    val cross = device.paths.singleOrNull { it.backend == "builtin.tailcat" && it.pending }

    fun decision(allow: Boolean, both: Boolean): String {
        require(!both || allow)
        require(!sent && request.isNotBlank() && device.fingerprint.isNotBlank())
        val selected = JSONArray()
        if (allow) {
            val lan = device.paths.single { it.backend == "engine:lan" }
            selected.put(JSONObject().put("id", lan.id).put("expected_revision", lan.revision))
            if (both) {
                val path = requireNotNull(cross)
                selected.put(JSONObject().put("id", path.id).put("expected_revision", path.revision))
            }
        }
        return JSONObject().put("id", device.id).put("expected_revision", device.revision)
            .put("expected_fingerprint", if (device.trusted) "" else device.fingerprint)
            .put("lan_request_id", request).put("lan_action", if (allow) "allow" else "reject")
            .put("bindings", selected).toString()
    }
}

internal class NearbyView(
    val status: String, val label: String = "", val peers: List<Observation> = emptyList(),
    val review: LanReview? = null, val submit: (NearbyChoice) -> Unit = {}
) : PairingPanel

internal sealed class NearbyChoice(val view: NearbyView) : PairingAction {
    class Select(view: NearbyView, val peer: Observation) : NearbyChoice(view)
    class Decide(view: NearbyView, val allow: Boolean, val both: Boolean = false) : NearbyChoice(view)
}

// Serialize replacement windows including the close of a cancelled, still opening window.
internal class NearbySession(
    private val client: AndroidEngineClient, private val worker: CoroutineDispatcher, private val active: () -> Boolean
) {
    private val windows = Mutex()

    suspend fun run(show: (NearbyView) -> Unit) = windows.withLock {
        val inbox = Inbox<NearbyChoice>(1)
        var window = ""
        var voted = ""
        suspend fun call(action: String, handle: String? = null) = withContext(worker) {
            check(active() && !BuildConfig.LAB)
            val request = JSONObject().put("action", action).put("handle", handle)
            if (action != "open") request.put("window", window)
            val result = JSONObject(client.nearby(request.toString()))
            // Capture the ID before dispatching back, even when the caller has already cancelled.
            if (action == "open") window = result.getString("window")
            check(window.isNotBlank() && result.getString("window") == window)
            result
        }
        try {
            var result = call("open")
            while (true) {
                currentCoroutineContext().ensureActive()
                val observations = result.optJSONArray("peers").objects()
                val status = when {
                    result.getString("status") != "ready" -> result.getString("status")
                    observations.distinctBy { it.getString("label") }.size != observations.size -> "duplicate"
                    else -> "ready"
                }
                if (status in listOf("ready", "scanning", "duplicate", "connecting", "review") &&
                    result.getLong("expires_at_ms") <= System.currentTimeMillis()) {
                    show(NearbyView("expired"))
                    break
                }
                val label = result.optString("label")
                val peers = observations.map {
                    Observation(it.getString("label"), it.getString("handle"))
                }
                val review = if (status == "review") withContext(worker) {
                    check(active())
                    val id = result.getString("peer_id")
                    val peer = JSONObject(client.state).optJSONArray("devices").objects()
                        .singleOrNull { it.getString("id") == id }
                    val request = peer?.optString("lan_request_id").orEmpty()
                    if (peer == null || request.isBlank() || peer.optString("fingerprint").isBlank()) null
                    else LanReview(peer.deviceRow(), request, peer.optBoolean("lan_request_sent") || voted == request)
                } else null
                val view = NearbyView(status, label, peers, review) { inbox.trySend(it) }
                show(view)
                if (status !in listOf("ready", "scanning", "duplicate", "connecting", "review")) break
                val action = withTimeoutOrNull(1000) { inbox.receive() }
                result = when {
                    action?.view !== view -> call("status")
                    action is NearbyChoice.Select && action.peer in peers && status == "ready" -> {
                        show(NearbyView("connecting"))
                        try {
                            call("select", action.peer.handle)
                        } catch (e: Exception) {
                            // An incoming proof can win the race with our selection.
                            currentCoroutineContext().ensureActive()
                            call("status")
                        }
                    }
                    action is NearbyChoice.Decide && review != null && !review.sent -> {
                        show(NearbyView("connecting"))
                        withContext(worker) {
                            check(active())
                            client.approveDevice(review.decision(action.allow, action.both))
                        }
                        if (!action.allow) {
                            show(NearbyView("closed"))
                            break
                        }
                        voted = review.request
                        call("status")
                    }
                    else -> call("status")
                }
            }
        } catch (e: Exception) {
            currentCoroutineContext().ensureActive()
            show(NearbyView("failed"))
        } finally {
            inbox.close()
            if (window.isNotBlank()) withContext(NonCancellable + worker) {
                runCatching { client.nearby(JSONObject().put("action", "close").put("window", window).toString()) }
            }
        }
    }
}

@Composable
internal fun NearbyDialog(view: NearbyView, close: () -> Unit, onAction: (HomeAction) -> Unit) {
    AlertDialog(onDismissRequest = close, properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn),
        title = { Text(stringResource(R.string.near_title)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                val window = LocalWindowInfo.current
                val dismiss by rememberUpdatedState(close)
                LaunchedEffect(window) {
                    snapshotFlow { window.isWindowFocused }.first { it }
                    snapshotFlow { window.isWindowFocused }.first { !it }
                    dismiss()
                }
                val review = view.review
                when (view.status) {
                    "scanning", "ready" -> {
                        Text(stringResource(R.string.near_hint))
                        if (view.label.isNotBlank()) Text(stringResource(R.string.near_self, view.label),
                            style = MaterialTheme.typography.titleLarge)
                        if (view.peers.isEmpty()) LinearProgressIndicator(Modifier.fillMaxWidth())
                        view.peers.forEach { peer ->
                            key(peer.handle) {
                                OutlinedButton({ onAction(NearbyChoice.Select(view, peer)) }, Modifier.fillMaxWidth(),
                                    enabled = view.status == "ready") { Text(peer.label) }
                            }
                        }
                    }
                    "unsupported" -> Text(stringResource(R.string.near_unsupported))
                    "permission" -> Text(stringResource(R.string.near_permission))
                    "duplicate" -> Text(stringResource(R.string.near_duplicate))
                    "connected" -> Text(stringResource(R.string.sec_connected))
                    "expired" -> Text(stringResource(R.string.near_expired))
                    "closed" -> Text(stringResource(R.string.near_closed))
                    "connecting" -> CircularProgressIndicator()
                    "review" -> when {
                        review == null -> CircularProgressIndicator()
                        review.sent -> Text(stringResource(R.string.near_wait))
                        else -> key(review.request, review.device) {
                            Text(review.device.name)
                            Text(review.device.fingerprint, style = MaterialTheme.typography.titleMedium)
                            Text(stringResource(R.string.near_verify))
                            if (review.cross != null) Button({ onAction(NearbyChoice.Decide(view, true, true)) }) {
                                Text(stringResource(R.string.near_both))
                            }
                            OutlinedButton({ onAction(NearbyChoice.Decide(view, true)) }) { Text(stringResource(R.string.near_allow)) }
                            TextButton({ onAction(NearbyChoice.Decide(view, false)) }) { Text(stringResource(R.string.near_reject)) }
                        }
                    }
                    else -> Text(stringResource(R.string.near_unavailable))
                }
            }
        }, confirmButton = {
            if (view.status in listOf("ready", "duplicate", "denied", "expired", "failed", "closed"))
                TextButton({ onAction(PairingAction.Nearby) }) { Text(stringResource(R.string.sec_refresh)) }
        }, dismissButton = { TextButton(close) { Text(stringResource(R.string.close)) } })
}
