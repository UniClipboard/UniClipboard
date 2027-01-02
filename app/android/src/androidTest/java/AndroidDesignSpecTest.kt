package app.uniclipboard.engine

import android.graphics.Bitmap
import android.graphics.Rect
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.unit.dp
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Rule
import org.junit.Test
import kotlin.math.roundToInt

class AndroidDesignSpecTest {
    @get:Rule val ui = createComposeRule()
    private val context get() = InstrumentationRegistry.getInstrumentation().targetContext
    private fun label(id: Int) = context.getString(id)
    private val laptop = DeviceRow("peer", 1, "Laptop", "fixture", true, false, "computer", "test",
        listOf(DevicePath("link", 1, "fixture", true, "connected", true)))
    private val host = HostSync(false, true, false, false, false, false, true, true, false,
        ClipboardAccessMethod.OVERLAY_POLLING, "unauthorized", "ready", null, false, false, false, false, false)
    private val snapshot = SectionData("rev", "Phone", "self", "active", listOf(laptop), emptyList(),
        setOf(SyncOption.Enabled), false, RoutePolicy(), true, 30, 0, emptyList(), 1024, 0,
        usage = StorageUsage(100, 10, 20, 70), signedIn = false, telemetry = TelemetryChoice(false, false),
        hostSync = host)
    private val empty = HomeUiState(ready = true, home = Feed(cursor = null))
    private fun scene(tab: AppTab, page: SettingPage? = null) = empty.copy(section = SectionState(
        tab, page, data = snapshot,
        smoothness = if (page == SettingPage.Developer) SmoothnessMonitor().apply {
            frame(1, 60f, R.string.clipboard)
            frame(33_333_334, 60f, R.string.clipboard)
        }.snapshot() else SmoothnessSnapshot(),
        external = ExternalPanel(ExternalConfig(false, "localhost", "0", false, false))))

    private fun image() = ui.onRoot().captureToImage().asAndroidBitmap()
    private fun shot(): Shot {
        val anchors = ui.onAllNodes(hasClickAction() or isToggleable() or hasScrollAction() or isSelectable())
            .fetchSemanticsNodes().map { node ->
                val bounds = node.boundsInRoot
                val toggle = node.config.getOrNull(SemanticsProperties.ToggleableState)
                Anchor(node.id, Rect(bounds.left.roundToInt(), bounds.top.roundToInt(),
                    bounds.right.roundToInt(), bounds.bottom.roundToInt()),
                    toggle?.let { it == ToggleableState.On }, !node.config.contains(SemanticsProperties.Disabled))
            }
        PixelGate.requireRule(Law.Continuity, anchors.isNotEmpty(), "missing controls")
        return Shot(image(), anchors)
    }

    private fun render(dark: Boolean = false, content: @Composable () -> Unit) {
        ui.setContent { MaterialTheme(colorScheme = if (dark) darkColorScheme() else lightColorScheme()) { content() } }
        ui.waitForIdle()
    }

    @Test fun everyRouteInLight() = exerciseRoutes(false)
    @Test fun everyRouteInDark() = exerciseRoutes(true)

