@file:OptIn(androidx.compose.material3.ExperimentalMaterial3ExpressiveApi::class, androidx.compose.material3.ExperimentalMaterial3Api::class)

package app.uniclipboard.engine

import androidx.compose.animation.*
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.launch
import android.Manifest
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp

internal enum class GuideStep { Intro, Privacy, Nearby, Cross, Permissions, Summary }

internal fun firstSetupStep(channel: String) =
    if (channel == "fdroid") GuideStep.Nearby else GuideStep.Privacy

internal fun SectionState.confirmed(choice: SettingChange.Telemetry): Boolean =
    page == SettingPage.Privacy && !loading && !saving && !failed &&
        savedTelemetry === choice && data?.telemetry?.configured == choice.enabled

@Composable
internal fun GuidePage(
    title: Int, description: Int, back: (() -> Unit)?, later: (() -> Unit)? = null,
    actions: @Composable ColumnScope.() -> Unit,
    content: @Composable ColumnScope.() -> Unit
) {
    BackHandler(enabled = back != null) { back?.invoke() }
    Scaffold(containerColor = MaterialTheme.colorScheme.surfaceContainer,
        topBar = {
            TopAppBar(title = {}, expandedHeight = 56.dp, modifier = Modifier.padding(horizontal = 10.dp),
                colors = TopAppBarDefaults.topAppBarColors(containerColor = Color.Transparent,
                    navigationIconContentColor = MaterialTheme.colorScheme.primary), navigationIcon = {
                if (back != null) {
                    val label = stringResource(R.string.guide_back)
                    IconButton(back, Modifier.semantics { contentDescription = label }) {
                        Glyph("arrow-back", material = true)
                    }
                }
            }, actions = {
                if (later != null) TextButton(later) { Text(stringResource(R.string.guide_later)) }
            })
        }
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding).consumeWindowInsets(padding).imePadding()
            .wrapContentWidth().widthIn(max = 560.dp).fillMaxWidth().padding(horizontal = 30.dp)) {
            key(title) {
                val motion = MaterialTheme.motionScheme
                AnimatedVisibility(
                    visibleState = remember { MutableTransitionState(false).apply { targetState = true } },
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                    enter = fadeIn(motion.defaultEffectsSpec()) +
                        slideInVertically(motion.defaultSpatialSpec()) { it / 12 }
                ) {
                    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(top = 18.dp, bottom = 12.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        BoxWithConstraints(Modifier.fillMaxWidth()) {
                            val typography = MaterialTheme.typography
                            val titleStyle = when {
                                maxWidth < 300.dp -> typography.headlineMedium
                                title == R.string.guide_blocked -> typography.headlineLarge
                                else -> typography.displaySmall
                            }
                            Text(stringResource(title), style = titleStyle)
                        }
                        Text(stringResource(description), style = MaterialTheme.typography.bodyLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Column(Modifier.padding(top = 14.dp), verticalArrangement = Arrangement.spacedBy(16.dp), content = content)
                    }
                }
            }
            Column(Modifier.fillMaxWidth().padding(vertical = 16.dp), horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(6.dp), content = actions)
        }
    }
}

@Composable
internal fun GuideButton(label: Int, enabled: Boolean = true, modifier: Modifier = Modifier.fillMaxWidth(),
    contentPadding: PaddingValues = ButtonDefaults.contentPaddingFor(ButtonDefaults.MediumContainerHeight),
    click: () -> Unit) {
    val height = ButtonDefaults.MediumContainerHeight
    Button(onClick = click, shapes = ButtonDefaults.shapesFor(height), modifier = modifier.heightIn(min = height),
        enabled = enabled, contentPadding = contentPadding) {
        AnimatedContent(label, label = "Guide action") {
            Text(stringResource(it), style = ButtonDefaults.textStyleFor(height))
        }
    }
}

