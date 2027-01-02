package app.uniclipboard.engine

import android.os.Build
import android.os.SystemClock
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import java.security.MessageDigest
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assume.assumeTrue
import org.junit.Test

class ClipboardPeerTest {
    private val ui = object : IEngineUi.Stub() {
        override fun hasWindowFocus() = false
        override fun event(value: String) = Unit
        override fun resync(reason: String) = Unit
        override fun backgroundChanged(reason: String) = Unit
        override fun migrationProgress(stage: String, processed: Long, total: Long) = Unit
    }

    @Test fun disposablePeer() {
        assumeTrue(InstrumentationRegistry.getArguments().getString("disposablePeer") == "true")
        check(BuildConfig.DEBUG && Build.HARDWARE.startsWith("ranchu"))
        val app = InstrumentationRegistry.getInstrumentation().targetContext
        val bridge = EngineBridgeConnection(app, ui, { false }, { false }, {})
        val client = AndroidEngineClient(bridge::call)
        val home = File(app.filesDir, "peer-${System.nanoTime()}").apply { check(mkdir()) }
        val queue = File(app.cacheDir, "wifi-peer").apply { mkdirs() }
        val request = File(queue, "request")
        val result = File(queue, "result")
        val temp = File(queue, "reply")
        val deadline = SystemClock.elapsedRealtime() + 1_800_000
        try {
            while (SystemClock.elapsedRealtime() < deadline) {
                if (!request.exists()) {
                    SystemClock.sleep(50)
                    continue
                }
                val input = JSONObject(request.readText())
                check(request.delete())
                val response = JSONObject()
                when (input.getString("action")) {
                    "init" -> {
                        bridge.call("initialize", bridgeArgs(home.path, app.cacheDir.path, "Android", input.getString("map")))
                        client.setTelemetryEnabled(false)
                        client.setCapture(true)
                        client.setApply(true)
                        client.configureBackground(
                            """{"enabled":true,"foreground_notification":false,"network":"wifi","clipboard_access_method":"shizuku","background_upload":true,"background_download":true}""",
                        )
                    }
                    "join" -> client.joinByTicket(null, input.getJSONObject("body").toString())
                    "approve" -> client.approveDevice(input.getJSONObject("body").toString())
                    "verifyRemote" -> {
                        val newest = JSONObject(client.listHistory("{}")).getJSONArray("items").getJSONObject(0)
                        val origin = newest.getJSONObject("origin")
                        check(origin.getString("kind") == "remote_device")
                        check(origin.getString("device_id") == input.getString("sender"))
                        val text = JSONObject(client.readHistoryFullText(newest.getString("id"), 256))
                        check(!text.optBoolean("truncated"))
                        val hash = MessageDigest.getInstance("SHA-256").digest(text.getString("text").toByteArray())
                        check(hash.joinToString("") { "%02x".format(it) } == input.getString("digest"))
                    }
                    "state" -> {
                        val state = JSONObject(client.state)
                        val operations = state.optJSONArray("operations") ?: JSONArray()
                        val sending = (0 until operations.length()).any {
                            val operation = operations.getJSONObject(it)
                            operation.optString("kind") == "send" && operation.optString("phase") == "sending"
                        }
                        response.put("id", state.getJSONObject("self").getString("id"))
                            .put("runtime", state.getString("runtime"))
                            .put("devices", state.optJSONArray("devices") ?: JSONArray())
                            .put("sending", sending)
                            .put("auth", JSONObject(client.nativeSyncStatus).getJSONObject("authorization"))
                            .put("history", JSONObject(client.listHistory("{}")).optJSONArray("items")?.length() ?: 0)
                    }
                    "handoff" -> bridge.close()
                    "stop" -> return
                    else -> error("unknown peer action")
                }
                temp.writeText(response.toString())
                check(temp.renameTo(result))
            }
            error("peer test deadline")
        } finally {
            bridge.close()
        }
    }
}
