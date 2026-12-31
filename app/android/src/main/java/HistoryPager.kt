package app.uniclipboard.engine

import kotlinx.coroutines.*

internal data class Feed(
    val identity: Any = Any(),
    val rows: List<Entry> = emptyList(),
    val cursor: String? = "",
    val count: Int = 0,
    val loading: Boolean = false,
    val refreshing: Boolean = false,
    val failed: Boolean = false,
    val scrollReset: Int = 0,
    val retryRefresh: Boolean = false,
) {
    fun remove(entry: Entry): Feed {
        if (rows.none { it.id == entry.id }) return this
        return copy(rows = rows.filterNot { it.id == entry.id }, count = (count - 1).coerceAtLeast(0))
    }

    fun loaded(page: Page, total: Int): Feed {
        val first = refreshing || cursor == ""
        return copy(
            loading = false, refreshing = false, failed = false, retryRefresh = false,
            rows = if (first) page.rows else mergePage(rows, page.rows),
            cursor = page.next.takeIf { it.isNotBlank() && (first || it != cursor) },
            count = total,
            scrollReset = scrollReset + if (refreshing) 1 else 0,
        )
    }
}

// A request belongs to one feed snapshot. Even changing A -> B -> A must reject
// the reply from the first A. A hidden feed keeps its rows and can resume paging.
internal class HistoryPager(
    private val scope: CoroutineScope,
    private val page: suspend (Filters, String) -> Page,
    private val count: suspend (Filters) -> Int,
    private val state: () -> HomeUiState,
    private val update: (HomeUiState) -> Unit,
) {
    private var job: Job? = null

    fun cancel() {
        job?.cancel()
        val current = state()
        val feed = current.feed
        if (feed.loading) update(current.withFeed(feed.copy(loading = false, refreshing = false)))
    }

    fun load(request: HomeAction.LoadPage) {
        val current = state()
        val feed = request.feed
        if (feed !== current.feed || !current.ready || current.deleting) return
        val refresh = request.refresh || feed.retryRefresh || feed.cursor == null
        if (refresh && (current.selection.ids != null || feed.rows.isEmpty())) return
        if (feed.refreshing || (feed.loading && !refresh)) return
        job?.cancel()
        val pending = feed.copy(loading = true, refreshing = refresh, failed = false)
        update(current.withFeed(pending))
        val filters = current.search.filters
        val cursor = if (refresh) "" else feed.cursor.orEmpty()
        job = scope.launch {
            val next = try {
                if (!refresh && cursor.isEmpty() && filters.term.isNotEmpty()) delay(180)
                val result = page(filters, cursor)
                val total = if (filters != Filters() && cursor.isEmpty()) {
                    if (result.next.isBlank()) result.rows.size else count(filters)
                } else feed.count
                pending.loaded(result, total)
            } catch (error: Exception) {
                ensureActive()
                pending.copy(loading = false, refreshing = false, failed = true, retryRefresh = refresh)
            }
            ensureActive()
            val latest = state()
            if (latest.feed === pending) update(latest.withFeed(next))
        }
    }
}
