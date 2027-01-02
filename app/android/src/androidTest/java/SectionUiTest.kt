package app.uniclipboard.engine

import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.runtime.*
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.launch
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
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
                "foreground_notification":false,"ignoring_battery_optimizations":false,"exclude_from_recents":false,
                "background_download":true,"background_upload":true,"network":"any",
                "clipboard_access_method":"overlay-polling","sms_permission":false,"sms_enabled":false,
                "authorization":{"status":"unauthorized","monitoring_status":"ready"}}"""
            "listCandidates" -> "[]"
            "updateSettings" -> { writes.add(JSONObject(args.getString(0))); "{}" }
            else -> error(method)
        }
    }, Dispatchers.IO, { true }, {})

    @Test fun backgroundDirectionsAndMethodChoiceRespectUserConsent() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Settings, SettingPage.Background) }
        var action: HomeAction? = null
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(tab = AppTab.Settings,
                    page = SettingPage.Background, data = data)), { action = it })
            }
        }
        ui.onNodeWithText(label(R.string.bg_pair)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.sec_bg_send)).performScrollTo().assertIsNotEnabled()
        ui.onNodeWithText(label(R.string.sec_bg_receive)).performScrollTo().assertIsNotEnabled()
        ui.onNodeWithText(label(R.string.done)).performClick()
        ui.onNodeWithText(label(R.string.sec_bg_send)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.access_method)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.access_poll)).assertIsSelected()
        ui.onNodeWithText(label(R.string.access_shizuku)).performScrollTo().performClick()
        val confirmTitle = InstrumentationRegistry.getInstrumentation().targetContext
            .getString(R.string.bg_switch, label(R.string.access_shizuku))
        val confirm = ui.onNodeWithText(confirmTitle).assertIsEnabled()
            .fetchSemanticsNode().config[SemanticsActions.OnClick].action!!
        ui.mainClock.autoAdvance = false
        try {
            ui.onNodeWithText(label(R.string.cancel)).performClick()
            ui.runOnUiThread { confirm() }
            ui.mainClock.advanceTimeByFrame()
            ui.onNodeWithText(confirmTitle).assertIsNotEnabled()
        } finally {
            ui.mainClock.autoAdvance = true
        }
        ui.waitForIdle()
        assertNull(action)
        ui.onNodeWithText(label(R.string.access_method)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.access_poll)).assertIsSelected()
        ui.onNodeWithText(label(R.string.access_event)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.bg_event)).assertExists()
        assertNull(action)
        val switch = InstrumentationRegistry.getInstrumentation().targetContext
            .getString(R.string.bg_switch, label(R.string.access_event))
        ui.onNodeWithText(switch).assertIsDisplayed().performClick()
        assertEquals(SectionAction.Save("v1", SettingChange.Access(ClipboardAccessMethod.OVERLAY_EVENT)), action)
    }

    @Test fun adbSetupTracksOnlyTheCurrentAuthorization() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Settings, SettingPage.Background) }
        var host by mutableStateOf(requireNotNull(data.hostSync).copy(background = true, running = true,
            persistent = true, capture = true, applyReceived = true, method = ClipboardAccessMethod.OVERLAY_EVENT,
            authorization = "ready", monitor = "setup-required", setupCommand = "fixture"))
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(tab = AppTab.Settings,
                    page = SettingPage.Background, data = data.copy(hostSync = host))), { actions.add(it) })
            }
        }
        ui.onNodeWithText(label(R.string.bg_steps)).performClick()
        ui.onNodeWithText(label(R.string.bg_copy)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.bg_check)).performClick()
        ui.runOnIdle {
            assertEquals(listOf(SectionAction.CopySetup, SectionAction.Refresh), actions)
            host = host.copy(monitor = "ready", setupCommand = null)
        }
        ui.onNodeWithText(label(R.string.bg_copy)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.bg_steps)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.access_ready), substring = true).assertExists()
        ui.runOnIdle { host = host.copy(monitor = "setup-required", setupCommand = "another fixture") }
        ui.onNodeWithText(label(R.string.bg_steps)).assertIsDisplayed()
        ui.onNodeWithText(label(R.string.bg_copy)).assertDoesNotExist()
    }

    @Test fun methodPickerKeepsConfirmationInPlace() {
        ui.setContent {
            MaterialTheme {
                MethodSheet(ClipboardAccessMethod.SHIZUKU, true, {}, { error("Unexpected save") })
            }
        }
        val button = ui.onNode(hasText(label(R.string.bg_current)) and hasClickAction() and !isSelectable())
        val initial = button.assertIsDisplayed().assertIsNotEnabled().fetchSemanticsNode().boundsInWindow
        for (method in listOf(R.string.access_event, R.string.access_poll)) {
            ui.onNodeWithText(label(method)).performScrollTo().performClick().assertIsSelected()
            val title = InstrumentationRegistry.getInstrumentation().targetContext.getString(R.string.bg_switch, label(method))
            val bounds = ui.onNodeWithText(title).assertIsDisplayed().fetchSemanticsNode().boundsInWindow
            PixelGate.requireRule(Law.Geometry, initial == bounds, "Method confirmation moved")
        }
    }

    @Test fun backgroundSheetsRouteOnlyConfirmedChanges() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Settings, SettingPage.Background) }
        val host = requireNotNull(data.hostSync).copy(background = true, capture = true, upload = false)
        val actions = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(tab = AppTab.Settings,
                    page = SettingPage.Background, data = data.copy(hostSync = host))), { actions.add(it) })
            }
        }
        fun tap(id: Int) = ui.onNodeWithText(label(id)).performScrollTo().performClick()
        fun done() = ui.onNodeWithText(label(R.string.done)).performClick()
        tap(R.string.bg_pair)
        tap(R.string.sec_bg_send)
        ui.onNodeWithText(label(R.string.cancel)).performClick()
        ui.onNodeWithText(label(R.string.sec_bg_send)).assertIsOff()
        assertTrue(actions.isEmpty())
        tap(R.string.sec_bg_send)
        ui.onNodeWithText(label(R.string.bg_continue)).performClick()
        done()
        tap(R.string.bg_network)
        tap(R.string.bg_cellular)
        done()
        tap(R.string.bg_sms)
        tap(R.string.access_sms)
        done()
        tap(R.string.bg_system)
        tap(R.string.sec_notifications)
        ui.runOnIdle {
            assertEquals(listOf(SectionAction.Save("v1", SettingChange.Host(HostOption.Upload, true)),
                SectionAction.Save("v1", SettingChange.Host(HostOption.Wifi, true)),
                SectionAction.RequestSms, SectionAction.Visit(Destination.Notifications)), actions)
        }
    }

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

    @Test fun settingsWaitForHostValuesAndKeepSwitchColorsDuringRefresh() {
        if (BuildConfig.LAB) return
        val devices = runBlocking { repository.load(AppTab.Devices, null) }
        val settings = runBlocking { repository.load(AppTab.Settings, null) }
        val host = requireNotNull(settings.hostSync).copy(applyReceived = true, capture = false)
        var section by mutableStateOf(SectionState(tab = AppTab.Devices, data = devices)
            .navigate(AppTab.Settings).copy(loading = true))
        ui.setContent {
            MaterialTheme { HomeContent(HomeUiState(ready = true, section = section), {}) }
        }
        val apply = ui.onNodeWithText(label(R.string.sec_apply))
        val push = ui.onNodeWithText(label(R.string.sec_push))
        apply.assertDoesNotExist()
        push.assertDoesNotExist()
        ui.runOnIdle { section = section.copy(data = settings.copy(hostSync = host), loading = false) }
        apply.assertIsOn().assertIsEnabled()
        push.assertIsOff().assertIsEnabled()
        val before = listOf(apply, push).map { it.captureToImage().asAndroidBitmap() }
        ui.runOnIdle { section = section.copy(loading = true) }
        listOf(apply, push).forEachIndexed { index, row ->
            row.assertIsNotEnabled()
            assertTrue(before[index].sameAs(row.captureToImage().asAndroidBitmap()))
        }
        ui.runOnIdle { section = section.copy(loading = false) }
        apply.assertIsOn().assertIsEnabled()
        push.assertIsOff().assertIsEnabled()
    }

    @Test fun reportsRequireExplicitUploadAndReturnToDiagnostics() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Settings, null) }
        var section by mutableStateOf(SectionState(AppTab.Settings, SettingPage.Diagnostics, data = data))
        val commands = mutableListOf<ReportOperation>()
        var archives = 0
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = section), { action ->
                    when (action) {
                        ReportAction.Open -> section = section.copy(reports = ReportPanel(preview = ReportSummary(12, 3040, true)))
                        ReportAction.Export -> archives++
                        ReportAction.Dismiss -> section = section.copy(reports = null)
                        is ReportAction.Command -> commands.add(action.operation)
                        else -> Unit
                    }
                })
            }
        }
        ui.onNodeWithText(label(R.string.report_zip)).performScrollTo().performClick()
        val entry = ui.onNodeWithText(label(R.string.report_entry)).performScrollTo()
        val original = entry.fetchSemanticsNode()
        entry.performClick()
        assertEquals(original.id, entry.fetchSemanticsNode().id)
        ui.onNodeWithTag("support-report-summary").assertIsDisplayed()
        ui.onNodeWithText(label(R.string.report_partial)).assertExists()
        ui.onNodeWithTag("support-report-id").assertDoesNotExist()
        ui.onNodeWithText(label(R.string.cancel)).assertDoesNotExist()
        ui.onNode(SemanticsMatcher.keyIsDefined(SemanticsActions.Dismiss))
            .performSemanticsAction(SemanticsActions.Dismiss)
        ui.runOnIdle { assertNull(section.reports) }
        ui.onNodeWithTag("support-report-summary").assertDoesNotExist()
        assertEquals(original.id, entry.fetchSemanticsNode().id)
        ui.onNodeWithText(label(R.string.report_entry)).performScrollTo().performClick()
        ui.runOnIdle { assertEquals(1, archives); assertTrue(commands.isEmpty()) }
        ui.onNodeWithTag("support-report-upload").performScrollTo().performClick()
        ui.runOnIdle {
            assertEquals(listOf(ReportOperation.Upload), commands)
            section = section.copy(reports = ReportPanel(listOf(ReportReceipt("demo", 1, 100, false, false)), 0))
        }
        ui.onNodeWithText(label(R.string.report_delete)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.cancel)).performClick()
        ui.runOnIdle { assertEquals(1, commands.size) }
        ui.onNodeWithText(label(R.string.report_delete)).performScrollTo().performClick()
        val confirmation = isDialog() and hasAnyDescendant(hasText(label(R.string.report_delete_title)))
        ui.onNode(hasText(label(R.string.report_delete)) and hasAnyAncestor(confirmation)).performClick()
        ui.runOnIdle { assertEquals(listOf(ReportOperation.Upload, ReportOperation.Delete), commands) }
    }

    @Test fun reportCopyUsesTheSheetWindowAndKeepsTheReceiptOnFailure() {
        if (BuildConfig.LAB) return
        org.junit.Assume.assumeTrue(android.os.Build.HARDWARE.startsWith("ranchu") ||
            android.os.Build.HARDWARE.startsWith("goldfish"))
        val app = InstrumentationRegistry.getInstrumentation().targetContext.applicationContext
        val history = HistoryRepository(app)
        val row = ReportReceipt("demo", 1, System.currentTimeMillis() + 60000, false, false)
        var section by mutableStateOf(SectionState(AppTab.Settings, SettingPage.Diagnostics,
            reports = ReportPanel(listOf(row), 0)))
        try {
            history.active = true
            history.focused = false
            runBlocking { history.open() }
            ui.setContent {
                val scope = rememberCoroutineScope()
                val controller = remember {
                    ReportController(history, scope, scope, { section }, { section = it }, {}, {})
                }
                MaterialTheme {
                    ReportSheet(checkNotNull(section.reports)) { if (it is ReportAction) controller.handle(it) }
                }
            }
            val copy = ui.onNodeWithText(label(R.string.report_copy))
            copy.performScrollTo().performClick()
            ui.waitUntil(5000) { section.reports?.status != null }
            ui.runOnIdle {
                assertEquals(R.string.clipboard_done, section.reports?.status)
                val clip = app.getSystemService(android.content.ClipboardManager::class.java).primaryClip!!
                assertTrue(clip.description.extras.getBoolean("android.content.extra.IS_SENSITIVE"))
                assertEquals(row.id, clip.getItemAt(0).text.toString())
                history.active = false
            }
            copy.performScrollTo().performClick()
            ui.waitUntil(5000) { section.reports?.status == R.string.action_failed }
            ui.onNodeWithTag("support-report-id").assertTextEquals(row.id)
        } finally {
            history.active = false
            runBlocking { history.close() }
        }
    }

    @Test fun tabsOpenDevicesAndEverySettingsDetail() {
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        val settings = runBlocking { repository.load(AppTab.Settings, null) }
        var section by mutableStateOf(SectionState(data = data))
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = section), {
                    section = when (it) {
                        is SectionAction.Tab -> section.navigate(it.tab).copy(
                            data = if (it.tab == AppTab.Settings) settings else data)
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

    @Test fun storageSavesOnlyConfirmedCleanupAndChangedLimits() {
        val mib = 1024L * 1024
        val data = runBlocking { repository.load(AppTab.Settings, null) }
            .copy(maxBytes = 4096 * mib, fileBytes = 100 * mib)
        var saving by mutableStateOf(false)
        val saves = mutableListOf<SectionAction.Save>()
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = SectionState(
                    AppTab.Settings, SettingPage.Storage, data = data, saving = saving
                )), { if (it is SectionAction.Save) saves.add(it) })
            }
        }
        fun row(id: Int) = ui.onNodeWithText(label(id)).performScrollTo()
        fun expect(vararg changes: SettingChange) = ui.runOnIdle {
            assertEquals(changes.map { SectionAction.Save(data.revision, it) }, saves)
        }

        row(R.string.sec_clear_previews).performClick()
        ui.onNodeWithText(label(R.string.sec_preview_message)).assertIsDisplayed()
        expect()
        ui.onNodeWithText(label(R.string.cancel)).performClick()
        expect()
        row(R.string.sec_clear_previews).performClick()
        ui.onNodeWithText(label(R.string.sec_storage_confirm)).performClick()
        val cleanup = SettingChange.ClearPreviews
        expect(cleanup)

        row(R.string.sec_storage_limit).performClick()
        ui.onNode(hasText(formatBytes(data.maxBytes)) and hasAnyAncestor(isPopup())).performClick()
        expect(cleanup)
        row(R.string.sec_storage_limit).performClick()
        ui.onNodeWithText(formatBytes(2048 * mib)).performClick()
        val storage = SettingChange.Storage(2048 * mib)
        expect(cleanup, storage)
        row(R.string.sec_file_limit).performClick()
        ui.onNodeWithText(formatBytes(25 * mib)).performClick()
        val file = SettingChange.FileLimit(25 * mib)
        expect(cleanup, storage, file)

        ui.runOnIdle { saving = true }
        for (id in listOf(R.string.sec_storage_limit, R.string.sec_file_limit, R.string.sec_clear_previews)) {
            row(id).assertIsNotEnabled().performTouchInput { click() }
            ui.onNode(isPopup()).assertDoesNotExist()
            ui.onNodeWithText(label(R.string.sec_storage_confirm)).assertDoesNotExist()
            expect(cleanup, storage, file)
        }
    }

    @Test fun developerStatsRefreshAndResetWithoutChangingTransport() {
        val actions = mutableListOf<SectionAction>()
        val app = InstrumentationRegistry.getInstrumentation().targetContext.applicationContext as android.app.Application
        val history = HistoryRepository(app)
        val data = runBlocking { repository.load(AppTab.Settings, null) }
        lateinit var controller: SectionController
        ui.setContent {
            val scope = rememberCoroutineScope()
            controller = remember { SectionController(app, scope, scope, history, { false }, {}, {}, {}) }
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = controller.state.copy(data = data)), {
                    if (it is SectionAction) {
                        actions.add(it)
                        controller.handle(it)
                    }
                })
            }
        }
        ui.runOnIdle {
            controller.smoothness.frame(1, 100f, R.string.clipboard)
            controller.smoothness.frame(20_000_001, 100f, R.string.clipboard)
            controller.handle(SectionAction.Page(SettingPage.Developer))
        }
        ui.onNodeWithText("500 ms/s").performScrollTo().assertIsDisplayed()
        ui.onNodeWithText(label(R.string.clipboard)).performScrollTo().assertIsDisplayed()
        ui.runOnIdle {
            controller.smoothness.frame(30_000_001, 100f, R.string.search)
            controller.refresh()
        }
        ui.onNodeWithText(label(R.string.search)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.frames_refresh)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.search)).performScrollTo().assertIsDisplayed()
        ui.runOnIdle { assertEquals(listOf(SectionAction.RefreshFrames), actions) }
        ui.onNodeWithText(label(R.string.frames_reset)).performScrollTo().performClick()
        ui.onNodeWithText(label(R.string.frames_empty)).performScrollTo().assertIsDisplayed()
        ui.onNodeWithText(label(R.string.frames_pages)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.sec_direct)).assertIsOn().assertIsNotEnabled()
        ui.runOnIdle { assertEquals(listOf(SectionAction.RefreshFrames, SectionAction.ResetFrames), actions) }
    }

    @Test fun developerSettingsOfferSetupReplayOutsideLab() {
        val data = runBlocking { repository.load(AppTab.Settings, null) }
        val actions = mutableListOf<HomeAction>()
        var page by mutableStateOf(SettingPage.Network)
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true,
                    section = SectionState(AppTab.Settings, page, data = data)),
                    { actions.add(it) })
            }
        }
        val replay = ui.onNodeWithText(label(R.string.guide_replay))
        replay.assertDoesNotExist()
        ui.runOnIdle { page = SettingPage.Developer }
        if (BuildConfig.LAB) replay.assertDoesNotExist() else {
            replay.performScrollTo().performClick()
            ui.runOnIdle { assertEquals(listOf(HomeAction.ReplayGuide), actions) }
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
        val pending = DevicePath("p", 1, "test", authorized = false, connection = "", enabled = false)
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
        val path = DevicePath("path", 7, "builtin.tailcat", false, "", false, pending = true)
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

    @Test fun resumeKeepsUserDirectionsAndServiceChoice() = runBlocking {
        if (BuildConfig.LAB) return@runBlocking
        for (paused in listOf(false, true)) {
            val patches = mutableListOf<JSONObject>()
            val repo = SectionRepository(AndroidEngineClient { method, args ->
                when (method) {
                    "getNativeSyncStatus" -> """{"notification_permission_granted":true,"temp_disabled":$paused,"foreground_notification":false}"""
                    "updateBackgroundSyncConfig" -> { patches.add(JSONObject(args.getString(0))); "{}" }
                    else -> error(method)
                }
            }, Dispatchers.IO, { true }, {})
            repo.save(SectionAction.Save("v1", SettingChange.Host(HostOption.Background, true)))
            val patch = patches.single()
            assertTrue(patch.getBoolean("enabled"))
            assertFalse(patch.getBoolean("temp_disabled"))
            if (paused) assertEquals(2, patch.length()) else {
                assertTrue(patch.getBoolean("foreground_notification"))
                assertTrue(patch.getBoolean("background_upload"))
                assertTrue(patch.getBoolean("background_download"))
            }
        }
    }

    @Test fun hostControlsOnlyWriteTheRequestedSetting() = runBlocking {
        if (BuildConfig.LAB) return@runBlocking
        val calls = mutableListOf<String>()
        val client = AndroidEngineClient { method, args ->
            calls.add(method)
            when (method) {
                "getNativeSyncStatus" -> """{"notification_permission_granted":false,"temp_disabled":false}"""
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

    @Test fun rootTabsKeepTheSameNavigationNodesInAllSixDirections() {
        var section by mutableStateOf(SectionState())
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = section), {
                    if (it is SectionAction.Tab) section = section.navigate(it.tab)
                })
            }
        }
        fun node(tab: AppTab) = ui.onNodeWithContentDescription(label(tab.label))
        val ids = AppTab.entries.map { node(it).fetchSemanticsNode().id }
        for (tab in listOf(AppTab.Devices, AppTab.Settings, AppTab.Home, AppTab.Settings, AppTab.Devices, AppTab.Home)) {
            node(tab).performClick()
            node(tab).assertIsSelected()
            assertEquals(ids, AppTab.entries.map { node(it).fetchSemanticsNode().id })
        }
    }

    @Test fun reselectingRootTabsNeverStartsRefresh() {
        val app = InstrumentationRegistry.getInstrumentation().targetContext.applicationContext as android.app.Application
        val history = HistoryRepository(app)
        var checks = 0
        ui.setContent {
            val scope = rememberCoroutineScope()
            // Stop at the refresh readiness check, before any Binder traffic.
            val controller = remember {
                SectionController(app, scope, scope, history, { checks++; false }, {}, {}, {})
            }
            MaterialTheme {
                HomeContent(HomeUiState(ready = true, section = controller.state), {
                    if (it is SectionAction) controller.handle(it)
                })
            }
        }
        for ((index, tab) in listOf(AppTab.Devices, AppTab.Settings, AppTab.Devices).withIndex()) {
            val target = ui.onNodeWithContentDescription(label(tab.label))
            target.performClick()
            target.assertIsSelected()
            repeat(5) { target.performClick() }
            ui.runOnIdle { assertEquals(index * 2 + 1, checks) }
            ui.onNodeWithContentDescription(label(R.string.sec_refresh)).performClick()
            ui.runOnIdle { assertEquals(index * 2 + 2, checks) }
        }
    }

    @Test fun dragCommitsOnlyOnReleaseAndInputTakesFocus() {
        var tab by mutableStateOf(AppTab.Home)
        ui.setContent {
            MaterialTheme {
                NavigationPill(tab, false, 64.dp, { tab = it }, Modifier.testTag("pill"))
                if (tab == AppTab.Settings) PairingDialog(remember { PairingPanel.Input("") }) {}
            }
        }
        ui.onNodeWithTag("pill").performTouchInput {
            down(percentOffset(.2f, .5f))
            moveTo(percentOffset(.7f, .5f))
            cancel()
        }
        ui.runOnIdle { assertEquals(AppTab.Home, tab) }
        ui.onNodeWithTag("pill").performTouchInput { swipe(percentOffset(.2f, .5f), percentOffset(.7f, .5f), 360) }
        ui.waitForIdle()
        ui.runOnIdle { assertEquals(AppTab.Settings, tab) }
        ui.onNode(hasSetTextAction()).assertIsFocused()
    }

    @Test fun recommendedRowRequiresExplicitRequest() {
        if (BuildConfig.LAB) return
        val item = Suggestion("candidate", "builtin.tailcat", "Test laptop", false)
        val data = runBlocking { repository.load(AppTab.Devices, null) }.copy(suggestions = listOf(item))
        var action: HomeAction? = null
        ui.setContent { MaterialTheme {
            HomeContent(HomeUiState(ready = true, section = SectionState(AppTab.Devices, data = data)), { action = it })
        } }
        ui.onNodeWithText(item.name).performScrollTo().performSemanticsAction(SemanticsActions.OnClick)
        ui.runOnIdle { assertSame(item, (action as PairingAction.Suggest).candidate) }
    }

    @Test fun nearbyVoteUsesOnlyReviewedRevisionsAndScope() {
        val peer = DeviceRow("peer", 9, "Test", "proof", false, true, "", "", listOf(
            DevicePath("l", 4, "engine:lan", false, "", true, true),
            DevicePath("t", 5, "builtin.tailcat", false, "", true, true)), true)
        val review = LanReview(peer, "request", false)
        val vote = JSONObject(review.decision(true, false))
        assertEquals("request", vote.getString("lan_request_id"))
        assertEquals("proof", vote.getString("expected_fingerprint"))
        assertEquals(9, vote.getInt("expected_revision"))
        assertEquals(1, vote.getJSONArray("bindings").length())
        assertEquals(4, vote.getJSONArray("bindings").getJSONObject(0).getInt("expected_revision"))
        assertEquals(2, JSONObject(review.decision(true, true)).getJSONArray("bindings").length())
        assertEquals(0, JSONObject(review.decision(false, false)).getJSONArray("bindings").length())
        assertTrue(runCatching { LanReview(peer, "request", true).decision(true, true) }.isFailure)
    }

    @Test fun cancelledOpenClosesBeforeReplacementAndNeverPublishes() = runBlocking {
        val started = CountDownLatch(1)
        val release = CountDownLatch(1)
        val calls = mutableListOf<String>()
        var count = 0
        val session = NearbySession(AndroidEngineClient { method, args ->
            check(method == "nearby")
            val req = JSONObject(args.getString(0))
            if (req.getString("action") == "open") {
                count++
                calls.add("open$count")
                started.countDown()
                check(release.await(5, TimeUnit.SECONDS))
                """{"window":"$count","status":"denied"}"""
            } else {
                calls.add(req.getString("action") + req.getString("window"))
                "{}"
            }
        }, Dispatchers.IO) { true }
        val first = launch(Dispatchers.Default) { session.run { fail("retired discovery published") } }
        assertTrue(started.await(5, TimeUnit.SECONDS))
        first.cancel()
        val second = launch(Dispatchers.Default) { session.run { assertEquals("denied", it.status) } }
        release.countDown()
        first.join()
        second.join()
        assertEquals(listOf("open1", "close1", "open2", "close2"), calls)
    }

    @Test fun deviceSummaryReflectsApprovalAndActualSyncPaths() {
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        val laptop = data.devices.first { it.trusted }
        val ready = data.copy(devices = listOf(laptop))
        assertEquals(R.string.sec_first, syncHeading(data.copy(devices = emptyList())))
        assertEquals(R.string.sec_needs_review, syncHeading(data))
        assertEquals(R.string.sec_ready, syncHeading(ready))
        assertEquals(R.string.sec_sync_disabled, syncHeading(ready.copy(sync = emptySet())))
        assertEquals(R.string.peer_paused, syncHeading(ready.copy(devices = listOf(
            laptop.copy(paths = laptop.paths.map { it.copy(enabled = false) })))))
        assertEquals(R.string.sec_none_online, syncHeading(ready.copy(devices = listOf(
            laptop.copy(paths = laptop.paths.map { it.copy(connection = "disconnected") })))))
    }

    @Test fun deviceRowKeepsStatusVisibleWithLongName() {
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        val laptop = data.devices.first { it.trusted }
        val name = "Arbeitsplatzrechner im Konferenzraum West, Obergeschoss"
        val path = laptop.paths.single()
        val peers = listOf(laptop.copy(name = name), laptop.copy(id = "mac", name = "MacBook Air",
            paths = listOf(path.copy(connection = "connecting"))), laptop.copy(id = "tablet", name = "iPad mini",
            paths = listOf(path.copy(enabled = false))))
        ui.setContent { MaterialTheme {
            HomeContent(HomeUiState(ready = true, section = SectionState(AppTab.Devices,
                data = data.copy(devices = peers))), {})
        } }
        ui.onNodeWithText(name).assertIsDisplayed().assertHasClickAction()
        for (status in listOf(PeerStatus.Online, PeerStatus.Connecting, PeerStatus.Paused)) {
            ui.onNodeWithText(label(status.label)).performScrollTo().assertIsDisplayed()
        }
    }

    @Test fun syncReadyCardStaysStillAcrossTwoRefreshes() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        val ready = data.copy(devices = data.devices.filter { it.trusted })
        var section by mutableStateOf(SectionState(AppTab.Devices, data = ready))
        ui.setContent { MaterialTheme {
            HomeContent(HomeUiState(ready = true, section = section), {})
        } }
        val title = ui.onNodeWithText(label(R.string.sec_ready))
        val add = ui.onNodeWithText(label(R.string.device_add))
        val scan = ui.onNodeWithContentDescription(label(R.string.pair_scan))
        fun card(): android.graphics.Bitmap {
            val top = title.fetchSemanticsNode().boundsInRoot.top.toInt()
            val bottom = scan.fetchSemanticsNode().boundsInRoot.bottom.toInt()
            val screen = ui.onRoot().captureToImage().asAndroidBitmap()
            return android.graphics.Bitmap.createBitmap(screen, 0, top, screen.width, bottom - top)
        }
        val initial = card()
        repeat(2) {
            ui.runOnIdle { section = section.copy(loading = true) }
            assertTrue("Card changed during refresh", initial.sameAs(card()))
            add.assertIsEnabled()
            scan.assertIsEnabled()
            ui.onNodeWithText(label(R.string.sec_name)).assertIsNotEnabled()
            ui.runOnIdle { section = section.copy(loading = false, data = ready.copy(revision = "r$it")) }
            assertTrue("Card changed after refresh", initial.sameAs(card()))
        }
        ui.runOnIdle { section = section.copy(saving = true) }
        add.assertIsNotEnabled()
        scan.assertIsNotEnabled()
        ui.runOnIdle { section = section.copy(saving = false, data = ready.copy(sync = emptySet())) }
        ui.onNodeWithText(label(R.string.sec_sync_disabled)).assertIsDisplayed()
    }

    @Test fun addDeviceShowsMethodsBeforeStartingPairing() {
        if (BuildConfig.LAB) return
        val data = runBlocking { repository.load(AppTab.Devices, null) }
        val actions = mutableListOf<HomeAction>()
        ui.setContent { MaterialTheme {
            HomeContent(HomeUiState(ready = true, section = SectionState(AppTab.Devices,
                data = data.copy(devices = data.devices.filter { it.trusted }))), { actions.add(it) })
        } }
        ui.onNodeWithText(label(R.string.sec_ready)).assertIsDisplayed()
        ui.onNodeWithText(label(R.string.pair_enter)).assertDoesNotExist()
        ui.onNodeWithText(label(R.string.device_add)).performClick()
        ui.onNodeWithText(label(R.string.pair_show)).assertExists()
        ui.runOnIdle { assertTrue(actions.none { it is PairingAction }) }
        ui.onNodeWithText(label(R.string.pair_enter)).performScrollTo().performClick()
        ui.waitForIdle()
        ui.runOnIdle { assertTrue(actions.filterIsInstance<PairingAction>().single() is PairingAction.Input) }
        ui.onNodeWithText(label(R.string.pair_enter)).assertDoesNotExist()
        ui.onNodeWithContentDescription(label(R.string.pair_scan)).performClick()
        ui.runOnIdle { assertEquals(PairingAction.Scan, actions.last()) }
    }
}
