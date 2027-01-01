package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.unit.dp
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.InputMode
import androidx.compose.ui.input.InputModeManager
import androidx.compose.ui.platform.LocalInputModeManager
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class HomeUiTest {
    @get:Rule val ui = createComposeRule()
    private fun label(id: Int) = InstrumentationRegistry.getInstrumentation().targetContext.getString(id)

    @Test fun recipientTrackStartsAtTopAndFollowsConcentricCornersClockwise() {
        for (density in listOf(1f, 2.625f, 4f)) for (radius in listOf(12f, 14f, 16f)) {
            val path = avatarTrack(66f * density, 4f * density, radius * density)
            val measure = androidx.compose.ui.graphics.PathMeasure().apply { setPath(path, true) }
            val outer = radius + 5f
            // PathMeasure approximates curves with chords. Check the analytical perimeter at
            // high density and the actual stroke center at every density, including mdpi.
            if (density == 4f) assertEquals(4 * (62 - 2 * outer) + 2 * Math.PI * outer,
                measure.length.toDouble() / density, 0.5)
            val corner = 2 + outer - outer / kotlin.math.sqrt(2f)
            for ((fraction, x, y) in listOf(Triple(0f, 33f, 2f), Triple(.125f, 66f - corner, corner),
                Triple(.25f, 64f, 33f), Triple(.5f, 33f, 64f), Triple(.75f, 2f, 33f))) {
                val pos = measure.getPosition(fraction * measure.length) / density
                assertEquals(x, pos.x, .25f)
                assertEquals(y, pos.y, .25f)
            }
        }
    }

    @Test fun sendSheetKeepsActionsVisibleAndConfirmsCancellationForTheBusyPeerOnly() {
        val row = Entry("demo", false, 0, 10, "v1", emptyList())
        val owner = Any()
        val peers = List(8) { Peer("id$it", "Peer $it", "", true, false, false, "computer") }
        val panel = PanelState(owner, row, "", emptySet(), false, mapOf("id0" to Receipt(Delivery.Sending, 63)))
        var current by mutableStateOf(panel)
        val events = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme {
                SendSheet(SendUiState(current, tracking = owner, peers = peers), Preview("demo")) { events.add(it) }
            }
        }
        ui.onNodeWithText(label(R.string.broadcast)).assertIsDisplayed()
        ui.onNodeWithText("Peer 0").performClick()
        ui.onNodeWithText(label(R.string.cancel_again)).assertIsDisplayed()
        assertTrue(events.isEmpty())
        ui.onNodeWithText("Peer 0").performClick()
        ui.runOnIdle {
            assertEquals(HomeAction.Send(owner, SendAction.Cancel("id0")), events.single())
            current = panel.copy(multi = true, selected = setOf("id0"))
        }
        ui.onNodeWithText("Peer 0").assertIsOn()
        ui.onNodeWithText("Peer 1").assertIsOff().performClick()
        ui.runOnIdle { assertEquals(HomeAction.Send(owner, SendAction.Toggle("id1")), events.last()) }
    }

    @Test fun gridUsesTheFirstCachedFrameAndReleasesOnlyTheLastObserver() {
        val row = Entry("photo", true, 1, 1, "v1", emptyList())
        val bitmap = androidx.core.graphics.createBitmap(32, 32)
        val cache = PreviewCache().apply { active = true }
        val key = PreviewKey(row, false, Layout.Grid)
        var count by mutableIntStateOf(2)
        var loads = 0
        val frames = mutableListOf<Boolean>()
        lateinit var store: PreviewStore
        ui.setContent {
            val scope = rememberCoroutineScope()
            store = remember {
                PreviewStore(scope, cache) { loads++; Preview(bitmap = bitmap) }.apply { start() }
            }
            Column {
                repeat(count) {
                    val preview = previewFor(store::lookup, row, false, {
                        if (it is HomeAction.Observe) store.observe(it)
                    }, Layout.Grid)
                    SideEffect { frames.add(preview.bitmap === bitmap) }
                    Text(if (preview.bitmap == null) "pending" else "loaded")
                }
            }
        }
        ui.onAllNodesWithText("loaded").assertCountEquals(2)
        ui.runOnIdle { count = 1 }
        ui.runOnIdle {
            assertNull(cache.cached("photo:v1", Layout.Grid))
            assertSame(bitmap, store.results[key]?.value?.bitmap)
            count = 0
        }
        ui.runOnIdle {
            assertTrue(store.results.isEmpty())
            assertSame(bitmap, cache.cached("photo:v1", Layout.Grid)?.bitmap)
            assertNull(store.lookup(key.copy(row = row.copy(revision = "v2"))))
            assertNull(store.lookup(key.copy(thumbnail = Layout.ListView)))
            frames.clear()
            count = 1
        }
        ui.onNodeWithText("loaded").assertIsDisplayed()
        ui.runOnIdle {
            assertEquals(true, frames.first())
            assertEquals(1, loads)
            assertNull(cache.cached("photo:v1", Layout.Grid))
            cache.evictAll()
            count = 0
        }
        ui.runOnIdle {
            assertNull(cache.cached("photo:v1", Layout.Grid))
            count = 1
        }
        ui.onNodeWithText("loaded").assertIsDisplayed()
        ui.runOnIdle {
            assertEquals(2, loads)
            cache.remove("photo:v1")
            count = 0
        }
        ui.runOnIdle { assertNull(cache.cached("photo:v1", Layout.Grid)) }
    }

    @Test fun onlyMatchingPreviewChangesInvalidateACard() {
        val row = Entry("one", false, 1, 7, "1", emptyList())
        val key = PreviewKey(row, false)
        val results = mutableStateMapOf<PreviewKey, PreviewResult>()
        var renders = 0
        var subscribed = 0
        var shown by mutableStateOf(true)
        ui.setContent {
            if (shown) {
                val preview = previewFor(results::get, row, false, { action ->
                    if (action is HomeAction.Observe) subscribed += if (action.visible) 1 else -1
                })
                SideEffect { renders++ }
                Text(preview.text)
            }
        }
        ui.runOnIdle {
            assertEquals(1, subscribed)
            results[key] = PreviewResult(Preview("expected"))
        }
        ui.onNodeWithText("expected").assertExists()
        val count = ui.runOnIdle {
            results[PreviewKey(row.copy(id = "other"), false)] = PreviewResult(Preview("other"))
            renders
        }
        ui.runOnIdle {
            assertEquals(count, renders)
            shown = false
        }
        ui.runOnIdle { assertEquals(0, subscribed) }
    }

    @Test fun searchReceivesFocusAndRoutesEdits() {
        var query by mutableStateOf(Filters())
        lateinit var input: InputModeManager
        ui.setContent {
            input = LocalInputModeManager.current
            MaterialTheme {
                HomeContent(HomeUiState(search = SearchState(active = true, filters = query), ready = true),
                    { if (it is HomeAction.Filter) query = it.value })
            }
        }
        val field = ui.onNodeWithContentDescription(label(R.string.search))
        field.assertIsFocused().performTextInput("Meeting")
        ui.runOnIdle { assertEquals("Meeting", query.term) }
        // The software test keyboard does not switch Android out of touch mode.
        ui.runOnIdle { assertTrue(input.requestInputMode(InputMode.Keyboard)) }
        field.performKeyInput { pressKey(Key.Tab) }
        ui.onNodeWithContentDescription(label(R.string.clear)).assertIsFocused().performClick()
        ui.runOnIdle { assertEquals("", query.term) }
    }

    @Test fun searchMotionKeepsQueryAndFilterActionsIndependent() {
        var state by mutableStateOf(HomeUiState(ready = true, home = Feed(cursor = null)))
        ui.setContent {
            MaterialTheme {
                HomeContent(state, { action ->
                    when (action) {
                        HomeAction.Search -> state = state.changeSearch(SearchState(active = true))
                        HomeAction.ExitSearch -> state = state.changeSearch(SearchState())
                        is HomeAction.Filter -> state = state.changeSearch(state.search.change(action.value))
                        else -> Unit
                    }
                })
            }
        }
        val search = ui.onNodeWithContentDescription(label(R.string.search))
        search.performClick()
        search.assertIsFocused()
        ui.onNodeWithText(label(R.string.image)).performClick()
        ui.runOnIdle { assertEquals(R.string.image, state.search.filters.kind) }
        ui.onNodeWithText(label(R.string.image)).assertIsSelected().performClick()
        ui.onNodeWithText(label(R.string.file)).performClick()
        ui.runOnIdle { assertEquals(R.string.file, state.search.filters.kind) }
        search.performClick().performTextInput("demo")
        ui.onNodeWithText(label(R.string.clear)).performClick()
        ui.runOnIdle { assertEquals(Filters(term = "demo"), state.search.filters) }
        ui.onNodeWithContentDescription(label(R.string.clear)).performClick()
        search.assertIsFocused()
        ui.onNodeWithText(label(R.string.by_kind)).assertIsDisplayed()
        ui.onNodeWithContentDescription(label(R.string.back)).performClick()
        ui.runOnIdle { assertFalse(state.search.active) }
    }

    @Test fun draftCannotUploadClipboardWhileTargetingDevices() {
        val panel = SendPanel(text = "fixture").apply { multi = true }
        var pick: AddAction? = null
        ui.setContent { MaterialTheme { Draft(panel.snapshot(), false, { panel.draft = it }) { pick = it } } }
        ui.onNodeWithText(label(R.string.read_clipboard)).assertIsNotEnabled()
        val file = ui.onNodeWithText(label(R.string.send_file))
        file.assertIsNotEnabled()
        ui.runOnIdle { panel.selected = setOf("fixture") }
        ui.onNodeWithText(label(R.string.read_clipboard)).assertIsNotEnabled()
        file.assertIsEnabled().performClick()
        ui.runOnIdle { assertEquals(AddAction.File, pick) }
    }

    @Test fun selectedCardTogglesOnlySelection() {
        var selected by mutableStateOf(false)
        val item = Entry("one", false, 1, 7, "1", emptyList(), origin = "remote_device")
        ui.setContent {
            MaterialTheme {
                HistoryCard(HistoryCardState(item, Preview("Fixture"), true, Layout.ListView, false, selected),
                    { fail("delete") }, { selected = !selected }, { fail("copy") }, { fail("menu") })
            }
        }
        ui.onNodeWithText(label(R.string.remote), substring = true).assertExists()
        ui.onNodeWithText("Fixture").assertIsOff().performClick().assertIsOn()
    }

    @Test fun longSelectionExposesStateWithoutComposingEveryToken() {
        val tokens = characterTokens("首" + "中".repeat(4998) + "尾", true)
        ui.setContent {
            val state = remember { mutableStateOf(emptySet<Int>()) }
            TokenFlow(tokens, true, state, selectionRuns(tokens, state.value))
        }
        ui.onNodeWithText("首").assertIsNotSelected().performClick().assertIsSelected()
        ui.onNodeWithText("尾").assertDoesNotExist()
        ui.onNode(hasScrollToIndexAction()).performScrollToIndex(78)
        ui.onNodeWithText("尾").assertExists()
    }

    @Test fun keyboardSizedViewportKeepsDraftAndActionReachable() {
        val panel = SendPanel(text = "fixture")
        ui.setContent {
            MaterialTheme {
                SendLayout(Modifier.size(320.dp, 116.dp), {}, { Button({}) { Text("Send") } }) {
                    LazyVerticalGrid(GridCells.Fixed(1)) {
                        item { Draft(panel.snapshot(), false, { panel.draft = it }) {} }
                        items(5) { Text("Peer $it") }
                    }
                }
            }
        }
        ui.onNodeWithContentDescription(label(R.string.draft)).assertIsDisplayed()
        ui.onNodeWithText("Send").assertIsDisplayed()
        ui.onNode(hasScrollToIndexAction()).performScrollToIndex(5)
        ui.onNodeWithText("Peer 4").assertIsDisplayed()
        ui.onNodeWithText("Send").assertIsDisplayed()
    }

    @Test fun otherDevicesKeepsBothOriginsAcrossKeywordAndMenuChanges() {
        var filters by mutableStateOf(Filters())
        ui.setContent {
            MaterialTheme {
                HomeContent(HomeUiState(search = SearchState(active = true, filters = filters), ready = true),
                    { if (it is HomeAction.Filter) filters = it.value })
            }
        }
        val remote = ui.onNodeWithText(label(R.string.remote))
        remote.performScrollTo().performClick()
        fun checkRemote(term: String) = ui.runOnIdle {
            assertEquals(Filters(term = term, source = R.string.remote), filters)
            val query = filters.query()
            assertEquals(term.isNotEmpty(), query.has("text_terms"))
            val sources = query.getJSONArray("sources")
            assertEquals(2, sources.length())
            assertEquals(setOf("remote_device", "external"), (0 until sources.length()).map {
                val source = sources.getJSONObject(it)
                assertFalse(source.has("device_id"))
                source.getString("kind")
            }.toSet())
        }
        checkRemote("")
        ui.onNodeWithContentDescription(label(R.string.search)).performClick().performTextInput("needle")
        checkRemote("needle")
        ui.onNodeWithText(label(R.string.clear)).performClick()
        ui.runOnIdle { assertEquals(Filters(term = "needle"), filters) }
        ui.onNodeWithText(label(R.string.source)).performScrollTo().performClick()
        remote.performClick()
        checkRemote("needle")
        remote.assertIsSelected()
    }

    @Test fun longFilterFitsBesideClearInNarrowSearch() {
        val tag = "Long filter ".repeat(8)
        ui.setContent {
            MaterialTheme {
                Column(Modifier.width(320.dp)) {
                    FilterRow(Filters(tag = tag), listOf(tag), {}, 0)
                }
            }
        }
        val chip = ui.onNodeWithText(tag).performScrollTo().assertIsDisplayed()
        val clear = ui.onNodeWithText(label(R.string.clear)).assertIsDisplayed()
        val bounds = chip.getUnclippedBoundsInRoot()
        assertTrue(bounds.left >= 0.dp)
        assertTrue(bounds.right <= clear.getUnclippedBoundsInRoot().left)
        chip.performClick()
        ui.onNodeWithText(label(R.string.all_tags)).assertIsDisplayed()
    }

    @Test fun sourceLabelsMatchTheEngineFilters() {
        val row = Entry("fixture", false, 0, 1, "1", emptyList())
        for (kind in listOf("external", "migration")) {
            val source = row.copy(origin = kind).source
            assertNotEquals(R.string.remote, source)
            val query = Filters(source = source).query().getJSONArray("sources")
            assertEquals(1, query.length())
            assertEquals(kind, query.getJSONObject(0).getString("kind"))
        }
    }

    @Test fun archiveAndFileQueriesAreDistinct() {
        assertFalse(Filters(kind = R.string.file).query().has("extensions"))
        assertTrue(Filters(kind = R.string.archive).query().getJSONArray("extensions").toString().contains("zip"))
    }

    @Test fun contentEmitsActionsWithoutMutatingStateOrOpeningEngine() {
        val state = HomeUiState(ready = true, home = Feed(cursor = null))
        val events = mutableListOf<HomeAction>()
        ui.setContent { MaterialTheme { HomeContent(state, { events.add(it) }) } }
        ui.onNodeWithContentDescription(label(R.string.search)).performClick()
        ui.onNodeWithContentDescription(label(R.string.add)).performClick()
        ui.runOnIdle {
            assertEquals(listOf(HomeAction.Search, HomeAction.Menu(true)), events)
            assertFalse(state.search.active)
            assertFalse(state.overlays.adding)
        }
    }

    @Test fun pendingWordsFromHistoryBlocksNavigationUntilClosed() {
        val row = Entry("text", false, 1, 10, "v1", emptyList())
        var state by mutableStateOf(HomeUiState(ready = true, home = Feed(rows = listOf(row), cursor = null)))
        val tabs = mutableListOf<SectionAction.Tab>()
        ui.setContent {
            MaterialTheme { HomeContent(state, { if (it is SectionAction.Tab) tabs.add(it) }) }
        }
        val devices = ui.onNodeWithContentDescription(label(AppTab.Devices.label))
            .fetchSemanticsNode().boundsInRoot.center
        ui.runOnIdle { state = state.copy(overlays = OverlayState(words = row)) }
        ui.onRoot().performTouchInput { click(devices) }
        ui.runOnIdle {
            assertTrue(tabs.isEmpty())
            state = state.copy(overlays = OverlayState())
        }
        ui.onRoot().performTouchInput { click(devices) }
        ui.runOnIdle { assertEquals(listOf(SectionAction.Tab(AppTab.Devices)), tabs) }
    }

    @Test fun addMenuRoutesEachChoiceAndResumesTrackedSend() {
        var state by mutableStateOf(HomeUiState(ready = true, minimized = true, home = Feed(cursor = null)))
        val events = mutableListOf<HomeAction>()
        ui.setContent {
            MaterialTheme {
                HomeContent(state, { action ->
                    events.add(action)
                    if (action is HomeAction.Menu) {
                        state = state.copy(minimized = false, overlays = OverlayState(adding = action.open))
                    }
                })
            }
        }
        val add = ui.onNodeWithContentDescription(label(R.string.add))
        add.assertWidthIsEqualTo(48.dp)
        for (item in AddAction.entries) {
            add.performClick()
            ui.onNodeWithText(label(item.label)).assertIsDisplayed().performClick()
            add.assertIsDisplayed().assertWidthIsEqualTo(56.dp)
            ui.runOnIdle {
                assertEquals(listOf(HomeAction.Menu(true), HomeAction.Menu(false), HomeAction.Choose(item)), events)
                events.clear()
            }
        }
        add.performClick()
        for (tab in AppTab.entries) {
            ui.onNodeWithContentDescription(label(tab.label)).assertIsDisplayed()
        }
        ui.onNodeWithContentDescription(label(AppTab.Devices.label)).performTouchInput { click() }
        ui.runOnIdle {
            assertEquals(listOf(HomeAction.Menu(true), HomeAction.Menu(false), SectionAction.Tab(AppTab.Devices)), events)
            events.clear()
        }
        ui.runOnIdle { state = state.copy(send = SendUiState(busy = true, tracking = Any())) }
        ui.onNodeWithContentDescription(label(R.string.open_send)).performClick()
        ui.runOnIdle { assertEquals(listOf(HomeAction.ResumeSend), events) }
    }

    @Test fun filePinTogglesInPlaceWithoutDismissingTheContextPreview() {
        val file = Entry("file", false, 1, 12, "v1", emptyList(), file = true)
        val pinned = file.copy(revision = "v2", tags = listOf("pinned"))
        var current by mutableStateOf(file)
        val events = mutableListOf<HomeAction>()
        ui.setContent {
            val row = current
            MaterialTheme {
                HomeOverlays(HomeUiState(ready = true, overlays = OverlayState(held = row),
                    previews = mapOf(PreviewKey(row, true) to PreviewResult(Preview("sample.pdf")))::get)) {
                    if (it !is HomeAction.Observe) events.add(it)
                }
            }
        }
        ui.onNodeWithContentDescription(label(file.pinLabel)).performClick()
        ui.runOnIdle {
            assertEquals(listOf(HomeAction.Tag(file, "pinned", true)), events)
            current = pinned
        }
        ui.onNodeWithContentDescription(label(pinned.pinLabel)).assertIsDisplayed().performClick()
        ui.runOnIdle {
            assertEquals(HomeAction.Tag(pinned, "pinned", false), events.last())
            assertEquals(2, events.size)
        }
    }

    @Test fun dismissCompletedSendKeepsCardObserversAcrossRepeatedRefreshes() {
        val rows = List(50) { Entry("card$it", false, 1, 12, "v1", emptyList()) }
        val peers = listOf(Peer("id", "Desktop", "", true, false, false, "computer"))
        val panel = PanelState(Any(), rows.first(), "", emptySet(), false, mapOf("id" to Receipt(Delivery.Received)))
        var state by mutableStateOf(HomeUiState(ready = true, home = Feed(rows = rows, cursor = null),
            previews = rows.associate { PreviewKey(it, false) to PreviewResult(Preview("Sample ${it.id}")) }::get))
        val events = mutableListOf<HomeAction>()
        ui.setContent { MaterialTheme { HomeContent(state, { events.add(it) }) } }
        ui.runOnIdle { state = state.copy(send = SendUiState(panel, peers = peers)) }
        ui.onNodeWithText("Desktop").assertIsDisplayed()
        ui.runOnIdle { state = state.copy(send = SendUiState()) }
        ui.runOnIdle { events.clear() }
        fun shot() = Shot(ui.onRoot().captureToImage().asAndroidBitmap())
        val visible = shot()
        repeat(3) { round ->
            ui.runOnIdle { state = state.revalidate() }
            ui.runOnIdle {
                assertSame(state.feed, events.filterIsInstance<HomeAction.LoadPage>().last().feed)
                state = state.withFeed(state.feed.copy(loading = true))
            }
            ui.onNodeWithText("Sample card1").assertIsDisplayed()
            PixelGate.compare("delivery-loading-$round", visible, shot(), Law.Continuity)
            ui.runOnIdle { state = state.withFeed(state.feed.loaded(Page(rows.map { it.copy() }, ""), 0)) }
        }
        ui.runOnIdle {
            assertEquals(3, events.filterIsInstance<HomeAction.LoadPage>().size)
            PixelGate.repeated(0, events.count { it is HomeAction.Observe })
        }
    }

    @Test fun pageRequestsAreDrivenByTheVisibleFooterAndStopAtEnd() {
        var state by mutableStateOf(HomeUiState(ready = true))
        val requests = mutableListOf<Feed>()
        ui.setContent {
            MaterialTheme { HomeContent(state, { if (it is HomeAction.LoadPage) requests.add(it.feed) }) }
        }
        ui.runOnIdle {
            assertEquals(listOf(state.feed), requests)
            state = state.withFeed(state.feed.copy(loading = true))
        }
        ui.runOnIdle { state = state.withFeed(state.feed.loaded(Page(emptyList(), ""), 0)) }
        ui.runOnIdle { assertEquals(1, requests.size) }
    }

    @Test fun genericImageFileShowsPreviewAndKeepsFileIdentity() {
        val row = Entry("file", false, 1, 120, "1", emptyList(), file = true)
        val preview = Preview("Photo.JpEg", androidx.core.graphics.createBitmap(32, 32))
        assertTrue(supportsFilePreview(preview.text, "application/octet-stream"))
        assertTrue(supportsFilePreview("photo", "image/heif"))
        assertFalse(supportsFilePreview("Photo.jpg.zip", "application/zip"))
        assertEquals(R.string.file, row.label(preview))
        var variant by mutableStateOf(Layout.Grid)
        ui.setContent { MaterialTheme {
            HistoryCard(HistoryCardState(row, preview, false, variant, false, null), {}, {}, {}, {},
                Modifier.size(180.dp))
        } }
        ui.onNodeWithContentDescription(label(R.string.image_preview)).assertIsDisplayed()
        ui.onNodeWithText(preview.text).assertIsDisplayed()
        ui.runOnIdle { variant = Layout.ListView }
        ui.onNodeWithContentDescription(label(R.string.thumbnail)).assertIsDisplayed()
    }
}
