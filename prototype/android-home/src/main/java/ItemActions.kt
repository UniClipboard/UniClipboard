package app.uniclipboard.engine

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.*
import kotlinx.coroutines.launch

internal enum class ItemAction(val label: String, val icon: String) {
    Copy("复制", "copy-outline"),
    Send("发送到", "paper-plane-outline"),
    Words("选择文本", "text-outline"),
    Plain("复制为纯文本", "clipboard-outline"),
    Select("选择", "checkmark-circle-outline"),
    Share("分享", "share-outline"),
    Pin("置顶", "pin-outline"),
    Tags("编辑标签", "pricetag-outline"),
    Save("保存到相册", "download-outline"),
    Open("在浏览器中打开", "open-outline"),
    Delete("删除", "trash-outline")
}

@Composable
internal fun MoreActions(row: Entry, selection: Boolean = false, run: (ItemAction) -> Unit) {
    var open by remember(row.id) { mutableStateOf(false) }
    Box {
        Action("ellipsis-vertical", "更多") { open = true }
        DropdownMenu(open, { open = false }, modifier = Modifier.width(200.dp),
            shape = RoundedCornerShape(4.dp), containerColor = MaterialTheme.colorScheme.surfaceContainer) {
            val actions = buildList {
                if (selection) add(ItemAction.Copy)
                if (!row.image) add(ItemAction.Plain)
                if (selection && !row.image) add(ItemAction.Words)
                if (selection && "builtin:link" in row.tags) add(ItemAction.Open)
                if (row.image) add(ItemAction.Save)
                if (selection) add(ItemAction.Share)
                add(ItemAction.Select)
                if (selection) add(ItemAction.Send)
                addAll(listOf(ItemAction.Pin, ItemAction.Tags, ItemAction.Delete))
            }
            for (action in actions) {
                val label = if (action == ItemAction.Pin) row.pinLabel else action.label
                val color = if (action == ItemAction.Delete) MaterialTheme.colorScheme.error
                    else MaterialTheme.colorScheme.onSurface
                DropdownMenuItem(text = { Text(label, color = color) }, leadingIcon = { Glyph(action.icon, color = color) },
                    onClick = { open = false; run(action) })
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun TagEditor(row: Entry, saving: Boolean, error: Boolean, close: () -> Unit,
                       update: (String, Boolean) -> Unit) {
    val c = MaterialTheme.colorScheme
    var draft by remember(row.id) { mutableStateOf("") }
    val name = draft.trim()
    val enabled = !saving && canAddTag(name, row.tags)
    val scope = rememberCoroutineScope()
    val busy by rememberUpdatedState(saving)
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true,
        confirmValueChange = { it != SheetValue.Hidden || !busy })
    fun submit() { if (enabled) update(name, true) }
    LaunchedEffect(row.revision) { if (name in row.tags) draft = "" }
    ModalBottomSheet({ if (!saving) close() }, sheetState = sheet,
        containerColor = c.surfaceContainerLow) {
        Column(Modifier.fillMaxWidth().imePadding().verticalScroll(rememberScrollState())
            .padding(horizontal = 16.dp).padding(top = 16.dp, bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("编辑标签", fontSize = scaled(18f), fontWeight = FontWeight.Bold,
                modifier = Modifier.semantics { heading() })
            BasicTextField(draft, { draft = it }, Modifier.fillMaxWidth().background(c.surface, RoundedCornerShape(12.dp))
                .padding(12.dp).semantics { contentDescription = "标签名称" }, enabled = !saving, singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = c.onSurface),
                cursorBrush = SolidColor(c.primary), keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { submit() }), decorationBox = { field ->
                    if (draft.isEmpty()) Text("标签名称", style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
                    field()
                })
            Button(::submit, Modifier.fillMaxWidth(), enabled = enabled) { Text("添加标签") }
            if (error) Text("未能保存标签，请关闭后重试", color = c.error, modifier = Modifier.semantics {
                liveRegion = LiveRegionMode.Polite
            })
            Column(Modifier.heightIn(max = 220.dp).verticalScroll(rememberScrollState())) {
                for (tag in row.tags.filterNot(reservedTags::contains)) {
                    TextButton({ update(tag, false) }, Modifier.fillMaxWidth(), enabled = !saving) {
                        Text("移除「$tag」", maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            Button({ scope.launch { sheet.hide(); if (!sheet.isVisible) close() } },
                Modifier.fillMaxWidth(), enabled = !saving) { Text("完成") }
        }
    }
}
