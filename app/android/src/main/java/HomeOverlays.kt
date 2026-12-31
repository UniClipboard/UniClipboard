package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.animation.core.updateTransition
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalWindowInfo
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull

@Composable
internal fun HomeOverlays(state: HomeUiState, onAction: (HomeAction) -> Unit) {
    val overlay = state.overlays
    val sending = state.send.panel != null
    val layer = updateTransition(overlay.held, label = "预览")
    val window = LocalWindowInfo.current
    // A focusable menu owns the window through its exit animation.
    LaunchedEffect(overlay.pending, layer.currentState) {
        val request = overlay.pending ?: return@LaunchedEffect
        if (layer.currentState != null) return@LaunchedEffect
        val focused = withTimeoutOrNull(2000L) { snapshotFlow { window.isWindowFocused }.first { it } }
        onAction(HomeAction.AfterDismiss(request, focused == true))
    }
    layer.AnimatedContent(transitionSpec = {
        (fadeIn(motion.fastEffectsSpec()) togetherWith fadeOut(motion.fastEffectsSpec())).using(null)
    }) { row ->
        if (row != null) ContextOverlay(previewFor(state.previews, row, true, onAction), row, overlay.held == row,
            { onAction(HomeAction.Hold(null)) }, { onAction(HomeAction.Open(row)) },
            { onAction(HomeAction.Copy(row)) }, { onAction(HomeAction.Request(row, it)) })
    }
    AnimatedContent(overlay.detail, contentKey = { it?.id }, transitionSpec = {
        ((fadeIn(motion.defaultEffectsSpec()) + slideInHorizontally(motion.defaultSpatialSpec()) { it / 10 })
            togetherWith (fadeOut(motion.fastEffectsSpec()) +
                slideOutHorizontally(motion.fastSpatialSpec()) { it / 10 })).using(null)
    }, label = "详情") { row ->
        if (row != null) Detail(previewFor(state.previews, row, true, onAction), row, state.copied == row.id,
            overlay.detail == row && !sending && overlay.words == null && overlay.editor == null,
            { onAction(HomeAction.CloseDetail) }, { onAction(HomeAction.Copy(row)) },
            { onAction(HomeAction.Request(row, it)) })
    }
    overlay.editor?.let { row ->
        TagEditor(row, overlay.saving, overlay.tagError, { onAction(HomeAction.CloseEditor) }) { tag, present ->
            onAction(HomeAction.Tag(row, tag, present))
        }
    }
    AnimatedContent(overlay.words, transitionSpec = {
        ((slideInHorizontally(motion.defaultSpatialSpec()) { it / 5 } + fadeIn(motion.defaultEffectsSpec()))
            togetherWith fadeOut(motion.fastEffectsSpec())).using(null)
    }, label = "选择文本") { row ->
        if (row != null) WordPicker(observePreview(state.previews, row, true, onAction), overlay.words == row && !sending,
            { onAction(HomeAction.CloseWords) }, onAction)
    }
    state.send.panel?.let { panel ->
        key(panel.identity) {
            val preview = panel.row?.let { previewFor(state.previews, it, false, onAction) } ?: Preview()
            SendSheet(state.send, preview, onAction)
        }
    }
}
