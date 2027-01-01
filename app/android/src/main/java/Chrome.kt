package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.animation.core.*
import androidx.compose.foundation.*
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.*
import androidx.compose.ui.unit.*

private val ionFont = FontFamily(Font(R.font.ionicons))
private val materialFont = FontFamily(Font(R.font.materialicons))

@Composable
internal fun Glyph(name: String, size: Int = 24, color: Color = LocalContentColor.current, material: Boolean = false) {
    val code = if (material) GlyphCodes.material(name) else GlyphCodes.ion(name)
    val fontSize = with(androidx.compose.ui.platform.LocalDensity.current) { size.dp.toSp() }
    Box(Modifier.size(size.dp).clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        Text(String(Character.toChars(code)), style = TextStyle(fontSize = fontSize, lineHeight = fontSize,
            fontFamily = if (material) materialFont else ionFont, color = color), softWrap = false)
    }
}

@Composable
internal fun Action(icon: String, label: String, modifier: Modifier = Modifier, action: () -> Unit) {
    IconButton(action, modifier.semantics { contentDescription = label }) { Glyph(icon) }
}

@Composable
internal fun Header(layout: Layout, search: () -> Unit, select: (Layout) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    var menu by remember { mutableStateOf(false) }
    val c = MaterialTheme.colorScheme
    Row(Modifier.fillMaxWidth().height(64.dp).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text(res.getString(R.string.clipboard), Modifier.weight(1f).semantics { heading() }, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis, fontSize = scaled(20f),
            fontWeight = FontWeight.Medium, letterSpacing = .15.sp)
        Action("search", res.getString(R.string.search), action = search)
        Box {
            Action("ellipsis-vertical", res.getString(R.string.layout)) { menu = true }
            DropdownMenu(menu, { menu = false }, modifier = Modifier.width(200.dp),
                offset = DpOffset((-4).dp, (-1).dp), containerColor = c.surfaceContainer,
                shape = RoundedCornerShape(4.dp)) {
                Text(res.getString(R.string.layout), Modifier.padding(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 8.dp),
                    style = MaterialTheme.typography.labelMedium, color = c.onSurfaceVariant)
                Layout.entries.forEach { option ->
                    DropdownMenuItem(text = { Text(res.getString(option.title), style = MaterialTheme.typography.bodyLarge) }, onClick = { select(option); menu = false },
                        leadingIcon = { Glyph(option.icon) },
                        trailingIcon = { if (layout == option) Glyph("checkmark", 20, c.primary) })
                }
            }
        }
    }
}

@Composable
internal fun SearchBar(filters: Filters, change: (Filters) -> Unit, close: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val focus = remember { FocusRequester() }
    val clearButton = remember { FocusRequester() }
    val manager = LocalFocusManager.current
    val c = MaterialTheme.colorScheme
    LaunchedEffect(Unit) { focus.requestFocus() }
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp).height(56.dp)
        .background(c.surfaceContainerHigh, CircleShape).padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Action("arrow-back", res.getString(R.string.back), action = close)
        BasicTextField(filters.term, { change(filters.copy(term = it)) }, Modifier.weight(1f).padding(start = 4.dp)
            .focusRequester(focus).focusProperties { if (filters.term.isNotEmpty()) next = clearButton }.semantics { contentDescription = res.getString(R.string.search) }, singleLine = true,
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { manager.clearFocus() }),
            cursorBrush = androidx.compose.ui.graphics.SolidColor(c.primary),
            textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.onSurface),
            decorationBox = { field ->
                if (filters.term.isEmpty()) Text(res.getString(R.string.search), color = c.onSurfaceVariant)
                field()
            })
        // Keep the editable width and cursor stable when the clear affordance appears.
        val hasText = filters.term.isNotEmpty()
        Box(Modifier.size(48.dp), contentAlignment = Alignment.Center) {
            androidx.compose.animation.AnimatedVisibility(hasText,
                enter = fadeIn(motion.fastEffectsSpec()) + scaleIn(motion.fastSpatialSpec(), .75f),
                exit = fadeOut(motion.fastEffectsSpec()) + scaleOut(motion.fastSpatialSpec(), .75f)) {
                IconButton({
                    change(filters.copy(term = ""))
                    focus.requestFocus()
                }, Modifier.focusRequester(clearButton).semantics {
                    contentDescription = res.getString(R.string.clear)
                }, enabled = hasText) { Glyph("close") }
            }
        }
    }
}

