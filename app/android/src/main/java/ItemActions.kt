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

internal enum class ItemAction(val label: Int, val icon: String) {
    Copy(R.string.copy, "copy-outline"),
    Send(R.string.send_to, "paper-plane-outline"),
    Words(R.string.pick_text, "text-outline"),
    Plain(R.string.plain, "clipboard-outline"),
    Select(R.string.select_item, "checkmark-circle-outline"),
    Share(R.string.share, "share-outline"),
    Pin(R.string.pin, "pin-outline"),
    Tags(R.string.edit_tags, "pricetag-outline"),
    Save(R.string.save_album, "download-outline"),
    Open(R.string.open_browser, "open-outline"),
    Delete(R.string.delete, "trash-outline")
}

@Composable
internal fun MoreActions(row: Entry, selection: Boolean = false, run: (ItemAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    var open by remember(row.id) { mutableStateOf(false) }
    Box {
        Action("ellipsis-vertical", res.getString(R.string.more)) { open = true }
        DropdownMenu(open, { open = false }, modifier = Modifier.width(200.dp),
            shape = RoundedCornerShape(4.dp), containerColor = MaterialTheme.colorScheme.surfaceContainer) {
            val actions = buildList {
                if (selection) add(ItemAction.Copy)
                if (row.text) add(ItemAction.Plain)
                if (selection && row.text) add(ItemAction.Words)
                if (selection && "builtin:link" in row.tags) add(ItemAction.Open)
                if (!row.text) add(ItemAction.Save)
                if (selection) add(ItemAction.Share)
                add(ItemAction.Select)
                if (selection) add(ItemAction.Send)
                addAll(listOf(ItemAction.Pin, ItemAction.Tags, ItemAction.Delete))
            }
            for (action in actions) {
                val label = if (action == ItemAction.Pin) res.getString(row.pinLabel) else if (action == ItemAction.Save && !row.image) res.getString(R.string.save_file) else res.getString(action.label)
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
    val res = androidx.compose.ui.platform.LocalResources.current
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
            Text(res.getString(R.string.edit_tags), fontSize = scaled(18f), fontWeight = FontWeight.Bold,
                modifier = Modifier.semantics { heading() })
            BasicTextField(draft, { draft = it }, Modifier.fillMaxWidth().background(c.surface, RoundedCornerShape(12.dp))
                .padding(12.dp).semantics { contentDescription = res.getString(R.string.tag_name) }, enabled = !saving, singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = c.onSurface),
                cursorBrush = SolidColor(c.primary), keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { submit() }), decorationBox = { field ->
                    if (draft.isEmpty()) Text(res.getString(R.string.tag_name), style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
                    field()
                })
            Button(::submit, Modifier.fillMaxWidth(), enabled = enabled) { Text(res.getString(R.string.add_tag)) }
            if (error) Text(res.getString(R.string.tag_failed), color = c.error, modifier = Modifier.semantics {
                liveRegion = LiveRegionMode.Polite
            })
            Column(Modifier.heightIn(max = 220.dp).verticalScroll(rememberScrollState())) {
                for (tag in row.tags.filterNot(reservedTags::contains)) {
                    TextButton({ update(tag, false) }, Modifier.fillMaxWidth(), enabled = !saving) {
                        Text(res.getString(R.string.remove_tag, tag), maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
            Button({ scope.launch { sheet.hide(); if (!sheet.isVisible) close() } },
                Modifier.fillMaxWidth(), enabled = !saving) { Text(res.getString(R.string.done)) }
        }
    }
}