    private fun exerciseRoutes(dark: Boolean) {
        var state by mutableStateOf(empty, neverEqualPolicy())
        render(dark) { HomeContent(state, {}) }
        val routes = AppTab.entries.map { scene(it) } + SettingPage.entries.map { scene(AppTab.Settings, it) } +
            scene(AppTab.Devices).copy(section = SectionState(AppTab.Devices, selectedDevice = laptop.id, data = snapshot))
        for (route in routes) {
            val section = route.section
            val name = section.page?.let { "Settings-" + it.name } ?: if (section.atRoot) section.tab.name else "DeviceDetail"
            ui.runOnIdle { state = route }
            if (section.page != null) {
                ui.onNode(hasText(label(section.page.title)) and SemanticsMatcher.keyIsDefined(SemanticsProperties.Heading)).assertIsDisplayed()
                ui.onAllNodes(hasScrollAction()).assertCountEquals(1)
            } else if (section.atRoot) {
                ui.onNodeWithContentDescription(label(section.tab.label)).assertIsSelected()
            }
            val before = shot()
            // A new server revision can contain exactly the same visible data.
            repeat(2) { i ->
                ui.mainClock.autoAdvance = false
                try {
                    ui.runOnIdle { state = route.copy(section = section.copy(data = snapshot.copy(revision = "r$i"))) }
                    repeat(3) { frame ->
                        ui.mainClock.advanceTimeByFrame()
                        PixelGate.compare("$name-$dark-$i-$frame", before, shot(), Law.Refresh)
                    }
                } finally { ui.mainClock.autoAdvance = true }
                PixelGate.compare("$name-$dark-$i", before, shot(), Law.Refresh)
            }
            ui.runOnIdle { state = route }
            PixelGate.compare("$name-$dark-repeat", before, shot(), Law.Idempotency)
            InstrumentationRegistry.getInstrumentation().sendStatus(2, android.os.Bundle().apply {
                putString("gate_route", "$name/$dark")
            })
        }
    }

    @Test fun onlyTheChangedSwitchMayPaint() {
        var data by mutableStateOf(snapshot)
        render { HomeContent(empty.copy(section = SectionState(AppTab.Settings, data = data)), {}) }
        val target = ui.onNodeWithText(label(R.string.sec_apply))
        target.assertIsOn()
        val box = target.fetchSemanticsNode().boundsInRoot
        val allowed = Rect(box.left.toInt(), box.top.toInt(), box.right.roundToInt(), box.bottom.roundToInt())
        val initial = Shot(image())
        ui.mainClock.autoAdvance = false
        try {
            ui.runOnIdle { data = snapshot.copy(hostSync = host.copy(applyReceived = false)) }
            repeat(24) { i ->
                ui.mainClock.advanceTimeByFrame()
                PixelGate.compare("local-$i", initial, Shot(image()), Law.Locality, allowed)
            }
            target.assertIsOff()
            PixelGate.requireRule(Law.Authenticity, !initial.image.sameAs(image()), "switch never updated")
        } finally { ui.mainClock.autoAdvance = true }
    }

