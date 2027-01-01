package app.uniclipboard.engine

// Null means browsing. An empty set keeps the multi-select toolbar visible.
internal data class SelectionState(val ids: Set<String>? = null) {
    fun toggle(id: String): SelectionState {
        val current = ids.orEmpty()
        return SelectionState(if (id in current) current - id else current + id)
    }

    fun selected(rows: List<Entry>): List<Entry>? =
        ids?.let { selected -> rows.filter { it.id in selected } }
}
