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
    val revalidating: Boolean = false,
    val pages: Int = 0,
    val revision: String = "",
) {
    // A host notification invalidates the snapshot, not the visible cards.
    fun stale() = if (rows.isEmpty()) Feed() else copy(
        identity = Any(), revalidating = true, loading = false, refreshing = false,
        failed = false, retryRefresh = false,
    )


    fun remove(entry: Entry): Feed {
        if (rows.none { it.id == entry.id }) return this
        return copy(revision = "", rows = rows.filterNot { it.id == entry.id }, count = (count - 1).coerceAtLeast(0))
    }

    fun loaded(page: Page, total: Int): Feed {
        val first = refreshing || revalidating || cursor == ""
        return copy(
            loading = false, refreshing = false, failed = false, retryRefresh = false, revalidating = false,
            rows = if (first) page.rows else mergePage(rows, page.rows),
            cursor = page.next.takeIf { it.isNotBlank() && (first || it != cursor) },
            count = total,
            pages = if (first) page.depth else pages + 1,
            revision = if (first || page.revision == revision) page.revision else "",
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

    // Rebuild at most the loaded window. Never append a tail from a previous snapshot.
    private suspend fun window(filters: Filters, first: Page, depth: Int): Page {
        if (depth <= 1 || first.next.isBlank()) return first
        val rows = first.rows.associateByTo(linkedMapOf()) { it.id }
        val visited = mutableSetOf<String>()
        var next = first.next
        for (index in 1 until depth) {
            if (next.isBlank() || !visited.add(next)) break
            val part = page(filters, next)
            check(part.revision == first.revision)
            for (row in part.rows) rows.putIfAbsent(row.id, row)
            next = part.next
        }
        return Page(rows.values.toList(), next.takeUnless { it in visited }.orEmpty(), first.revision, visited.size + 1)
    }

    fun load(request: HomeAction.LoadPage) {
        val current = state()
        val feed = request.feed
        if (feed !== current.feed || !current.ready || current.deleting) return
        val refresh = request.refresh || feed.retryRefresh || (!feed.revalidating && feed.cursor == null)
        if (refresh && (current.selection.ids != null || feed.rows.isEmpty())) return
        if (feed.refreshing || (feed.loading && !refresh)) return
        job?.cancel()
        val pending = feed.copy(loading = true, refreshing = refresh, failed = false)
        update(current.withFeed(pending))
        val filters = current.search.filters
        val cursor = if (refresh || feed.revalidating) "" else feed.cursor.orEmpty()
        job = scope.launch {
            val next = try {
                if (!refresh && cursor.isEmpty() && filters.term.isNotEmpty()) delay(180)
                val first = page(filters, cursor)
                val silent = !refresh && feed.revalidating
                val result = when {
                    !silent -> first
                    filters == Filters() && first.revision.isNotBlank() && first.revision == feed.revision ->
                        Page(feed.rows, feed.cursor.orEmpty(), feed.revision, feed.pages)
                    else -> window(filters, first, feed.pages)
                }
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
