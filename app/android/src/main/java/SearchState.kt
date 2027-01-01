package app.uniclipboard.engine

internal data class SearchState(
    val active: Boolean = false,
    val filters: Filters = Filters(),
    val tags: List<String> = emptyList(),
    val results: Feed = Feed(),
) {
    fun change(next: Filters) =
        if (next == filters) this else copy(filters = next, results = Feed())
}
