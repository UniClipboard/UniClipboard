package app.uniclipboard.engine

import androidx.compose.animation.core.animateDpAsState
import androidx.compose.foundation.*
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.*
import androidx.compose.ui.unit.*
import org.json.JSONObject

private class Icons(val ion: JSONObject, val material: JSONObject)
private val LocalIcons = staticCompositionLocalOf<Icons> { error("Icon fonts unavailable") }
private val ionFont = FontFamily(Font(R.font.ionicons))
private val materialFont = FontFamily(Font(R.font.materialicons))

@Composable
internal fun ProvideIcons(content: @Composable () -> Unit) {
    val resources = LocalContext.current.resources
    val icons = remember {
        fun read(id: Int) = resources.openRawResource(id).bufferedReader().use { JSONObject(it.readText()) }
        Icons(read(R.raw.ionicons), read(R.raw.materialicons))
    }
    CompositionLocalProvider(LocalIcons provides icons, content = content)
}

@Composable
internal fun Glyph(name: String, size: Int = 24, color: Color = LocalContentColor.current, material: Boolean = false) {
    val icons = LocalIcons.current
    val code = (if (material) icons.material else icons.ion).getInt(name)
    val fontSize = with(androidx.compose.ui.platform.LocalDensity.current) { size.dp.toSp() }
    Box(Modifier.size(size.dp).clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        Text(String(Character.toChars(code)), style = TextStyle(fontSize = fontSize, lineHeight = fontSize,
            fontFamily = if (material) materialFont else ionFont, color = color), softWrap = false)
    }
}

@Composable
internal fun Action(icon: String, label: String, action: () -> Unit) {
    IconButton(action, Modifier.semantics { contentDescription = label }) { Glyph(icon) }
}

@Composable
internal fun Header(layout: Layout, search: () -> Unit, select: (Layout) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val c = MaterialTheme.colorScheme
    Row(Modifier.fillMaxWidth().height(64.dp).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Text("剪贴板", Modifier.weight(1f).semantics { heading() }, fontSize = scaled(20f),
            fontWeight = FontWeight.Medium, letterSpacing = .15.sp)
        Action("search", "搜索", search)
        Box {
            Action("ellipsis-vertical", "显示方式") { menu = true }
            DropdownMenu(menu, { menu = false }, modifier = Modifier.width(200.dp),
                offset = DpOffset((-4).dp, (-1).dp), containerColor = c.surfaceContainer,
                shape = RoundedCornerShape(4.dp)) {
                Text("显示方式", Modifier.padding(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 8.dp),
                    style = MaterialTheme.typography.labelMedium, color = c.onSurfaceVariant)
                Layout.entries.forEach { option ->
                    DropdownMenuItem(text = { Text(option.title, style = MaterialTheme.typography.bodyLarge) }, onClick = { select(option); menu = false },
                        leadingIcon = { Glyph(option.icon) },
                        trailingIcon = { if (layout == option) Glyph("checkmark", 20, c.primary) })
                }
            }
        }
    }
}

