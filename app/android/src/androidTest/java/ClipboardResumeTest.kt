package app.uniclipboard.engine

import android.graphics.Bitmap
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.ParcelFileDescriptor
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test

class ClipboardResumeTest {
    private val runner = InstrumentationRegistry.getInstrumentation()
    private val app = runner.targetContext
    private val host = UnicEngineHost
    private val network = app.getSystemService(ConnectivityManager::class.java)

    private fun wifi() = network.getNetworkCapabilities(network.activeNetwork)
        ?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true

    private suspend fun switchWifi(enabled: Boolean, suspended: Boolean) {
        val command = if (enabled) "svc wifi enable" else "svc wifi disable"
        ParcelFileDescriptor.AutoCloseInputStream(runner.uiAutomation.executeShellCommand(command)).use { it.readBytes() }
        val ready = withTimeoutOrNull(30_000) {
            while (wifi() != enabled || host.isEngineSuspended != suspended) delay(100)
            true
        }
        check(ready == true) { "Expected wifi=$enabled suspended=$suspended, got wifi=${wifi()} suspended=${host.isEngineSuspended}" }
        if (!enabled) delay(1_000)
    }

    private suspend fun capture(label: String, copiedAt: Long, expected: Int, generation: Long = host.observation.generation) {
        host.handleBackgroundClipCaptured(app, AndroidClipSnapshot.Text(label, "", "$copiedAt:1:$label"), generation)
        verifyPosition(expected)
    }

    private suspend fun verifyPosition(expected: Int) {
        withContext(host.engineDispatcher) {
            val engine = checkNotNull(host.engine)
            val items = JSONObject(engine.listHistory("{}")).getJSONArray("items")
            assertEquals(expected, items.length())
            engine.updateHostCapabilities("""{"foreground":false,"read_formats":["text/plain","image/png"],"write_formats":["text/plain","image/png"],"observe":"available","apply":"available"}""")
            val ticket = JSONObject(engine.beginApplyHistory(
                items.getJSONObject(0).getString("id"), host.observation.epoch, host.observation.sequence.toString(), false,
            ))
            try {
                engine.reportApplyResult(JSONObject().put("token", ticket.getString("token"))
                    .put("outcome", "failed").put("error_code", "internal").toString())
            } finally {
                engine.releaseContent(ticket.getString("lease_id"))
            }
        }
    }

    private suspend fun loseObservationResult() = withContext(host.engineDispatcher) {
        val engine = checkNotNull(host.engine)
        val lease = JSONObject(engine.importText("lost-result", "", "fixture:lost")).getString("lease_id")
        try {
            engine.observeClipboard(JSONObject()
                .put("epoch", host.observation.epoch)
                .put("sequence", (host.observation.sequence + 1).toString())
                .put("mode", "change")
                .put("lease_id", lease).toString())
        } finally {
            engine.releaseContent(lease)
        }
    }

    private suspend fun failAfterAcceptance() = withContext(host.engineDispatcher) {
        val engine = checkNotNull(host.engine)
        val epoch = host.observation.epoch
        val lease = JSONObject(engine.importText("accepted", "", "fixture:accepted")).getString("lease_id")
        val lost = java.io.IOException("fixture response lost")
        try {
            val failure = runCatching {
                host.advanceObservation(engine, lease) { next ->
                    engine.observeClipboard(JSONObject().put("epoch", epoch).put("sequence", next.toString())
                        .put("mode", "change").put("lease_id", lease).toString())
                    throw lost
                }
            }.exceptionOrNull()
            check(failure === lost)
            assertNotEquals(epoch, host.observation.epoch)
            assertEquals(1L, host.observation.sequence)
            assertFalse(host.observation.uncertain)
        } finally {
            engine.releaseContent(lease)
        }
    }

