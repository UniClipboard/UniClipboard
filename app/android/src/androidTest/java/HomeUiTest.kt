package app.uniclipboard.engine

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.ui.Modifier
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

    @Test fun onlyMatchingPreviewChangesInvalidateACard() {
        val row = Entry("one", false, 1, 7, "1", emptyList())
        val key = PreviewKey(row, false)
        val results = mutableStateMapOf<PreviewKey, PreviewResult>()
        var renders = 0
        var subscribed = 0
        var shown by mutableStateOf(true)
        ui.setContent {
            if (shown) {
                val preview = previewFor(results, row, false, { action ->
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

    @Test fun sourceLabelsMatchTheEngineFilters() {
        val row = Entry("fixture", false, 0, 1, "1", emptyList())
        for (kind in listOf("external", "migration")) {
            val source = row.copy(origin = kind).source
            assertNotEquals(R.string.remote, source)
            val query = Filters(source = source).query().getJSONArray("sources")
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
}