@Composable
internal fun BoxScope.Navigation(minimized: Boolean, adding: Boolean, toggle: (Boolean) -> Unit,
                                 expand: () -> Unit, unavailable: () -> Unit) {
    val c = MaterialTheme.colorScheme
    val inset = Modifier.navigationBarsPadding().padding(16.dp)
    val compact = minimized && !adding
    val height by animateDpAsState(if (compact) 48.dp else 64.dp, label = "导航高度")
    val size by animateDpAsState(if (compact) 48.dp else 56.dp, label = "添加按钮")
    if (adding) {
        Box(Modifier.fillMaxSize().background(Color.Black.copy(.32f)).clickable { toggle(false) })
        Column(Modifier.align(Alignment.BottomEnd).then(inset).padding(bottom = 68.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp), horizontalAlignment = Alignment.End) {
            for ((label, glyph) in listOf("拍照" to "camera-outline", "相册" to "image-outline",
                "选择文件" to "document-outline", "上传剪贴板" to "clipboard-outline")) {
                Surface(onClick = { toggle(false); unavailable() }, color = c.primaryContainer,
                    shape = CircleShape, shadowElevation = 4.dp) {
                    Row(Modifier.height(56.dp).padding(start = 20.dp, end = 24.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Glyph(glyph)
                        Text(label, style = MaterialTheme.typography.titleMedium)
                    }
                }
            }
        }
    } else {
        Box(Modifier.align(Alignment.BottomStart).then(inset).padding(end = 68.dp).height(64.dp), Alignment.CenterStart) {
            Surface(Modifier.height(height), color = c.surfaceContainer, shadowElevation = 3.dp, shape = CircleShape) {
                Row(Modifier.padding(if (compact) 0.dp else 8.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Surface(onClick = expand, modifier = Modifier.weight(1f, fill = false), shape = CircleShape, color = c.secondaryContainer) {
                        Row(Modifier.height(48.dp).semantics { contentDescription = "剪贴板" }
                            .padding(start = if (compact) 12.dp else 16.dp, end = if (compact) 12.dp else 32.dp),
                            verticalAlignment = Alignment.CenterVertically) {
                            Glyph("content-paste", material = true)
                            if (!compact) Text("剪贴板", Modifier.padding(start = 8.dp, end = .5.dp),
                                fontSize = scaled(14f),
                                maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                style = MaterialTheme.typography.labelLarge)
                        }
                    }
                    if (!compact) for ((label, glyph) in listOf("设备" to "devices", "设置" to "settings")) {
                        IconButton(unavailable, Modifier.semantics { contentDescription = label }) {
                            Glyph(glyph, color = c.onSurfaceVariant, material = true)
                        }
                    }
                }
            }
        }
    }
    Box(Modifier.align(Alignment.BottomEnd).then(inset).height(64.dp), Alignment.Center) {
        Surface(onClick = { toggle(!adding) }, modifier = Modifier.size(size).semantics {
            contentDescription = if (adding) "关闭" else "添加"
        }, color = if (adding) c.primary else c.primaryContainer,
            shape = if (adding) CircleShape else RoundedCornerShape(16.dp), shadowElevation = 6.dp) {
            Box(contentAlignment = Alignment.Center) { Glyph(if (adding) "close" else "add") }
        }
    }
}

@Composable
internal fun SearchBar(filters: Filters, change: (Filters) -> Unit, close: () -> Unit) {
    val focus = remember { FocusRequester() }
    val manager = LocalFocusManager.current
    val c = MaterialTheme.colorScheme
    LaunchedEffect(Unit) { focus.requestFocus() }
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp).height(56.dp)
        .background(c.surfaceContainerHigh, CircleShape).padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Action("arrow-back", "返回", close)
        BasicTextField(filters.term, { change(filters.copy(term = it)) }, Modifier.weight(1f).padding(start = 4.dp)
            .focusRequester(focus).semantics { contentDescription = "搜索" }, singleLine = true,
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { manager.clearFocus() }),
            textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.onSurface),
            decorationBox = { field ->
                if (filters.term.isEmpty()) Text("搜索", color = c.onSurfaceVariant)
                field()
            })
        if (filters.term.isNotEmpty()) Action("close", "清除") { change(filters.copy(term = "")) }
    }
}

private val types = listOf("文本", "链接", "图片", "文件", "归档")
private val kinds = listOf("document-text-outline", "link-outline", "image-outline", "document-outline", "folder-outline")
private val dates = listOf("今天", "昨天", "近 7 天")
private val sources = listOf("本机", "其他设备")