@Composable
internal fun GuideRow(icon: String, title: Int, detail: Int? = null, action: Int? = null,
    enabled: Boolean = true, click: (() -> Unit)? = null) {
    val primary = MaterialTheme.colorScheme.primary
    val leading: @Composable () -> Unit = { Glyph(icon, 24, primary, material = true) }
    val supporting: (@Composable () -> Unit)? = detail?.let { { Text(stringResource(it), style = MaterialTheme.typography.bodySmall) } }
    val trailing: @Composable () -> Unit = {
        if (action != null) Text(stringResource(action), Modifier.widthIn(max = 112.dp),
            color = primary, style = MaterialTheme.typography.labelLarge)
        else if (click != null) Glyph("chevron-right", 24, primary, material = true)
    }
    val colors = ListItemDefaults.colors(containerColor = Color.Transparent)
    if (click != null) {
        ListItem(onClick = click, enabled = enabled, modifier = Modifier.heightIn(min = 84.dp),
            colors = colors, verticalAlignment = Alignment.CenterVertically, contentPadding = PaddingValues(vertical = 12.dp),
            leadingContent = leading, supportingContent = supporting, trailingContent = trailing) {
            Text(stringResource(title))
        }
    } else {
        ListItem(headlineContent = { Text(stringResource(title)) }, modifier = Modifier.heightIn(min = 84.dp),
            colors = colors, leadingContent = leading, supportingContent = supporting, trailingContent = trailing)
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = .55f))
}

@Composable
internal fun FirstRun(state: HomeUiState, dispatch: (HomeAction) -> Unit, finish: () -> Unit) {
    MaterialExpressiveTheme(colorScheme = MaterialTheme.colorScheme) {
        Surface(Modifier.fillMaxSize()) { GuideFlow(state, dispatch, finish) }
    }
}

