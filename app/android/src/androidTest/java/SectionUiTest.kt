package app.uniclipboard.engine

import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.*
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class SectionUiTest {
    @get:Rule val ui = createComposeRule()
    private fun label(id: Int) = InstrumentationRegistry.getInstrumentation().targetContext.getString(id)

    private val fixture = """{
        "self":{"id":"local","name":"Phone"},"runtime":"active",
        "settings":{"revision":"v1","value":{
            "history":{"auto_cleanup":true,"retention_days":180,"unknown":42},
            "storage":{"max_bytes":100000000},
            "sync":{"enabled":true,"transport_policy":{"enabled":true,"p2p":true}}
        }},
        "devices":[
            {"id":"d","revision":2,"name":"Laptop","trust":"trusted","bindings":[
                {"id":"b","revision":7,"state":"authorized","connection":"connected","sync_enabled":true}]},
            {"id":"p","revision":3,"name":"Tablet","trust":"pending"}
        ]
    }"""
    private val writes = mutableListOf<JSONObject>()
    private val repository = SectionRepository(AndroidEngineClient { method, args ->
        when (method) {
            "getState" -> fixture
            "getNativeSyncStatus" -> """{"automatic_capture":false,"auto_apply_received":false,
                "enabled":false,"temp_disabled":false,"running":false,"notification_permission_granted":false,
                "background_download":true,"background_upload":true,"network":"any",
                "clipboard_access_method":"overlay-polling","sms_permission":false,"sms_enabled":false,
                "authorization":{"status":"unauthorized","monitoring_status":"ready"}}"""
            "listCandidates" -> "[]"
            "updateSettings" -> { writes.add(JSONObject(args.getString(0))); "{}" }
            else -> error(method)
        }
    }, Dispatchers.IO, { true }, {})

    @Test fun permissionActionsDoNotWritePreferences() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Settings, SettingPage.Clipboard) }
        var action: HomeAction? = null
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(tab = AppTab.Settings,
                    page = SettingPage.Clipboard, data = data)), { action = it })
            }
        }
        ui.onNodeWithText(label(R.string.access_grant_overlay)).performScrollTo()
            .performSemanticsAction(SemanticsActions.OnClick)
        assertEquals(SectionAction.Visit(Destination.Overlay), action)
        ui.onNodeWithText(label(R.string.access_sms)).performScrollTo().assertIsOff()
            .performSemanticsAction(SemanticsActions.OnClick)
        assertEquals(SectionAction.RequestSms, action)
        assertTrue(writes.isEmpty())
    }

    @Test fun tabsOpenDevicesAndEverySettingsDetail() {
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        var section by mutableStateOf(SectionState(data = data))
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = section), {
                    section = when (it) {
                        is SectionAction.Tab -> section.navigate(it.tab)
                        is SectionAction.Page -> section.navigate(AppTab.Settings, it.page)
                        is SectionAction.Device -> section.navigate(AppTab.Devices, device = it.id)
                        SectionAction.Back -> section.back()
                        else -> section
                    }
                })
            }
        }
        ui.onNodeWithContentDescription(label(R.string.devices)).performClick()
        ui.onNodeWithContentDescription(label(R.string.devices)).assertIsSelected()
        ui.onNodeWithText("Tablet").assertExists()
        ui.onNodeWithText("Laptop").performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
        ui.runOnIdle { assertEquals("d", section.selectedDevice) }
        ui.onNodeWithContentDescription(label(R.string.back)).performClick()
        ui.onNodeWithContentDescription(label(R.string.settings)).performClick()
        for (page in SettingPage.entries) {
            ui.onNodeWithText(label(page.title)).performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
            ui.runOnIdle { assertEquals(page, section.page) }
            ui.onNodeWithContentDescription(label(R.string.back)).performClick()
            ui.runOnIdle { assertEquals(AppTab.Settings, section.tab); assertTrue(section.atRoot) }
        }
    }

    @Test fun switchesDispatchVersionedChangesAndKeepLastChannel() {
        val data = runBlocking { repository.load(AppTab.Settings, null) }
        var page by mutableStateOf(SettingPage.Sync)
        var action: HomeAction? = null
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(AppTab.Settings, page, data = data)),
                    { action = it })
            }
        }
        ui.onNodeWithText(label(R.string.sec_enabled)).assertIsOn().performClick()
        ui.runOnIdle {
            assertEquals(SectionAction.Save("v1", SettingChange.Sync(SyncOption.Enabled, false)), action)
            page = SettingPage.History
        }
        ui.onNodeWithText(label(R.string.sec_cleanup)).assertIsOn().performClick()
        ui.runOnIdle {
            assertEquals(SectionAction.Save("v1", SettingChange.Cleanup(false)), action)
            page = SettingPage.Developer
        }
        ui.onNodeWithText(label(R.string.sec_direct)).assertIsOn().assertIsNotEnabled()
    }

    @Test fun settingsPreserveUnknownFieldsAndRejectStaleOrUnauthorizedWrites() = runBlocking {
        val snapshot = repository.load(AppTab.Devices, null)
        assertTrue(snapshot.devices.first().online)
        assertFalse(snapshot.devices.last().online)
        val request = SectionAction.Save(snapshot.revision, SettingChange.Days(30))
        repository.save(request)
        assertTrue(runCatching { repository.save(request.copy(revision = "old")) }.exceptionOrNull() is IllegalStateException)
        val pending = DevicePath("p", 1, "test", authorized = false, connected = false, enabled = false)
        assertTrue(runCatching {
            repository.save(request.copy(change = SettingChange.Binding(pending, true)))
        }.exceptionOrNull() is IllegalArgumentException)
        val saved = writes.single()
        assertEquals("v1", saved.getString("expected_revision"))
        val history = saved.getJSONObject("value").getJSONObject("history")
        assertEquals(30, history.getInt("retention_days"))
        assertEquals(42, history.getInt("unknown"))
    }

    @Test fun updatedDeviceInvalidatesOpenConfirmation() {
        if (BuildConfig.LAB) return
        val path = DevicePath("path", 7, "builtin.tailcat", false, false, false, pending = true)
        var row by mutableStateOf(DeviceRow("fixture", 8, "Laptop", "fingerprint", false,
            true, "", "", listOf(path)))
        var action: SettingChange? = null
        ui.setContent { MaterialTheme { DeviceReview(row, true) { action = it } } }
        ui.onNodeWithText(label(R.string.pair_approve)).performClick()
        ui.onNodeWithText(label(R.string.pair_verify)).assertIsDisplayed()
        ui.runOnIdle { row = row.copy(revision = 9) }
        ui.onNodeWithText(label(R.string.pair_verify)).assertDoesNotExist()
        ui.runOnIdle { assertNull(action) }
    }

    @Test fun hostControlsOnlyWriteTheRequestedSetting() = runBlocking {
        if (BuildConfig.LAB) return@runBlocking
        val calls = mutableListOf<String>()
        val client = AndroidEngineClient { method, args ->
            calls.add(method)
            when (method) {
                "getNativeSyncStatus" -> """{"notification_permission_granted":false}"""
                "setAutomaticCapture" -> { assertTrue(args.getBoolean(0)); "" }
                "updateBackgroundSyncConfig" -> {
                    val patch = JSONObject(args.getString(0))
                    assertEquals(1, patch.length())
                    assertEquals("wifi", patch.getString("network"))
                    "{}"
                }
                else -> error(method)
            }
        }
        val repo = SectionRepository(client, Dispatchers.IO, { true }, {})
        suspend fun change(option: HostOption) =
            repo.save(SectionAction.Save("v1", SettingChange.Host(option, true)))
        change(HostOption.Capture)
        change(HostOption.Wifi)
        assertTrue(runCatching { change(HostOption.Background) }.exceptionOrNull() is IllegalStateException)
        assertEquals(listOf("setAutomaticCapture", "updateBackgroundSyncConfig", "getNativeSyncStatus"), calls)
    }
}