@Composable
private fun Chip(label: String, icon: String? = null, trailing: Boolean = false,
                 selected: Boolean = false, onClick: () -> Unit) {
    val c = MaterialTheme.colorScheme
    Surface(onClick, shape = RoundedCornerShape(8.dp), color = if (selected) c.primaryContainer else Color.Transparent,
        contentColor = if (selected) c.onPrimaryContainer else c.onSurfaceVariant,
        border = if (selected) null else BorderStroke(1.dp, c.outlineVariant), modifier = Modifier.height(32.dp)) {
        Row(Modifier.padding(start = if (icon == null) 17.dp else 9.dp, end = if (trailing) 9.dp else 17.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (icon != null) Glyph(icon, 18)
            Text(label, style = MaterialTheme.typography.labelLarge, fontSize = scaled(14f), maxLines = 1)
            if (trailing) Glyph("chevron-down", 18)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SearchShortcuts(tags: List<String>, change: (Filters) -> Unit) {
    val focus = LocalFocusManager.current
    fun choose(filters: Filters) { focus.clearFocus(); change(filters) }
    Column(Modifier.verticalScroll(rememberScrollState()).navigationBarsPadding()
        .padding(horizontal = 16.dp, vertical = 8.dp)) {
        for ((i, group) in listOf("按类型", "按时间", "按来源", "标签").withIndex()) {
            if (i == 3 && tags.isEmpty()) continue
            Text(group, Modifier.padding(bottom = 12.dp), color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.titleSmall)
            if (i == 0) {
                for (indices in types.indices.chunked(3)) {
                    Row(Modifier.fillMaxWidth().padding(bottom = if (indices.first() == 0) 8.dp else 0.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        indices.forEach { index ->
                            Surface({ choose(Filters(kind = types[index])) }, Modifier.weight(1f).height(72.dp),
                                shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surfaceContainerLow) {
                                Column(horizontalAlignment = Alignment.CenterHorizontally,
                                    verticalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterVertically)) {
                                    Glyph(kinds[index], color = MaterialTheme.colorScheme.primary)
                                    Text(types[index], style = MaterialTheme.typography.labelLarge)
                                }
                            }
                        }
                        if (indices.size == 2) Spacer(Modifier.weight(1f))
                    }
                }
            } else FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                when (i) {
                    1 -> dates.forEach { Chip(it) { choose(Filters(date = it)) } }
                    2 -> sources.forEach { Chip(it, if (it == "本机") "phone-portrait-outline" else "desktop-outline") {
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
internal fun FilterRow(filters: Filters, tags: List<String>, change: (Filters) -> Unit, count: Int) {
    val values = listOf(filters.kind, filters.date, filters.source, filters.tag)
    Row(Modifier.height(40.dp).padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
        FilterMenus(values, tags, filters, change, Modifier.weight(1f))
        if (values.any { it.isNotEmpty() }) {
            Text("清除", Modifier.clickable { change(Filters(term = filters.term)) }.padding(12.dp, 8.dp),
                style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
        }
    }
    Text("$count 项结果", Modifier.padding(start = 16.dp, top = 16.dp, bottom = 6.dp),
        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
private fun FilterMenus(values: List<String>, tags: List<String>, filters: Filters,
                        change: (Filters) -> Unit, modifier: Modifier) {
    Row(modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        for ((i, title) in listOf("类型", "时间", "来源", "标签").withIndex()) {
            if (i == 3 && tags.isEmpty()) continue
            var open by remember { mutableStateOf(false) }
            val icon = when (i) {
                0 -> kinds.getOrNull(types.indexOf(filters.kind))
                2 -> when (filters.source) {
                    "本机" -> "phone-portrait-outline"
                    "其他设备" -> "desktop-outline"
                    else -> null
                }
                else -> null
            }
            Box {
                Chip(values[i].ifEmpty { title }, icon, trailing = true, selected = values[i].isNotEmpty()) { open = true }
                DropdownMenu(open, { open = false }) {
                    (listOf("") + listOf(types, dates, sources, tags)[i]).forEach { value ->
                        DropdownMenuItem(text = { Text(value.ifEmpty { "全部" }) }, onClick = {
                            open = false
                            change(when (i) {
                                0 -> filters.copy(kind = value)
                                1 -> filters.copy(date = value)
                                2 -> filters.copy(source = value)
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
internal fun EmptyState(search: Boolean, populate: () -> Unit) {
    val c = MaterialTheme.colorScheme
    Column(Modifier.fillMaxWidth().padding(top = LocalWindowInfo.current.containerSize.height.let {
        with(androidx.compose.ui.platform.LocalDensity.current) { it.toDp() * .265f }
    }), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        val setup = if (search) Modifier else Modifier.combinedClickable(onLongClick = populate,
            onLongClickLabel = "生成测试记录", onClick = {})
        Box(Modifier.size(64.dp).background(c.surfaceContainerHigh, CircleShape).then(setup), Alignment.Center) {
            Glyph(if (search) "search-outline" else "clipboard-outline", 30, c.onSurfaceVariant)
        }
        Text("空空如也", fontSize = 18.sp, fontWeight = FontWeight.SemiBold)
        Text("复制或添加内容后，会出现在这里。", style = MaterialTheme.typography.bodyMedium, color = c.onSurfaceVariant)
    }
}
