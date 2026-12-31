package app.uniclipboard.engine

import androidx.compose.animation.core.spring
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.material3.*
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

// Original GridCell spring: mass .8, stiffness 200, damping 20. Compose assumes unit mass.
private val cardPlacement = spring<IntOffset>(dampingRatio = .79057f, stiffness = 250f)

@Composable
internal fun HistoryCollection(state: HomeUiState, scroll: LazyGridState, onAction: (HomeAction) -> Unit) {
    val res = LocalResources.current
    val feed = state.feed
    val rows = feed.rows
    val layout = state.layout
    val grid = layout == Layout.Grid
    val search = state.search.active
    val selected = state.selection.ids
    val previews = state.previews
    val copied = state.copied
    val filters = state.search.filters
    val change: (Filters) -> Unit = { onAction(HomeAction.Filter(it)) }
    val collapse: (Boolean) -> Unit = { onAction(HomeAction.Minimize(it)) }
    if (search && selected == null) FilterRow(filters, state.search.tags, change,
        feed.count.takeUnless { feed.rows.isEmpty() && feed.cursor == "" && !feed.failed })
    // The footer may be several screens away after closing a sheet.
    if (feed.revalidating && !feed.loading && !feed.failed && !state.deleting) {
        LaunchedEffect(feed) { onAction(HomeAction.LoadPage(feed)) }
    }
    val bottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    var lastReset by remember(scroll) { mutableIntStateOf(feed.scrollReset) }
    LaunchedEffect(feed.scrollReset) {
        if (feed.scrollReset > lastReset) scroll.requestScrollToItem(0)
        lastReset = feed.scrollReset
    }
    // The footer must remain mounted to request the first page. Start motion only
    // when that page is ready, never for pagination or silent revalidation.
    val gridMotion = if (search && (rows.isNotEmpty() || feed.cursor == null)) {
        key(filters) { Modifier.searchReveal() }
    } else Modifier
    PullToRefreshBox(modifier = gridMotion, isRefreshing = feed.refreshing, onRefresh = { onAction(HomeAction.LoadPage(feed, true)) }) {
        LazyVerticalGrid(if (grid) GridCells.Adaptive(136.dp * LocalDensity.current.fontScale.coerceIn(1f, 1.4f)) else GridCells.Fixed(1), state = scroll,
            modifier = Modifier.fillMaxSize().barOnScroll(scroll, collapse), verticalArrangement = Arrangement.spacedBy(if (grid) 12.dp else 2.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp,
                top = if (search) 7.dp else if (grid) 14.dp else 6.dp, bottom = bottom + if (search && selected == null) 16.dp else 96.dp)) {
            if (!grid && rows.isNotEmpty()) item {
                val date = Instant.ofEpochMilli(rows.first().time).atZone(ZoneId.systemDefault()).toLocalDate()
                Text(if (date == LocalDate.now()) res.getString(R.string.today) else res.getString(R.string.day, date.monthValue, date.dayOfMonth),
                    Modifier.padding(horizontal = 4.dp, vertical = 8.dp), style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.primary)
            }
            items(rows, key = { it.id }) { entry ->
                HistoryItem(entry, layout, entry == rows.first(), copied == entry.id,
                    selected?.contains(entry.id), previews, onAction,
                    if (grid && !search) Modifier.animateItem(
                        fadeInSpec = null, placementSpec = cardPlacement, fadeOutSpec = null
                    ) else Modifier)
            }
            item(span = { GridItemSpan(maxLineSpan) }) {
                when {
                    feed.loading || state.deleting -> Unit
                    feed.failed -> TextButton({ onAction(HomeAction.LoadPage(feed)) }) { Text(res.getString(R.string.reload)) }
                    feed.cursor != null && !feed.revalidating -> LaunchedEffect(feed) { onAction(HomeAction.LoadPage(feed)) }
                    rows.isEmpty() -> EmptyState(filters, change) { onAction(HomeAction.Populate) }
                }
            }
        }
    }
}

// Keep changes to navigation, paging and other rows outside this restart scope.
@Composable
private fun HistoryItem(
    entry: Entry, layout: Layout, latest: Boolean, copied: Boolean, selected: Boolean?,
    previews: Map<PreviewKey, PreviewResult>, onAction: (HomeAction) -> Unit, modifier: Modifier,
) {
    val preview = previewFor(previews, entry, false, onAction, if (entry.image || entry.file) layout else null)
    HistoryCard(HistoryCardState(entry, preview, latest, layout, copied, selected),
        { onAction(HomeAction.Delete(listOf(entry))) }, { onAction(HomeAction.Open(entry)) },
        { onAction(HomeAction.Copy(entry)) }, { onAction(HomeAction.Hold(entry)) }, modifier)
}
