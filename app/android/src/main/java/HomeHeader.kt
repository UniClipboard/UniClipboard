package app.uniclipboard.engine

import androidx.compose.runtime.Composable

@Composable
internal fun HomeHeader(state: HomeUiState, selected: List<Entry>?, onAction: (HomeAction) -> Unit, reset: () -> Unit) {
    when {
        selected != null -> SelectionHeader(selected, state.feed.rows, { onAction(HomeAction.Select(it)) },
            { row, action -> onAction(HomeAction.Request(row, action)) })
        state.search.active -> SearchBar(state.search.filters, { onAction(HomeAction.Filter(it)) },
            { onAction(HomeAction.ExitSearch) })
        else -> Header(state.layout, { onAction(HomeAction.Search) }) {
            if (state.layout != it) reset()
            onAction(HomeAction.SetLayout(it))
        }
    }
}
