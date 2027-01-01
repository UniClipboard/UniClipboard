package app.uniclipboard.engine

internal data class HomeUiState(
    val layout: Layout = Layout.Grid,
    val home: Feed = Feed(),
    val search: SearchState = SearchState(),
    val selection: SelectionState = SelectionState(),
    val overlays: OverlayState = OverlayState(),
    val section: SectionState = SectionState(),
    val send: SendUiState = SendUiState(),
    val previews: Map<PreviewKey, PreviewResult> = emptyMap(),
    val copied: String? = null,
    val minimized: Boolean = false,
    val ready: Boolean = false,
    val failed: Boolean = false,
    val deleting: Boolean = false,
) {
    val feed get() = if (search.active) search.results else home
    val covered get() = send.panel != null || overlays.visible

    fun withFeed(next: Feed) = if (search.active) copy(search = search.copy(results = next))
        else copy(home = next)

    fun changeSearch(next: SearchState) = if (next == search) this else copy(
        search = next, selection = SelectionState(), copied = null, minimized = false,
        overlays = overlays.copy(pending = null)
    )

    fun revalidate() = copy(home = home.stale(), search = search.copy(results = search.results.stale()))

    fun invalidate() = copy(home = Feed(), search = search.copy(results = Feed()),
        selection = SelectionState(), copied = null, overlays = overlays.copy(pending = null))
}

internal data class OverlayState(
    val adding: Boolean = false,
    val held: Entry? = null,
    val detail: Entry? = null,
    val words: Entry? = null,
    val editor: Entry? = null,
    val saving: Boolean = false,
    val tagError: Boolean = false,
    val pending: PendingAction? = null,
) {
    val visible get() = adding || held != null || detail != null || words != null || editor != null
}

// Identity distinguishes two consecutive requests for the same item.
internal class PendingAction(val row: Entry, val action: ItemAction)