    @Test fun gridKeepsLoadedCardsUntilFade() {
        val rows = List(12) { Entry("item$it", false, 1, 20, "v1", emptyList()) }
        var section by mutableStateOf(SectionState())
        lateinit var store: PreviewStore
        render {
            val scope = rememberCoroutineScope()
            store = remember { PreviewStore(scope) { Preview("Sample ${it.row.id}") }.apply { start() } }
            // Use the same compositing path before and during navigation. Direct rendering
            // rounds antialiased text differently when the transition adds a layer.
            HomeContent(empty.copy(home = Feed(rows = rows, cursor = null), section = section, previews = store::lookup),
                { action ->
                    when (action) {
                        is HomeAction.Observe -> store.observe(action)
                        is SectionAction.Tab -> section = section.navigate(action.tab).copy(loading = true)
                        else -> Unit
                    }
                }, Modifier.graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen })
        }
        ui.onNodeWithText("Sample item0").assertIsDisplayed()
        fun grid(frame: Bitmap) = Shot(Bitmap.createBitmap(frame, 0, frame.height / 5, frame.width, frame.height / 2))
        val initial = grid(image())
        ui.mainClock.autoAdvance = false
        try {
            ui.onNodeWithContentDescription(label(AppTab.Devices.label))
                .performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
            repeat(8) {
                ui.mainClock.advanceTimeByFrame()
                PixelGate.compare("grid-exit-$it", initial, grid(image()), Law.Continuity)
            }
            ui.runOnIdle {
                check(store.results.isEmpty())
                section = section.copy(data = snapshot, loading = false)
            }
            ui.mainClock.advanceTimeBy(480)
            ui.onNodeWithContentDescription(label(AppTab.Devices.label)).assertIsSelected()
            ui.onNodeWithText("Sample item0").assertDoesNotExist()
        } finally { ui.mainClock.autoAdvance = true }
    }

    @Test fun rootFadeKeepsContentDuringLoad() {
        var state by mutableStateOf(scene(AppTab.Devices))
        render { HomeContent(state, { if (it is SectionAction.Tab)
            state = state.copy(section = state.section.navigate(it.tab).copy(loading = true))
        }) }
        val settings = ui.onNodeWithContentDescription(label(AppTab.Settings.label))
        ui.mainClock.autoAdvance = false
        try {
            settings.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
            repeat(15) {
                ui.mainClock.advanceTimeBy(32)
                val frame = image()
                PixelGate.requireContent(Bitmap.createBitmap(frame, 0, frame.height / 4, frame.width, frame.height / 4))
            }
            ui.runOnIdle { state = scene(AppTab.Settings) }
            ui.mainClock.advanceTimeBy(480)
            settings.assertIsSelected()
            ui.onNodeWithText(label(R.string.sec_account)).assertIsDisplayed()
        } finally { ui.mainClock.autoAdvance = true }
    }

    @Test fun navigationTravelsBetweenEveryOrderedPair() {
        var tab by mutableStateOf(AppTab.Home)
        val ink = Color(0xff03c596)
        ui.setContent {
            MaterialTheme(colorScheme = lightColorScheme(secondaryContainer = ink)) {
                HomeContent(scene(tab), { if (it is SectionAction.Tab) tab = it.tab })
            }
        }
        ui.waitForIdle()
        fun node(t: AppTab) = ui.onNodeWithContentDescription(label(t.label))
        val identities = AppTab.entries.map { node(it).fetchSemanticsNode().id }
        val bounds = AppTab.entries.map { node(it).fetchSemanticsNode().boundsInRoot }
        val left = bounds.minOf { it.left }.roundToInt()
        val right = bounds.maxOf { it.right }.roundToInt()
        val y = (bounds.first().top + bounds.first().height * .16f).roundToInt()
        fun position(frame: Bitmap): Float {
            val row = IntArray(right - left)
            frame.getPixels(row, 0, row.size, left, y, row.size, 1)
            val from = row.indexOf(ink.toArgb())
            val to = row.lastIndexOf(ink.toArgb())
            PixelGate.requireRule(Law.Continuity, from >= 0 && to - from > 8, "lost selection pill")
            return (from + to) / 2f
        }
        for (src in AppTab.entries) for (dst in AppTab.entries) {
            if (src == dst) continue
            ui.runOnIdle { tab = src }
            ui.waitForIdle()
            val initial = position(image())
            val track = mutableListOf(0L to initial)
            ui.mainClock.autoAdvance = false
            try {
                val start = ui.mainClock.currentTime
                node(dst).performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
                var previous: Bitmap? = null
                var changes = 0
                repeat(15) {
                    ui.mainClock.advanceTimeBy(32)
                    val frame = image()
                    track.add(ui.mainClock.currentTime - start to position(frame))
                    val body = Bitmap.createBitmap(frame, 0, 0, frame.width, frame.height / 3)
                    if (previous != null && !body.sameAs(previous)) changes++
                    previous = body
                }
                node(dst).assertIsSelected()
                PixelGate.requireRule(Law.Identity, identities == AppTab.entries.map { node(it).fetchSemanticsNode().id },
                    "navigation recreated")
                val end = node(dst).fetchSemanticsNode().boundsInRoot.center.x - left
                PixelGate.travel(track, initial, end)
                PixelGate.requireRule(Law.Motion, changes >= 3, "page hard cut")
            } catch (e: AssertionError) {
                throw AssertionError("$src -> $dst $track", e)
            } finally { ui.mainClock.autoAdvance = true }
        }
    }

    @Test fun fileThumbnailSurvivesRevisionAndPlacement() {
        val bitmap = Bitmap.createBitmap(60, 60, Bitmap.Config.ARGB_8888).apply { eraseColor(0xff00c29d.toInt()) }
        val file = Entry("item", false, 1, 12, "v1", emptyList(), file = true)
        var row by mutableStateOf(file)
        var layout by mutableStateOf(Layout.Grid)
        render {
            Box(Modifier.size(220.dp)) {
                HistoryCard(HistoryCardState(row, Preview("fixture.png", bitmap), false, layout, false, null),
                    {}, {}, {}, {}, Modifier.size(210.dp))
            }
        }
        for (mode in listOf(Layout.Grid, Layout.ListView)) {
            ui.runOnIdle { layout = mode }
            val icon = ui.onNodeWithContentDescription(label(if (mode == Layout.Grid) R.string.image_preview else R.string.thumbnail), useUnmergedTree = true)
            icon.assertIsDisplayed()
            val original = icon.captureToImage().asAndroidBitmap()
            PixelGate.requireRule(Law.Authenticity,
                original.getPixel(original.width / 2, original.height / 2) == bitmap.getPixel(0, 0), "placeholder")
            val id = icon.fetchSemanticsNode().id
            ui.runOnIdle { row = row.copy(revision = "rev-$mode") }
            PixelGate.requireRule(Law.Identity, icon.fetchSemanticsNode().id == id, "thumbnail recreated")
            PixelGate.compare("file-$mode", Shot(original), Shot(icon.captureToImage().asAndroidBitmap()), Law.Continuity)
        }
    }

    @Test fun detailStaysVisibleUntilWordsAreReady() {
        val row = Entry("text", false, 1, 10, "v1", emptyList())
        var overlay by mutableStateOf(OverlayState(detail = row))
        var previews by mutableStateOf(emptyMap<PreviewKey, PreviewResult>())
        render {
            Surface(Modifier.fillMaxSize()) {
                HomeOverlays(empty.copy(overlays = overlay, previews = previews::get)) { action ->
                    when (action) {
                        is HomeAction.Request -> if (action.action == ItemAction.Words)
                            overlay = overlay.copy(pending = PendingAction(action.row, action.action))
                        is HomeAction.AfterDismiss -> {
                            check(action.focused && overlay.pending === action.request)
                            overlay = overlay.copy(pending = null, words = action.request.row)
                        }
                        HomeAction.CloseWords -> overlay = overlay.copy(words = null)
                        else -> Unit
                    }
                }
            }
        }
        fun actions(frame: Bitmap) = Shot(Bitmap.createBitmap(frame, 0, frame.height * 3 / 4, frame.width, frame.height / 4))
        val detail = actions(image())
        val pick = ui.onNodeWithContentDescription(label(R.string.pick_text))
        ui.mainClock.autoAdvance = false
        try {
            pick.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
            repeat(15) {
                ui.mainClock.advanceTimeBy(32)
                PixelGate.compare("detail-words-$it", detail, actions(image()), Law.Continuity)
            }
            ui.runOnIdle {
                check(overlay.words == row)
                previews = mapOf(PreviewKey(row, true) to PreviewResult(Preview("Alpha Beta")))
            }
            fun awaitWords() {
                ui.waitUntil(5000) {
                    ui.mainClock.advanceTimeByFrame()
                    ui.onAllNodesWithText("Alpha").fetchSemanticsNodes().isNotEmpty()
                }
            }
            awaitWords()
            var previous = actions(image()).image
            var changes = 0
            repeat(12) {
                ui.mainClock.advanceTimeBy(32)
                val current = actions(image()).image
                if (!previous.sameAs(current)) changes++
                previous = current
            }
            PixelGate.requireRule(Law.Motion, changes >= 3, "word picker hard cut")
            ui.onNodeWithText("Alpha").assertIsDisplayed()
            val back = ui.onNodeWithContentDescription(label(R.string.back))
            back.performClick()
            ui.mainClock.advanceTimeBy(64)
            // Reopen from the populated detail while the previous picker is still fading out.
            pick.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
            awaitWords()
            ui.mainClock.advanceTimeBy(480)
            ui.onNodeWithText("Alpha").assertIsDisplayed()
            back.performClick()
            ui.mainClock.advanceTimeBy(480)
            pick.assertIsDisplayed()
            ui.onNodeWithText("Alpha").assertDoesNotExist()
        } finally { ui.mainClock.autoAdvance = true }
    }

    @Test fun pinKeepsTheScrimAndPreview() {
        val file = Entry("file", false, 1, 12, "v1", emptyList(), file = true)
        var current by mutableStateOf(file)
        render {
            val row = current
            Surface(Modifier.fillMaxSize()) {
                HomeOverlays(empty.copy(overlays = OverlayState(held = row),
                    previews = mapOf(PreviewKey(row, true) to PreviewResult(Preview("sample.pdf")))::get)) {
                    if (it is HomeAction.Tag) current = file.copy(revision = "v2", tags = listOf("pinned"))
                }
            }
        }
        fun pin() = ui.onNodeWithContentDescription(label(current.pinLabel))
        val id = pin().fetchSemanticsNode().id
        val screen = image()
        // The button and the bottom action label change. The preview and scrim between them cannot.
        fun center(b: Bitmap) = Shot(Bitmap.createBitmap(b, 0, b.height / 4, b.width, b.height / 2))
        val before = center(screen)
        ui.mainClock.autoAdvance = false
        try {
            pin().performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.OnClick)
            repeat(24) {
                ui.mainClock.advanceTimeByFrame()
                PixelGate.compare("pin-$it", before, center(image()), Law.Locality)
                PixelGate.requireRule(Law.Identity, id == pin().fetchSemanticsNode().id, "pin recreated")
            }
            check(current.pinned)
        } finally { ui.mainClock.autoAdvance = true }
    }

    @Test fun pressIsClippedToThePill() {
        render { NavigationPill(AppTab.Home, false, 64.dp, {}, Modifier.fillMaxWidth()) }
        val tab = ui.onNodeWithContentDescription(label(AppTab.Devices.label))
        val before = tab.captureToImage().asAndroidBitmap()
        tab.performTouchInput { down(center) }
        try {
            // Platform ripple uses real time. Observe its held state after expansion.
            ui.waitUntil(3000) { !before.sameAs(tab.captureToImage().asAndroidBitmap()) }
            android.os.SystemClock.sleep(300)
            val held = tab.captureToImage().asAndroidBitmap()
            val radius = minOf(before.width, before.height) / 2
            check(!held.sameAs(before))
            for (x in 0 until radius / 5) for (y in 0 until radius / 5) {
                for (i in listOf(x, before.width - 1 - x)) for (j in listOf(y, before.height - 1 - y)) {
                    PixelGate.requireRule(Law.Locality, before.getPixel(i, j) == held.getPixel(i, j), "square ripple")
                }
            }
        } finally { tab.performTouchInput { cancel() } }
    }

    @Test fun searchAndFilterHaveIntermediateFrames() {
        var state by mutableStateOf(empty)
        render { HomeContent(state, {}) }
        fun transition(next: HomeUiState) {
            ui.mainClock.autoAdvance = false
            try {
                ui.runOnIdle { state = next }
                var last: Bitmap? = null
                var changes = 0
                repeat(12) {
                    ui.mainClock.advanceTimeByFrame()
                    val root = image()
                    // Include the header and filter row. A cursor blink alone cannot supply three changes.
                    val body = Bitmap.createBitmap(root, 0, 0, root.width, root.height / 3)
                    if (last != null && !body.sameAs(last)) changes++
                    last = body
                }
                PixelGate.requireRule(Law.Motion, changes >= 3, "search hard cut ($changes)")
            } finally { ui.mainClock.autoAdvance = true }
            ui.waitForIdle()
        }
        val search = empty.changeSearch(SearchState(active = true))
        transition(search)
        transition(search.changeSearch(search.search.change(Filters(kind = R.string.image))))
        ui.onNodeWithText(label(R.string.image)).assertIsSelected()
        transition(search)
        transition(empty)
    }
}
