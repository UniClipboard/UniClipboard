package app.uniclipboard.engine

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.semantics.clearAndSetSemantics

internal fun Modifier.excludeWhenCovered(covered: Boolean): Modifier =
    if (!covered) this else clearAndSetSemantics {}
        .focusProperties { onEnter = { cancelFocusChange() } }.focusGroup()

private val LocalPageActive = compositionLocalOf { true }

private data class PageRoute(val tab: AppTab, val page: SettingPage?, val device: String?, val searching: Boolean)

private val HomeUiState.route get() = PageRoute(section.tab, section.page, section.selectedDevice, search.active)

@Composable
internal fun HomeContent(uiState: HomeUiState, onAction: (HomeAction) -> Unit, modifier: Modifier = Modifier) {
    val search = uiState.search
    val homeScroll = rememberLazyGridState()
    val searchScroll = key(search.filters) { rememberLazyGridState() }
    val selected = remember(uiState.selection, uiState.feed.rows) { uiState.selection.selected(uiState.feed.rows) }
    val overlays = uiState.overlays
    val res = LocalResources.current
    val deviceScroll = rememberScrollState()
    val settingsScroll = rememberScrollState()
    val section = uiState.section
    BackHandler(section.tab != AppTab.Home) { onAction(SectionAction.Back) }
    BackHandler(search.active) { onAction(HomeAction.ExitSearch) }
    BackHandler(selected != null) { onAction(HomeAction.Select(null)) }
    BackHandler(overlays.adding) { onAction(HomeAction.Menu(false)) }
    BackHandler(overlays.held != null) { onAction(HomeAction.Hold(null)) }

    if (!uiState.covered && section.pairing == null && section.page != SettingPage.External) {
        UpdateDialog(section.updates, onAction)
    }
    val offset = sharedAxisOffset()
    val beneathDetail = Modifier.behindPage(overlays.detail != null, offset)
    Surface(modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal))) {
            val home = section.tab == AppTab.Home
            // Start the fade with the destination body, not its temporary empty loading state.
            var displayed by remember { mutableStateOf(section) }
            val waiting = section.atRoot && section.loading && section.data == null && !uiState.failed &&
                displayed.atRoot && displayed.tab != section.tab
            if (!waiting) SideEffect { displayed = section }
            val target = if (waiting) uiState.copy(section = displayed) else uiState
            AnimatedContent(target, modifier = beneathDetail, contentKey = { it.route }, transitionSpec = {
                when {
                    initialState.section.tab != targetState.section.tab -> pageMotion(0)
                    targetState.section.atRoot && !targetState.search.active -> pageMotion(-offset)
                    else -> pageMotion(offset)
                }
            }, label = "Page navigation") { page ->
                val active = page.route == uiState.route
                val dispatch: (HomeAction) -> Unit = if (active) onAction else ({ _ -> })
                val layer = Modifier.excludeWhenCovered(!active)
                if (page.section.tab != AppTab.Home) {
                    val root = if (page.section.tab == AppTab.Devices) deviceScroll else settingsScroll
                    val state = if (active) page else page.copy(section = page.section.copy(pairing = null, reports = null))
                    Box(layer) { SectionContent(state, root, dispatch) }
                } else CompositionLocalProvider(LocalPageActive provides active) {
                    val scroll = if (page.search.active) searchScroll else homeScroll
                    Column(layer.fillMaxSize().statusBarsPadding().imePadding().excludeWhenCovered(page.covered)) {
                        HomeHeader(page, selected, dispatch) { scroll.requestScrollToItem(0) }
                        when {
                            page.failed -> Button({ dispatch(HomeAction.Retry) }) { Text(res.getString(R.string.engine_retry)) }
                            !page.ready -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
                            page.search.active && page.search.filters == Filters() ->
                                SearchShortcuts(page.search.tags) { dispatch(HomeAction.Filter(it)) }
                            else -> HistoryCollection(page, scroll, dispatch)
                        }
                    }
                }
            }
            if (waiting) LinearProgressIndicator(Modifier.statusBarsPadding().fillMaxWidth())
            Box(beneathDetail.fillMaxSize().excludeWhenCovered(uiState.covered && !overlays.adding)) {
                if (home && selected != null) SelectionBar(selected, { onAction(HomeAction.Copy(it)) },
                    { onAction(HomeAction.Delete(selected)) }, { onAction(HomeAction.Share(selected)) })
                // Keep the indicator in composition across all three root tabs.
                else if (section.atRoot && (!home || !search.active)) NavigationBar(
                    section.tab, home && uiState.minimized, home && overlays.adding,
                    { onAction(HomeAction.Menu(it)) }, { onAction(HomeAction.Minimize(false)) },
                    { onAction(SectionAction.Tab(it)) }, { onAction(HomeAction.Choose(it)) },
                    uiState.send, { onAction(HomeAction.ResumeSend) })
            }
            if (home) HomeOverlays(uiState, onAction)
        }
    }
}

@Composable
internal fun observePreview(
    previews: PreviewLookup, row: Entry, full: Boolean, onAction: (HomeAction) -> Unit, thumbnail: Layout? = null,
): PreviewResult? {
    val key = remember(row, full, thumbnail) { PreviewKey(row, full, thumbnail) }
    // Freeze the displayed result before disposal releases the last live subscription.
    if (!LocalPageActive.current) return remember(key) { previews(key) }
    DisposableEffect(key) {
        onAction(HomeAction.Observe(key, true))
        onDispose { onAction(HomeAction.Observe(key, false)) }
    }
    // A write to the snapshot map should only invalidate the card whose result changed.
    return remember(key, previews) {
        derivedStateOf(structuralEqualityPolicy()) { previews(key) }
    }.value
}

@Composable
internal fun previewFor(
    previews: PreviewLookup, row: Entry, full: Boolean, onAction: (HomeAction) -> Unit, thumbnail: Layout? = null,
): Preview {
    val result = observePreview(previews, row, full, onAction, thumbnail) ?: return Preview()
    return result.value ?: Preview(LocalResources.current.getString(
        if (full) R.string.details_failed else R.string.preview_failed))
}