    @Test fun wifiResume() = runBlocking {
        val arguments = InstrumentationRegistry.getArguments()
        assumeTrue(arguments.getString("disposableWifi") == "true")
        check(Build.HARDWARE.startsWith("ranchu") && BuildConfig.DEBUG && wifi())
        check(host.engine == null && !host.isForeground)
        val data = File(app.filesDir, "resume-${System.nanoTime()}").apply { mkdirs() }
        BackgroundSyncPrefs.setEnabled(app, true)
        BackgroundSyncPrefs.setForegroundNotification(app, false)
        BackgroundSyncPrefs.setNetwork(app, BackgroundSyncNetwork.ANY)
        BackgroundSyncPrefs.setBackgroundUpload(app, true)
        BackgroundSyncPrefs.setBackgroundDownload(app, true)
        BackgroundSyncPrefs.setAutomaticCapture(app, true)
        try {
            withContext(host.engineDispatcher) {
                host.initializeEngine(app, data.path, app.cacheDir.path, "fixture") { false }
            }
            capture("start", System.currentTimeMillis(), 1)
            val initial = withContext(host.engineDispatcher) { host.observation.epoch }
            switchWifi(false, false)
            switchWifi(true, false)
            capture("control", System.currentTimeMillis(), 2)
            withContext(host.engineDispatcher) { assertEquals(initial, host.observation.epoch) }
            BackgroundSyncPrefs.setNetwork(app, BackgroundSyncNetwork.WIFI)
            val cycles = (arguments.getString("cycles")?.toInt() ?: 1).coerceIn(1, 10)
            val imageGeneration = host.observation.generation
            val image = File.createTempFile("resume", ".png", app.cacheDir)
            val bitmap = Bitmap.createBitmap(16, 16, Bitmap.Config.ARGB_8888)
            image.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            val snapshot = AndroidClipSnapshot.StagedImageFile(
                image, listOf("image/png"), "${System.currentTimeMillis()}:image",
            )
            repeat(cycles) { cycle ->
                val previous = host.observation.generation
                val epoch = withContext(host.engineDispatcher) { host.observation.epoch }
                switchWifi(false, true)
                val paused = System.currentTimeMillis()
                switchWifi(true, false)
                capture("late$cycle", System.currentTimeMillis(), 2 + cycle, previous)
                if (cycle % 2 == 0) capture("paused$cycle", paused, 2 + cycle)
                delay(10)
                capture("fresh$cycle", System.currentTimeMillis(), 3 + cycle)
                withContext(host.engineDispatcher) {
                    assertNotEquals(epoch, host.observation.epoch)
                    assertEquals(2L, host.observation.sequence)
                }
                capture("late-after$cycle", System.currentTimeMillis(), 3 + cycle, previous)
            }
            host.handleBackgroundClipCaptured(app, snapshot, imageGeneration)
            verifyPosition(2 + cycles)
            assertFalse(image.exists())
            image.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            host.handleBackgroundClipCaptured(app, snapshot.copy(version = "${System.currentTimeMillis()}:image"),
                host.observation.generation)
            verifyPosition(3 + cycles)
            assertFalse(image.exists())
            withContext(host.engineDispatcher) {
                val engine = checkNotNull(host.engine)
                engine.setRuntimeState("suspended")
                engine.setRuntimeState("active")
            }
            capture("out-of-step", System.currentTimeMillis(), 3 + cycles)
            capture("recovered", System.currentTimeMillis(), 4 + cycles)
            loseObservationResult()
            capture("sequence-conflict", System.currentTimeMillis(), 5 + cycles)
            capture("after-conflict", System.currentTimeMillis(), 6 + cycles)
            failAfterAcceptance()
            verifyPosition(7 + cycles)
            capture("after-acceptance", System.currentTimeMillis(), 8 + cycles)
            BackgroundSyncPrefs.setEnabled(app, false)
            host.onActivityEntersForeground(app) { false }
            withContext(host.engineDispatcher) { assertFalse(host.isEngineSuspended) }
            host.onActivityEntersBackground(app)
            withContext(host.engineDispatcher) { assertTrue(host.isEngineSuspended) }
            val copiedAway = System.currentTimeMillis()
            host.onActivityEntersForeground(app) { false }
            withContext(host.engineDispatcher) {
                assertFalse(host.isEngineSuspended)
                assertFalse(host.observation.baselineOnly(copiedAway))
            }
        } finally {
            try {
                if (!wifi()) switchWifi(true, false)
            } finally {
                withContext(host.engineDispatcher) { host.shutdownForMigrationOrExplicitStop(app) }
            }
        }
    }
}
