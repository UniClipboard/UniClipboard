package app.uniclipboard.engine

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import kotlinx.coroutines.*
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.UUID

internal enum class AddAction(val label: Int, val icon: String) {
    Camera(R.string.camera, "camera-outline"), Photo(R.string.photos, "image-outline"),
    File(R.string.pick_file, "document-outline"), Clipboard(R.string.upload, "clipboard-outline")
}

internal data class Pick(val action: AddAction, val uri: Uri? = null, val camera: File? = null)
internal data class Peer(val id: String, val name: String, val fingerprint: String,
                         val connected: Boolean, val relay: Boolean, val lanAttempt: Boolean,
                         val kind: String = "") {
    val available get() = connected || relay
}

internal fun broadcast(peers: List<Peer>) = peers.filter { it.available || it.lanAttempt }.map { it.id }

internal fun validatedDraft(draft: String): String {
    require(draft.isNotBlank())
    return draft
}

// Never let a vanished recipient turn a targeted send into a default-policy commit.
internal fun checkTargets(ids: List<String>, trusted: List<Peer>) {
    require(ids.isNotEmpty() && ids.all { id -> id.isNotBlank() && trusted.any { it.id == id } })
}

internal enum class Delivery(val label: Int, val busy: Boolean = false) {
    Received(R.string.received), Rejected(R.string.rejected), TooLarge(R.string.too_large),
    Stored(R.string.stored), Preparing(R.string.preparing, true), Queued(R.string.queued, true),
    Waiting(R.string.waiting, true), Sending(R.string.sending, true),
    Failed(R.string.failed), Cancelled(R.string.cancelled), Unknown(R.string.unknown), NotStarted(R.string.not_started)
}

internal data class Receipt(val state: Delivery, val percent: Int? = null) {
    val busy get() = state.busy
    val accepted get() = state == Delivery.Received || state == Delivery.Stored
    fun label(res: android.content.res.Resources) = if (percent == null) res.getString(state.label) else res.getString(R.string.progress, percent)
}

internal fun receipt(state: String, stage: String, sent: Long, total: Long, error: String = ""): Receipt = when {
    stage == "remote_received" -> Receipt(Delivery.Received)
    stage == "remote_discarded" || state == "discarded" ->
        Receipt(if (error == "limit_exceeded") Delivery.TooLarge else Delivery.Rejected)
    stage == "relay_stored" -> Receipt(Delivery.Stored)
    state == "queued" -> Receipt(Delivery.Queued)
    state == "sending" && stage == "local_written" -> Receipt(Delivery.Waiting)
    state == "sending" -> Receipt(Delivery.Sending,
        if (total > 0) (sent.toDouble() / total * 100).toInt().coerceIn(0, 100) else null)
    state == "failed" -> Receipt(if (error == "cancelled") Delivery.Cancelled else Delivery.Failed)
    else -> Receipt(Delivery.Unknown)
}

