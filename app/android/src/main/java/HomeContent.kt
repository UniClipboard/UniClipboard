package app.uniclipboard.engine

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.ui.graphics.graphicsLayer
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

private data class PageRoute(val tab: AppTab, val page: SettingPage?, val device: String?, val searching: Boolean)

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
    // Animate only the current page. Outgoing pages must release their observers and dialogs immediately.
    val route = PageRoute(section.tab, section.page, section.selectedDevice, search.active)
    var previous by remember { mutableStateOf(route) }
    val direction = remember(route) {
        when {
            route == previous -> 0
            search.active != previous.searching -> if (search.active) 1 else -1
            section.tab != previous.tab -> section.tab.ordinal.compareTo(previous.tab.ordinal)
            section.atRoot -> -1
            else -> 1
        }
    }
    val enter = remember(route) { Animatable(if (direction == 0) 1f else 0f) }
    LaunchedEffect(route) {
        previous = route
        enter.animateTo(1f, motion.defaultSpatialSpec())
    }
    val pageMotion = Modifier.graphicsLayer {
        val remaining = 1f - enter.value
        alpha = 1f - remaining * .92f
        translationX = direction * remaining * 48.dp.toPx()
        scaleX = 1f - remaining * .018f
        scaleY = scaleX
    }
    Surface(modifier.fillMaxSize()) {
        Box(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal))) {
            val home = section.tab == AppTab.Home
            if (!home) {
                val root = if (section.tab == AppTab.Devices) deviceScroll else settingsScroll
                Box(pageMotion) { SectionContent(uiState, root, onAction) }
            } else {
                Column(pageMotion.fillMaxSize().statusBarsPadding().imePadding().excludeWhenCovered(uiState.covered)) {
                    HomeHeader(uiState, selected, onAction) { scroll.requestScrollToItem(0) }
                    when {
                        uiState.failed -> Button({ onAction(HomeAction.Retry) }) { Text(res.getString(R.string.engine_retry)) }
                        !uiState.ready -> Box(Modifier.fillMaxSize(), Alignment.Center) { CircularProgressIndicator() }
                        search.active && search.filters == Filters() ->
                            SearchShortcuts(search.tags) { onAction(HomeAction.Filter(it)) }
                        else -> HistoryCollection(uiState, scroll, onAction)
                    }
                }
            }
            Box(Modifier.fillMaxSize().excludeWhenCovered(uiState.covered && !overlays.adding)) {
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
