package app.uniclipboard.engine

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.io.File

class AccessUpdateTest {
    @get:Rule val ui = createComposeRule()
    private val context get() = InstrumentationRegistry.getInstrumentation().targetContext
    private fun label(id: Int) = context.getString(id)
    private val config = ExternalConfig(false, "0.0.0.0", "8123", true, false)

    @Test fun networkExposureAndRotationRequireConfirmation() {
        val panel = ExternalPanel(config)
        val events = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
                ExternalSettings(panel, true) { events.add(it) }
            } }
        }
        ui.onNodeWithText(label(R.string.ext_enabled)).performClick()
        ui.onNodeWithText(label(R.string.cancel)).performClick()
        ui.runOnIdle { assertTrue(events.isEmpty()) }
        ui.onNodeWithText(label(R.string.ext_enabled)).performClick()
        ui.onNode(hasText(label(R.string.ext_enabled)) and hasClickAction() and hasAnyAncestor(isDialog())).performClick()
        ui.runOnIdle {
            val save = events.single() as ExternalAction.Save
            assertSame(panel, save.owner)
            assertEquals(config.copy(enabled = true), save.next)
        }
        ui.onNodeWithText(label(R.string.ext_rotate)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.ext_revoke)).assertExists()
        ui.runOnIdle { assertEquals(1, events.size) }
        ui.onNode(hasText(label(R.string.ext_rotate)) and hasClickAction() and hasAnyAncestor(isDialog())).performClick()
        ui.runOnIdle { assertTrue((events.last() as ExternalAction.Token).rotate) }
    }

    @Test fun portInputRejectsInvalidAndPreservesUnrelatedOptions() {
        val panel = ExternalPanel(config)
        var change: HomeAction? = null
        ui.setContent {
            MaterialTheme { Column(Modifier.verticalScroll(rememberScrollState())) {
                ExternalSettings(panel, true) { change = it }
            } }
        }
        ui.onNodeWithText(label(R.string.ext_port)).performScrollTo().performClick()
        ui.onNode(hasSetTextAction()).performTextReplacement("65536")
        ui.onNodeWithText(label(R.string.save)).assertIsNotEnabled()
        ui.onNode(hasSetTextAction()).performTextReplacement("65535")
        ui.onNodeWithText(label(R.string.save)).performClick()
        ui.runOnIdle {
            val command = (change as ExternalAction.Save).command()!!
            assertEquals(config.copy(port = "65535"), ExternalConfig.parse(command))
            assertFalse(JSONObject(command).has("listening"))
        }
        val failed = ExternalPanel(config.copy(bindError = true))
        assertEquals(config, ExternalConfig.parse(ExternalAction.Refresh(failed).command()!!))
    }

    @Test fun betaRequiresConsentAndHiddenProgressCanBeCanceled() {
        if (!updateChecks) return
        val events = mutableListOf<HomeAction>()
        var state by mutableStateOf(UpdateState(loaded = true))
        ui.setContent { MaterialTheme { Column { UpdateSettings(state) {
            events.add(it)
            if (it == UpdateAction.AskCancel) state = state.copy(cancelPrompt = true)
        } } } }
        ui.onNodeWithText(label(R.string.up_updatetobeta_label)).performClick()
        ui.onNodeWithText(label(R.string.up_updatetobeta_cancel)).performClick()
        ui.runOnIdle { assertTrue(events.isEmpty()) }
        ui.onNodeWithText(label(R.string.up_updatetobeta_label)).performClick()
        ui.onNodeWithText(label(R.string.up_updatetobeta_confirm)).performClick()
        ui.runOnIdle {
            assertEquals(UpdateAction.Beta, events.single())
            state = state.copy(progress = .5f)
        }
        ui.onNodeWithText(label(R.string.up_updatetobeta_label)).assertIsNotEnabled()
        ui.onNodeWithText(label(R.string.up_canceldownload_title)).performClick()
        ui.onNode(hasText(label(R.string.up_canceldownload_confirm)) and hasClickAction() and hasAnyAncestor(isDialog())).performClick()
        ui.runOnIdle { assertEquals(UpdateAction.Cancel, events.last()) }
    }

    @Test fun completionDuringCancelWaitsForTheDecision() {
        val intent = android.content.Intent()
        val done = UpdateState(loaded = true, install = intent, cancelPrompt = true)
        assertNull(done.pendingInstaller)
        assertNull(done.cancelDecision(true).pendingInstaller)
        assertSame(intent, done.cancelDecision(false).pendingInstaller)
    }

    @Test fun releasedUpdatePreferencesAreImportedOnce() {
        val file = File.createTempFile("legacy", ".db", context.cacheDir)
        val prefs = context.getSharedPreferences(file.name, 0)
        try {
            android.database.sqlite.SQLiteDatabase.openOrCreateDatabase(file, null).use {
                it.execSQL("CREATE TABLE catalystLocalStorage (key TEXT PRIMARY KEY, value TEXT)")
                for ((key, value) in listOf("auto-check" to "false", "channel" to "alpha", "last-check-date" to "2026-06-01"))
                    it.execSQL("INSERT INTO catalystLocalStorage VALUES (?, ?)", arrayOf("@unic:android-updates:$key", value))
            }
            val old = updatePreferences(prefs, file)
            assertFalse(old.auto)
            assertTrue(old.beta)
            assertEquals("2026-06-01", prefs.getString("date", null))
            prefs.edit().putBoolean("auto", true).apply()
            assertTrue(updatePreferences(prefs, file).auto)
        } finally {
            context.deleteSharedPreferences(file.name)
            android.database.sqlite.SQLiteDatabase.deleteDatabase(file)
        }
    }

    @Test fun versionAbiHashAndLocalizedNotes() {
        val digest = "a".repeat(64)
        val response = """{"found":true,"supported_abis":["x86_64","arm64-v8a"],"manifest":{
            "version":"3.10.0","buildNumber":"275","product":"android","notes":{"zh":"中文","en":"English"},
            "artifacts":[{"filename":"app-arm64-v8a.apk","downloadUrl":"https://example.invalid/a","sha256":"$digest"},
                         {"filename":"app-x86_64.apk","downloadUrl":"https://example.invalid/b","sha256":"$digest"}]}}"""
        val offer = UpdateOffer.parse(response, true, "3.9.0", 274)!!
        assertEquals("中文", offer.notes)
        assertEquals("app-x86_64.apk", offer.apk!!.filename)
        assertTrue(offer.github.endsWith("android/v3.10.0-build.275/app-x86_64.apk"))
        assertNull(UpdateOffer.parse(response, false, "3.10.0", 275))
        assertNull(UpdateOffer.parse(response, false, "4.0.0", 274))
        assertNull(UpdateOffer.parse(response.replace(digest, "bad"), false, "3.9.0", 274)!!.apk)
    }

    @Test fun onlyVerifiedFilesAreReused() {
        val manager = AppUpdateManager()
        val key = "0.0.0-build.123"
        val folder = File(context.cacheDir, "unic-cache/updates/$key")
        val apk = File(folder, "fixture.apk")
        check(!apk.exists())
        folder.mkdirs()
        try {
            apk.writeText("abc")
            fun fetch(hash: String) = manager.downloadApk(context, "http://invalid", apk.name,
                hash, key, null) { _, _, _ -> fail() }
            assertEquals(apk, fetch("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"))
            assertThrows(java.io.IOException::class.java) { fetch("0".repeat(64)) }
            assertFalse(apk.exists())
        } finally {
            apk.delete()
            folder.delete()
        }
    }
}