// Animate only the incoming content. A previous query must not retain actions or observers.
@Composable
internal fun Modifier.searchReveal(): Modifier {
    val progress = remember { Animatable(0f) }
    LaunchedEffect(Unit) { progress.animateTo(1f, motion.fastSpatialSpec()) }
    return graphicsLayer {
        alpha = progress.value
        translationY = (1f - progress.value) * 12.dp.toPx()
    }
}

@Composable
private fun Modifier.searchPress(interaction: MutableInteractionSource): Modifier {
    val pressed by interaction.collectIsPressedAsState()
    val scale by animateFloatAsState(if (pressed) .96f else 1f,
        if (pressed) tween(100) else motion.fastSpatialSpec(), label = "Search press")
    return graphicsLayer { scaleX = scale; scaleY = scale }
}

private val types = listOf(R.string.text, R.string.link, R.string.image, R.string.file, R.string.archive)
private val kinds = listOf("document-text-outline", "link-outline", "image-outline", "document-outline", "folder-outline")
private val dates = listOf(R.string.today, R.string.yesterday, R.string.week)
private val sources = listOf(R.string.local, R.string.remote, R.string.external_source, R.string.imported)

@Composable
private fun Chip(label: String, icon: String? = null, trailing: Boolean = false, expanded: Boolean = false,
                 selected: Boolean = false, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val interaction = remember { MutableInteractionSource() }
    val fill by animateColorAsState(if (selected || expanded) c.primaryContainer else Color.Transparent,
        motion.fastEffectsSpec(), label = "Filter fill")
    val ink by animateColorAsState(if (selected || expanded) c.onPrimaryContainer else c.onSurfaceVariant,
        motion.fastEffectsSpec(), label = "Filter text")
    Surface(onClick, shape = RoundedCornerShape(8.dp), color = fill, contentColor = ink,
        interactionSource = interaction, border = if (selected || expanded) null else BorderStroke(1.dp, c.outlineVariant),
        modifier = Modifier.height(32.dp).searchPress(interaction).semantics { this.selected = selected }) {
        Row(Modifier.animateContentSize(motion.fastSpatialSpec()).padding(start = if (icon == null) 17.dp else 9.dp, end = if (trailing) 9.dp else 17.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (icon != null) Glyph(icon, 18)
            Text(label, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.labelLarge,
                fontSize = scaled(14f), maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
            if (trailing) {
                val angle by animateFloatAsState(if (expanded) 180f else 0f, motion.fastSpatialSpec(), label = "Filter menu")
                Box(Modifier.graphicsLayer { rotationZ = angle }) { Glyph("chevron-down", 18) }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SearchShortcuts(tags: List<String>, change: (Filters) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val focus = LocalFocusManager.current
    fun choose(filters: Filters) { focus.clearFocus(); change(filters) }
    Column(Modifier.searchReveal().verticalScroll(rememberScrollState()).navigationBarsPadding()
        .padding(horizontal = 16.dp, vertical = 8.dp)) {
        for ((i, group) in listOf(res.getString(R.string.by_kind), res.getString(R.string.by_date), res.getString(R.string.by_source), res.getString(R.string.tags)).withIndex()) {
            if (i == 3 && tags.isEmpty()) continue
            Text(group, Modifier.padding(bottom = 12.dp), color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.titleSmall)
            if (i == 0) {
                for (indices in types.indices.chunked(3)) {
                    Row(Modifier.fillMaxWidth().padding(bottom = if (indices.first() == 0) 8.dp else 0.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        indices.forEach { index ->
                            val interaction = remember { MutableInteractionSource() }
                            Surface({ choose(Filters(kind = types[index])) },
                                Modifier.weight(1f).height(72.dp).searchPress(interaction), interactionSource = interaction,
                                shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surfaceContainerLow) {
                                Column(horizontalAlignment = Alignment.CenterHorizontally,
                                    verticalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterVertically)) {
                                    Glyph(kinds[index], color = MaterialTheme.colorScheme.primary)
                                    Text(res.getString(types[index]), style = MaterialTheme.typography.labelLarge)
                                }
                            }
                        }
                        if (indices.size == 2) Spacer(Modifier.weight(1f))
                    }
                }
            } else FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                when (i) {
                    1 -> dates.forEach { Chip(res.getString(it)) { choose(Filters(date = it)) } }
                    2 -> sources.forEach { Chip(res.getString(it), if (it == R.string.local) "phone-portrait-outline" else "desktop-outline") {
                        choose(Filters(source = it))
                    } }
                    else -> tags.forEach { Chip(it) { choose(Filters(tag = it)) } }
                }
            }
            Spacer(Modifier.height(24.dp))
        }
    }
}

@Composable
internal fun FilterRow(filters: Filters, tags: List<String>, change: (Filters) -> Unit, count: Int?) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val values = listOf(filters.kind, filters.date, filters.source).map { if (it == 0) "" else res.getString(it) } + filters.tag
    Row(Modifier.searchReveal().height(40.dp).padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        BoxWithConstraints(Modifier.weight(1f)) {
            FilterMenus(values, tags, filters, change, maxWidth)
        }
        val filtered = values.any { it.isNotEmpty() }
        AnimatedVisibility(filtered,
            enter = expandHorizontally(motion.fastSpatialSpec()) + fadeIn(motion.fastEffectsSpec()),
            exit = shrinkHorizontally(motion.fastSpatialSpec()) + fadeOut(motion.fastEffectsSpec())) {
            Text(res.getString(R.string.clear), Modifier.clickable(enabled = filtered) {
                change(Filters(term = filters.term))
            }.padding(12.dp, 8.dp),
                style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
        }
    }
    Text(if (count == null) res.getString(R.string.loading) else res.getString(R.string.results, count),
        Modifier.padding(start = 16.dp, top = 16.dp, bottom = 6.dp).semantics { liveRegion = LiveRegionMode.Polite },
        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
private fun FilterMenus(values: List<String>, tags: List<String>, filters: Filters,
                        change: (Filters) -> Unit, maxChipWidth: Dp) {
    val res = androidx.compose.ui.platform.LocalResources.current
    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        for ((i, title) in listOf(res.getString(R.string.kind), res.getString(R.string.time), res.getString(R.string.source), res.getString(R.string.tags)).withIndex()) {
            if (i == 3 && tags.isEmpty()) continue
            var open by remember { mutableStateOf(false) }
            val icon = when (i) {
                0 -> kinds.getOrNull(types.indexOf(filters.kind))
                2 -> when (filters.source) {
                    R.string.local -> "phone-portrait-outline"
                    R.string.remote, R.string.external_source, R.string.imported -> "desktop-outline"
                    else -> null
                }
                else -> null
            }
            Box(Modifier.widthIn(max = maxChipWidth)) {
                Chip(values[i].ifEmpty { title }, icon, trailing = true, expanded = open, selected = values[i].isNotEmpty()) { open = true }
                DropdownMenu(open, { open = false }) {
                    val options = listOf(types, dates, sources).getOrNull(i)
                    val choices = options?.map { res.getString(it) } ?: tags
                    (listOf("") + choices).forEachIndexed { index, value ->
                        val code = options?.getOrNull(index - 1) ?: 0
                        DropdownMenuItem(text = { Text(value.ifEmpty {
                            listOf(res.getString(R.string.all_types), res.getString(R.string.all_time), res.getString(R.string.all_sources), res.getString(R.string.all_tags))[i]
                        }) }, trailingIcon = { if (value == values[i]) Glyph("checkmark", 20, MaterialTheme.colorScheme.primary) }, onClick = {
                            open = false
                            change(when (i) {
                                0 -> filters.copy(kind = code)
                                1 -> filters.copy(date = code)
                                2 -> filters.copy(source = code)
                                else -> filters.copy(tag = value)
                            })
                        })
                    }
                }
            }
        }
    }
}

@Composable
internal fun EmptyState(filters: Filters, change: (Filters) -> Unit, populate: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    val search = filters != Filters()
    Column(Modifier.fillMaxWidth().padding(top = LocalWindowInfo.current.containerSize.height.let {
        with(androidx.compose.ui.platform.LocalDensity.current) { it.toDp() * .265f }
    }), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        val setup = if (search || !BuildConfig.LAB) Modifier else Modifier.combinedClickable(onLongClick = populate,
            onLongClickLabel = res.getString(R.string.seeding), onClick = {})
        Box(Modifier.size(64.dp).background(c.surfaceContainerHigh, CircleShape).then(setup), Alignment.Center) {
            Glyph(if (search) "search-outline" else "clipboard-outline", 30, c.onSurfaceVariant)
        }
        Text(res.getString(R.string.empty), fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
        Text(res.getString(R.string.empty_note), style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
        val keywordOnly = Filters(term = filters.term)
        if (filters != keywordOnly) {
            FilledTonalButton({ change(keywordOnly) }) {
                Text(if (filters.term.isBlank()) res.getString(R.string.clear_filters) else res.getString(R.string.keep_term))
            }
        }
    }
}

@Composable
internal fun SelectionHeader(selected: List<Entry>, loaded: List<Entry>, change: (Set<String>?) -> Unit,
                             more: (Entry, ItemAction) -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val all = selected.isNotEmpty() && selected.size == loaded.size
    Row(Modifier.fillMaxWidth().height(72.dp).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
        Action("close", res.getString(R.string.exit_selection)) { change(null) }
        Text(res.getString(R.string.selected_items, selected.size), Modifier.weight(1f).padding(start = 8.dp)
            .semantics { liveRegion = LiveRegionMode.Polite },
            style = MaterialTheme.typography.titleLarge, maxLines = 1,
            overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
        Action(if (all) "checkbox" else "checkbox-outline", if (all) res.getString(R.string.none) else res.getString(R.string.all)) {
            change(if (all) emptySet() else loaded.map { it.id }.toSet())
        }
        selected.singleOrNull()?.let { item ->
            MoreActions(item, selection = true) { more(item, it) }
        }
    }
}

@Composable
internal fun BoxScope.SelectionBar(selected: List<Entry>, copy: (Entry) -> Unit, delete: () -> Unit,
                                   share: () -> Unit) {
    val res = androidx.compose.ui.platform.LocalResources.current
    val c = MaterialTheme.colorScheme
    Row(Modifier.align(Alignment.BottomCenter).fillMaxWidth().background(c.surfaceContainerLow)
        .navigationBarsPadding().padding(horizontal = 16.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.SpaceAround) {
        for ((label, icon) in listOf(res.getString(R.string.copy) to "copy-outline", res.getString(R.string.share) to "share-social-outline", res.getString(R.string.delete) to "trash-outline")) {
            IconButton({
                when (icon) {
                    "copy-outline" -> selected.firstOrNull()?.let(copy)
                    "trash-outline" -> delete()
                    else -> share()
                }
            }, Modifier.semantics { contentDescription = label }, enabled = selected.isNotEmpty()) {
                Glyph(icon, color = if (icon == "trash-outline" && selected.isNotEmpty()) c.error else LocalContentColor.current)
            }
        }
    }
}