internal class Transfers(
    private val app: Context, private val engine: AndroidEngineClient,
    private val observe: (String?) -> String, private val allowed: () -> Boolean
) {
    private fun trusted(): List<Peer> {
        val devices = JSONArray(engine.listDevices())
        if (devices.length() == 0) return emptyList()
        val sync = JSONObject(engine.state).getJSONObject("settings").getJSONObject("value").getJSONObject("sync")
        val policy = sync.optJSONObject("transport_policy")
        val explicit = policy?.optBoolean("enabled") == true
        val cloud = sync.optJSONObject("relay")?.optBoolean("enabled") == true &&
            (!explicit || policy?.optBoolean("cloud") == true)
        val lan = if (explicit) policy?.optBoolean("lan_direct") == true
            else sync.optJSONObject("lan_direct")?.optBoolean("enabled") == true
        return buildList {
            for (i in 0 until devices.length()) {
                val d = devices.getJSONObject(i)
                if (d.optString("trust") != "trusted") continue
                val bindings = d.optJSONArray("bindings") ?: JSONArray()
                val routes = List(bindings.length()) { bindings.getJSONObject(it) }
                val relay = routes.any { it.optBoolean("relay_route_ready") }
                add(Peer(d.getString("id"), d.optString("name").ifBlank { d.optString("reported_name").ifBlank { app.getString(R.string.devices) } },
                    d.optString("fingerprint"), routes.any { it.optString("connection") == "connected" },
                    cloud && relay, !cloud && lan && relay, d.optJSONObject("device_info")?.optString("kind").orEmpty()))
            }
        }
    }

    suspend fun peers() = withContext(Dispatchers.IO) { check(allowed()); trusted() }

    suspend fun operation(id: String) = withContext(Dispatchers.IO) {
        val op = JSONObject(engine.getOperation(id))
        val targets = op.optJSONArray("targets") ?: JSONArray()
        val results = buildMap {
            for (i in 0 until targets.length()) {
                val item = targets.getJSONObject(i)
                val progress = item.optJSONObject("progress")
                put(item.optString("peer_id").ifBlank { item.optString("target_id") },
                    receipt(item.optString("state"), item.optString("receipt_stage"),
                        progress?.optLong("bytes_sent") ?: 0, progress?.optLong("total_bytes") ?: 0,
                        item.optJSONObject("error")?.optString("code").orEmpty()))
            }
        }
        val running = op.optString("phase") !in listOf("succeeded", "completed", "failed", "cancelled", "interrupted")
        results to running
    }

    suspend fun submit(row: Entry?, draft: String, pick: Pick?, ids: List<String>, token: String?, fromShare: Boolean = false) =
        withContext(Dispatchers.IO) {
            check(allowed())
            // A picker can resume the Activity before the :sync owner has left suspension.
            if (pick != null && pick.action != AddAction.Clipboard) {
                withTimeout(8000L) {
                    while (JSONObject(engine.state).optString("runtime") != "active") {
                        check(allowed())
                        delay(80)
                    }
                }
            }
            if (row != null || ids.isNotEmpty()) checkTargets(ids, trusted())
            val request = JSONObject().put("request_id", "mobile-${UUID.randomUUID()}")
            if (fromShare) {
                require(row != null && ids.isNotEmpty())
                request.put("send_intent", "share")
            }
            if (ids.isNotEmpty()) request.put("device_ids", JSONArray(ids))
            ensureActive()
            check(allowed())
            when {
                row != null -> JSONObject(engine.resendHistoryItem(request.put("history_id", row.id).toString(), token))
                pick?.action == AddAction.Clipboard -> {
                    require(ids.isEmpty())
                    JSONObject(observe(token))
                }
                else -> {
                    val handle = if (pick != null) importPicked(pick, token) else {
                        engine.importText(validatedDraft(draft), "", "", token)
                    }
                    val lease = JSONObject(handle).getString("lease_id")
                    try {
                        ensureActive()
                        check(allowed() && lease.isNotBlank())
                        JSONObject(engine.commitContent(request.put("lease_id", lease).toString(), token))
                    } finally {
                        runCatching { engine.releaseContent(lease) }
                    }
                }
            }
        }

    private fun importPicked(pick: Pick, token: String?): String {
        val camera = pick.camera
        val uri = camera?.let(Uri::fromFile) ?: requireNotNull(pick.uri)
        val document = pick.action == AddAction.File
        val resolver = app.contentResolver
        var name = camera?.name.orEmpty()
        var size = camera?.length() ?: -1L
        val mime = if (camera != null) {
            require(camera.isFile && size > 0)
            "image/jpeg"
        } else {
            require(uri.scheme == "content")
            val cols = arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
            try {
                resolver.query(uri, cols, null, null, null)?.use { cursor ->
                    if (cursor.moveToFirst()) {
                        cursor.getColumnIndex(cols[0]).takeIf { it >= 0 }?.let { name = cursor.getString(it).orEmpty() }
                        cursor.getColumnIndex(cols[1]).takeIf { it >= 0 && !cursor.isNull(it) }?.let { size = cursor.getLong(it) }
                    }
                }
            } catch (_: IllegalArgumentException) { /* Metadata is optional for stream providers. */ }
            resolver.getType(uri) ?: "application/octet-stream"
        }
        if (!document) require(mime.startsWith("image/"))
        name = name.substringAfterLast('/').substringAfterLast('\\').ifBlank { "file" }
        if (File(name).extension.isEmpty()) {
            MimeTypeMap.getSingleton().getExtensionFromMimeType(mime)?.let { name += ".$it" }
        }
        return engine.importFileSource(name, mime, uri.toString(), size, "size:$size;uri:${uri.hashCode()}",
            !document, token, document)
    }
}
