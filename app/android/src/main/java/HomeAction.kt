package app.uniclipboard.engine

internal sealed interface HomeAction {
    data object ReplayGuide : HomeAction
    data object Retry : HomeAction
    data object Search : HomeAction
    data object ExitSearch : HomeAction
    data class Filter(val value: Filters) : HomeAction
    data class Select(val ids: Set<String>?) : HomeAction
    data class SetLayout(val value: Layout) : HomeAction
    data class Minimize(val value: Boolean) : HomeAction
    data class Menu(val open: Boolean) : HomeAction
    data class LoadPage(val feed: Feed, val refresh: Boolean = false) : HomeAction
    data object Populate : HomeAction
    data class Observe(val key: PreviewKey, val visible: Boolean) : HomeAction
    data class Open(val row: Entry) : HomeAction
    data class Hold(val row: Entry?) : HomeAction
    data class Copy(val row: Entry) : HomeAction
    data class Delete(val rows: List<Entry>) : HomeAction
    data class Share(val rows: List<Entry>) : HomeAction
    data class Request(val row: Entry, val action: ItemAction) : HomeAction
    data class AfterDismiss(val request: PendingAction, val focused: Boolean) : HomeAction
    data class Tag(val row: Entry, val tag: String, val present: Boolean) : HomeAction
    data object CloseEditor : HomeAction
    data object CloseDetail : HomeAction
    data object CloseWords : HomeAction
    data class Text(val text: String, val action: TextAction) : HomeAction
    data class Choose(val kind: AddAction, val owner: Any? = null) : HomeAction
    data object ResumeSend : HomeAction
    data class Send(val owner: Any, val action: SendAction) : HomeAction
}

internal enum class TextAction { Copy, Search, Share, Send }

internal sealed interface SendAction {
    data object Dismiss : SendAction
    data class Edit(val text: String) : SendAction
    data class Multi(val enabled: Boolean, val first: String? = null) : SendAction
    data class Toggle(val peer: String) : SendAction
    data class Submit(val targets: List<String>) : SendAction
    data class Cancel(val peer: String? = null) : SendAction
}