@Composable
private fun GuideFlow(state: HomeUiState, dispatch: (HomeAction) -> Unit, finish: () -> Unit) {
    val first = firstSetupStep(BuildConfig.CHANNEL)
    var step by rememberSaveable { mutableStateOf(GuideStep.Intro) }
    var info by rememberSaveable { mutableIntStateOf(0) }
    val section = state.section
    val data = section.data
    val available = state.ready && !section.saving && !section.loading && !section.failed
    val refresh = { dispatch(if (state.failed) HomeAction.Retry else SectionAction.Refresh) }
    val devices = step == GuideStep.Nearby || step == GuideStep.Cross
    val target = when {
        step == GuideStep.Intro -> SectionAction.Tab(AppTab.Home)
        devices -> SectionAction.Tab(AppTab.Devices)
        else -> SectionAction.Page(SettingPage.Privacy)
    }
    LaunchedEffect(target) { dispatch(target) }
    val back: () -> Unit = {
        if (!section.saving) step = when (step) {
            GuideStep.Intro, GuideStep.Privacy -> GuideStep.Intro
            GuideStep.Nearby -> if (first == GuideStep.Privacy) first else GuideStep.Intro
            GuideStep.Cross, GuideStep.Permissions -> GuideStep.Nearby
            GuideStep.Summary -> GuideStep.Permissions
        }
    }
    if (info != 0) {
        val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        val scope = rememberCoroutineScope()
        ModalBottomSheet(onDismissRequest = { info = 0 }, sheetState = sheet) {
            Column(Modifier.verticalScroll(rememberScrollState()).padding(24.dp),
                verticalArrangement = Arrangement.spacedBy(24.dp)) {
                Text(stringResource(info), style = MaterialTheme.typography.bodyLarge)
                GuideButton(R.string.close) {
                    scope.launch {
                        sheet.hide()
                        if (!sheet.isVisible) info = 0
                    }
                }
            }
        }
    }
    when (step) {
        GuideStep.Intro -> Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.surfaceContainer) {
            GuideIntro { step = first }
        }
        GuideStep.Privacy -> {
            var pending by remember { mutableStateOf<SettingChange.Telemetry?>(null) }
            val choice = data?.telemetry
            val enabled = available && choice != null && section.page == SettingPage.Privacy && pending == null
            fun choose(value: Boolean) {
                if (!enabled || pending != null) return
                val change = SettingChange.Telemetry(value)
                pending = change
                dispatch(SectionAction.Save(data.revision, change))
            }
            LaunchedEffect(pending, available, section.failed, state.ready) {
                val expected = pending ?: return@LaunchedEffect
                if (available || section.failed || !state.ready) {
                    pending = null
                    if (state.ready && section.confirmed(expected)) step = GuideStep.Nearby
                }
            }
            GuidePage(R.string.guide_help, R.string.guide_help_body, back, actions = {
                if (section.failed || state.failed) TextButton(refresh) { Text(stringResource(R.string.sec_refresh)) }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    val height = ButtonDefaults.MediumContainerHeight
                    val padding = PaddingValues(horizontal = 12.dp, vertical = 10.dp)
                    OutlinedButton(onClick = { choose(false) }, contentPadding = padding, shapes = ButtonDefaults.shapesFor(height),
                        modifier = Modifier.weight(1f).heightIn(min = height), enabled = enabled) {
                        Text(stringResource(R.string.guide_decline), style = ButtonDefaults.textStyleFor(height))
                    }
                    GuideButton(R.string.guide_accept, enabled, Modifier.weight(1f), padding) { choose(true) }
                }
            }) {
                Column {
                    GuideRow("bar-chart", R.string.guide_data, R.string.guide_data_body)
                    GuideRow("lock-outline", R.string.clipboard, R.string.guide_excluded)
                }
                Column(Modifier.padding(top = 20.dp)) {
                    Text(stringResource(R.string.guide_change), color = MaterialTheme.colorScheme.onSurfaceVariant)
                    TextButton({ info = R.string.guide_privacy }) {
                        Text(stringResource(R.string.guide_privacy_link))
                        Glyph("chevron-right", 18, material = true)
                    }
                }
                if (!enabled && !section.failed && !state.failed) LinearProgressIndicator(Modifier.fillMaxWidth())
            }
        }
        GuideStep.Nearby, GuideStep.Cross -> if (section.tab == AppTab.Devices) {
            GuidePairing(step, section, state.ready, dispatch, refresh) { step = it }
        }
        GuideStep.Permissions, GuideStep.Summary -> {
            val host = data?.hostSync
            val summary = step == GuideStep.Summary
            val context = LocalContext.current
            val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { refresh() }
            val battery = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { refresh() }
            val done = { step = GuideStep.Summary }
            GuidePage(if (summary) R.string.guide_ready else R.string.guide_background,
                if (summary) R.string.guide_ready_body else R.string.guide_background_body, back, actions = {
                    if (section.failed || state.failed) TextButton(refresh) { Text(stringResource(R.string.sec_refresh)) }
                    if (summary) GuideButton(R.string.guide_start, click = finish)
                    else {
                        GuideButton(R.string.guide_done, click = done)
                        TextButton(done) { Text(stringResource(R.string.guide_skip)) }
                    }
                }) {
                if (host != null && available) {
                    if (summary) {
                        val paired = data.devices.filter { it.trusted }
                        Column {
                            GuideRow("devices", R.string.guide_sync, action = when {
                                paired.any { it.online } -> R.string.sec_connected
                                paired.isNotEmpty() -> R.string.guide_paired
                                else -> R.string.guide_later
                            })
                            GuideRow("notifications-none", R.string.guide_notify,
                                action = if (host.notificationGranted) R.string.sec_on else R.string.sec_off)
                            GuideRow("battery-charging-full", R.string.guide_battery,
                                action = if (host.unrestricted) R.string.sec_on else R.string.sec_off)
                            data.telemetry?.let {
                                GuideRow("bar-chart", R.string.guide_report,
                                    action = if (it.configured) R.string.guide_accept else R.string.guide_decline)
                            }
                        }
                        return@GuidePage
                    }
                    Column {
                        GuideRow("notifications-none", R.string.guide_notify, R.string.guide_notify_hint,
                            if (host.notificationGranted) R.string.sec_on else R.string.guide_allow) {
                            if (!host.notificationGranted && Build.VERSION.SDK_INT >= 33)
                                permission.launch(Manifest.permission.POST_NOTIFICATIONS)
                            else dispatch(SectionAction.Visit(Destination.Notifications))
                        }
                        GuideRow("battery-charging-full", R.string.guide_battery, R.string.guide_battery_hint,
                            if (host.unrestricted) R.string.sec_on else R.string.guide_settings) {
                            val intent = batterySettingsIntent(host.unrestricted, context.packageName)
                            try { battery.launch(intent) } catch (_: RuntimeException) {
                                Toast.makeText(context, R.string.action_failed, Toast.LENGTH_SHORT).show()
                            }
                        }
                        GuideRow("send", R.string.guide_share_info, R.string.guide_share_hint, R.string.guide_details) {
                            info = R.string.guide_send
                        }
                    }
                } else if (section.failed || state.failed) {
                    Text(stringResource(R.string.action_failed))
                } else LinearProgressIndicator(Modifier.fillMaxWidth())
            }
        }
    }
}
