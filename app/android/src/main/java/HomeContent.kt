package app.uniclipboard.engine

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.rememberScrollState
import androidx.compose.ui.unit.dp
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

@Composable
internal fun HomeContent(uiState: HomeUiState, onAction: (HomeAction) -> Unit, modifier: Modifier = Modifier) {
    val search = uiState.search
    val homeScroll = rememberLazyGridState()
    val searchScroll = key(search.filters) { rememberLazyGridState() }
    val scroll = if (search.active) searchScroll else homeScroll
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
    Surface(modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal))) {
            if (section.tab != AppTab.Home) {
                val root = if (section.tab == AppTab.Devices) deviceScroll else settingsScroll
                SectionContent(uiState, root, onAction)
                if (section.atRoot) NavigationPill(section.tab, false, 64.dp,
                    { onAction(SectionAction.Tab(it)) },
                    Modifier.align(Alignment.BottomStart).navigationBarsPadding().padding(16.dp))
                return@Box
            }
            Column(Modifier.fillMaxSize().statusBarsPadding().imePadding().excludeWhenCovered(uiState.covered)) {
                HomeHeader(uiState, selected, onAction) { scroll.requestScrollToItem(0) }
                when {
                    uiState.failed -> Button({ onAction(HomeAction.Retry) }) { Text(res.getString(R.string.engine_retry)) }
                    !uiState.ready -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
                    search.active && search.filters == Filters() ->
                        SearchShortcuts(search.tags) { onAction(HomeAction.Filter(it)) }
                    else -> HistoryCollection(uiState, scroll, onAction)
                }
            }
            Box(Modifier.fillMaxSize().excludeWhenCovered(uiState.covered && !overlays.adding)) {
                if (selected != null) SelectionBar(selected, { onAction(HomeAction.Copy(it)) },
                    { onAction(HomeAction.Delete(selected)) }, { onAction(HomeAction.Share(selected)) })
                else if (!search.active) NavigationBar(uiState.minimized, overlays.adding,
                    { onAction(HomeAction.Menu(it)) }, { onAction(HomeAction.Minimize(false)) },
                    { onAction(SectionAction.Tab(it)) }, { onAction(HomeAction.Choose(it)) },
                    uiState.send, { onAction(HomeAction.ResumeSend) })
            }
            HomeOverlays(uiState, onAction)
        }
    }
}

@Composable
internal fun observePreview(
    previews: Map<PreviewKey, PreviewResult>, row: Entry, full: Boolean, onAction: (HomeAction) -> Unit, thumbnail: Layout? = null,
): PreviewResult? {
    val key = remember(row, full, thumbnail) { PreviewKey(row, full, thumbnail) }
    DisposableEffect(key) {
        onAction(HomeAction.Observe(key, true))
        onDispose { onAction(HomeAction.Observe(key, false)) }
    }
    // A write to the snapshot map should only invalidate the card whose result changed.
    return remember(key, previews) {
        derivedStateOf(structuralEqualityPolicy()) { previews[key] }
    }.value
}

@Composable
internal fun previewFor(
    previews: Map<PreviewKey, PreviewResult>, row: Entry, full: Boolean, onAction: (HomeAction) -> Unit, thumbnail: Layout? = null,
): Preview {
    val result = observePreview(previews, row, full, onAction, thumbnail) ?: return Preview()
    return result.value ?: Preview(LocalResources.current.getString(
        if (full) R.string.details_failed else R.string.preview_failed))
}
