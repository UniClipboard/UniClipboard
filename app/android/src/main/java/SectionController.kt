package app.uniclipboard.engine

import android.app.Application
import android.app.LocaleManager
import android.content.Intent
import android.os.Build
import android.net.Uri
import org.json.JSONObject
import android.os.LocaleList
import android.provider.Settings
import androidx.compose.runtime.*
import androidx.core.content.edit
import androidx.core.net.toUri
import kotlinx.coroutines.*

internal class SectionController(
    private val app: Application,
    private val scope: CoroutineScope,
    lifetime: CoroutineScope,
    private val history: HistoryRepository,
    private val ready: () -> Boolean,
    private val message: (Int) -> Unit,
    private val invalidate: () -> Unit,
    private val emit: suspend (HomeEffect) -> Unit,
) {
    private val prefs = app.getSharedPreferences("home-layout", 0)
    val smoothness = SmoothnessMonitor()
    var state by mutableStateOf(SectionState(
        theme = ThemeChoice.entries.firstOrNull { it.name == prefs.getString("theme", "") } ?: ThemeChoice.System,
        language = language()
    ))
        private set
    val updates = UpdateController(app, lifetime, message) {
        state.language.ifEmpty { app.resources.configuration.locales[0].language }.startsWith("zh")
    }
    private var read: Job? = null
    private var generation = 0L
    private var pairJob: Job? = null
    private var login: CloudLogin? = null
    private var grant: JSONObject? = null
    private var loginTimeout: Job? = null
    private var preparingLogin: Job? = null
    private val diagnostics = ReportController(history, scope, lifetime, { state }, { state = it }, message, emit)

    private fun cancelLogin() {
        preparingLogin?.cancel()
        loginTimeout?.cancel()
        login = null
        grant = null
        state = state.copy(authorizing = false)
    }

    private fun beginLogin() {
        if (BuildConfig.LAB || !ready() || state.page != SettingPage.Account ||
            state.data?.signedIn != false || state.loading || state.saving || state.authorizing) return
        val name = state.data?.name.orEmpty().trim().ifEmpty { "Unic Mobile" }.take(120)
        state = state.copy(authorizing = true)
        preparingLogin = scope.launch {
            val attempt = withContext(Dispatchers.Default) { CloudLogin(name) }
            if (!state.authorizing || state.page != SettingPage.Account) return@launch
            login = attempt
            scheduleTimeout(attempt)
            emit(HomeEffect.Authorize(attempt))
        }
    }

    private fun scheduleTimeout(attempt: CloudLogin) {
        loginTimeout?.cancel()
        loginTimeout = scope.launch {
            delay(attempt.remaining())
            if (login === attempt) cancelLogin()
        }
    }

    fun canAuthorize(attempt: CloudLogin) = state.page == SettingPage.Account &&
        login === attempt && attempt.remaining() > 0

    fun cloudCallback(uri: Uri) {
        val attempt = login ?: return
        if (state.page != SettingPage.Account) return
        val result = attempt.consume(uri) ?: return
        loginTimeout?.cancel()
        login = null
        grant = result
        if (ready()) finishLogin()
    }

    private fun finishLogin() {
        val pending = grant ?: return
        cancelLogin()
        if (state.page != SettingPage.Account) return
        read?.cancel()
        state = state.copy(saving = true, loading = false)
        scope.launch {
            try {
                history.sections.finishLogin(pending)
            } catch (e: Exception) {
                ensureActive()
                if (state.page == SettingPage.Account) message(R.string.sec_update_failed)
            } finally {
                if (isActive) {
                    state = state.copy(saving = false)
                    refresh()
                }
            }
        }
    }

    private fun language() = if (Build.VERSION.SDK_INT >= 33)
        app.getSystemService(LocaleManager::class.java).applicationLocales.toLanguageTags().substringBefore(',')
    else prefs.getString("language", "").orEmpty()

    fun resume() {
        updates.resume()
        state = state.copy(language = language())
        if (grant != null) return finishLogin()
        login?.let(::scheduleTimeout)
        refresh()
    }

    fun stop() {
        diagnostics.close()
        updates.stop()
        closePairing()
        if (login == null && grant == null) cancelLogin()
        generation++
        read?.cancel()
        state = state.copy(saving = false, loading = false, external = ExternalPanel.Empty)
    }

    fun handle(action: SectionAction) {
        when (action) {
            is ReportAction -> if (ready() && !BuildConfig.LAB) diagnostics.handle(action)
            is ExternalAction -> external(action)
            is UpdateAction -> updates.handle(action)
            SectionAction.Login -> beginLogin()
            SectionAction.CancelLogin -> cancelLogin()
            is PairingAction -> pair(action)
            is SectionAction.Tab -> {
                // Both taps and drag releases can land on the active tab. Refresh is explicit.
                if (action.tab != state.tab || !state.atRoot) go(state.navigate(action.tab))
            }
            is SectionAction.Page -> go(state.navigate(AppTab.Settings, action.page))
            is SectionAction.Device -> go(state.navigate(AppTab.Devices, device = action.id))
            SectionAction.Back -> if (state.reports != null) diagnostics.close() else go(state.back())
            SectionAction.Refresh -> {
                if (state.page == SettingPage.Developer) state = state.copy(smoothness = smoothness.snapshot())
                refresh()
            }
            SectionAction.RefreshFrames, SectionAction.ResetFrames -> if (state.page == SettingPage.Developer) {
                if (action == SectionAction.ResetFrames) smoothness.reset()
                state = state.copy(smoothness = smoothness.snapshot())
            }
            is SectionAction.Theme -> {
                prefs.edit { putString("theme", action.value.name) }
                state = state.copy(theme = action.value)
            }
            is SectionAction.Language -> {
                if (Build.VERSION.SDK_INT >= 33) {
                    app.getSystemService(LocaleManager::class.java).applicationLocales =
                        LocaleList.forLanguageTags(action.tag)
                } else {
                    prefs.edit { putString("language", action.tag) }
                    scope.launch { emit(HomeEffect.Recreate) }
                }
                state = state.copy(language = action.tag)
            }
            SectionAction.RequestSms -> if (!BuildConfig.LAB && state.page.accessPage) {
                scope.launch { emit(HomeEffect.RequestSms) }
            }
            is SectionAction.Visit -> scope.launch { emit(HomeEffect.Launch(destination(action.target))) }
            SectionAction.CopySetup, SectionAction.CopyIdentity -> {
                val id = if (action == SectionAction.CopySetup) {
                    val host = state.data?.hostSync ?: return
                    if (!state.page.accessPage || host.accessStep() != AccessStep.Logs) return
                    host.setupCommand ?: return
                } else state.data?.localId?.takeIf { it.isNotBlank() } ?: return
                scope.launch {
                    try {
                        history.copyPlain(id)
                        message(R.string.clipboard_done)
                    } catch (e: Exception) {
                        ensureActive()
                        message(R.string.copy_failed)
                    }
                }
            }
            is SectionAction.Save -> save(action)
        }
    }

    private fun closePairing() {
        pairJob?.cancel()
        pairJob = null
        state = state.copy(pairing = null)
    }

    private fun pair(action: PairingAction) {
        if (BuildConfig.LAB || state.tab != AppTab.Devices || !state.atRoot) return
        if (action == PairingAction.Close) return closePairing()
        if (action is PairingAction.Input) {
            closePairing()
            state = state.copy(pairing = PairingPanel.Input(action.initial))
            return
        }
        if (!ready()) return
        if (action is NearbyChoice) {
            if (state.pairing === action.view) action.view.submit(action)
            return
        }
        if (action == PairingAction.Denied) {
            state = state.copy(pairing = NearbyView("permission"))
            return
        }
        if (action == PairingAction.Nearby) {
            if (state.pairing is NearbyView) closePairing()
            if (Build.VERSION.SDK_INT < 34) {
                state = state.copy(pairing = NearbyView("unsupported"))
                return
            }
        }
        if (pairJob?.isActive == true) return
        if (action is PairingAction.Suggest) {
            if (!action.candidate.requested && state.data?.suggestions?.contains(action.candidate) == true)
                state = state.copy(pairing = PairingPanel.Suggest(action.candidate))
            return
        }
        if (action is PairingAction.Request && state.pairing !== action.panel) return
        if (action == PairingAction.Scan) {
            scope.launch { emit(HomeEffect.Scan) }
            return
        }
        if (action is PairingAction.Join && state.pairing !is PairingPanel.Input) return
        if (action == PairingAction.Cancel && state.pairing !is PairingPanel.Code) return
        state = state.copy(pairing = PairingPanel.Working)
        pairJob = scope.launch {
            try {
                val repo = history.sections
                val panel = when (action) {
                    PairingAction.Nearby -> {
                        repo.nearby.run { state = state.copy(pairing = it) }
                        refresh()
                        return@launch
                    }

                    PairingAction.Show -> repo.pairingCode()
                    PairingAction.Cancel -> { repo.cancelCode(); null }
                    is PairingAction.Request, is PairingAction.Join -> {
                        val id = if (action is PairingAction.Request) repo.request(action.panel.candidate)
                            else repo.join((action as PairingAction.Join).value)
                        withTimeoutOrNull(90_000) {
                            var phase: String
                            do {
                                delay(750)
                                phase = repo.operation(id)
                            } while (phase !in setOf("succeeded", "completed", "failed"))
                            if (phase == "failed") PairingPanel.Failed else PairingPanel.Review
                        } ?: PairingPanel.Timeout
                    }
                    else -> return@launch
                }
                ensureActive()
                state = state.copy(pairing = panel)
                refresh()
            } catch (e: Exception) {
                ensureActive()
                state = state.copy(pairing = PairingPanel.Failed)
            }
        }
    }

    private fun go(next: SectionState) {
        diagnostics.close()
        if (state.page == SettingPage.About) updates.leaveAbout()
        closePairing()
        cancelLogin()
        state = next.copy(authorizing = false, saving = if (state.page == SettingPage.External) false else next.saving)
        if (state.page == SettingPage.Developer) state = state.copy(smoothness = smoothness.snapshot())
        refresh()
    }

    private fun external(action: ExternalAction) {
        val panel = state.external
        if (state.page != SettingPage.External || !ready() || panel !== action.owner || state.saving) return
        if (action is ExternalAction.Hide) {
            state = state.copy(external = ExternalPanel(panel.config))
            return
        }
        val command = action.command() ?: return
        val request = ++generation
        read?.cancel()
        state = state.copy(saving = true, loading = false, external = ExternalPanel(panel.config))
        read = scope.launch {
            try {
                val result = history.sections.external(command)
                ensureActive()
                if (request != generation) return@launch
                val next = if (action is ExternalAction.Token)
                    ExternalPanel(panel.config, result.takeIf { it.isNotBlank() } ?: error("Missing token"))
                else ExternalPanel(ExternalConfig.parse(result))
                state = state.copy(external = next, saving = false)
            } catch (e: Exception) {
                ensureActive()
                if (request == generation) state = state.copy(saving = false, external = ExternalPanel(panel.config, failed = true))
            }
        }
    }

    fun refresh() {
        if (state.saving || state.reports != null) return
        val request = ++generation
        read?.cancel()
        val target = state
        if (!ready() || target.tab == AppTab.Home || target.saving) {
            state = state.copy(loading = false)
            return
        }
        state = state.copy(loading = true, failed = false, external = ExternalPanel.Empty)
        read = scope.launch {
            try {
                val data = history.sections.load(target.tab, target.page)
                ensureActive()
                val panel = if (target.page == SettingPage.External)
                    ExternalPanel(ExternalConfig.parse(history.sections.external("status"))) else ExternalPanel.Empty
                ensureActive()
                if (request == generation) state = state.copy(data = data, loading = false, external = panel)
            } catch (e: Exception) {
                ensureActive()
                if (request == generation) state = state.copy(loading = false, failed = true)
            }
        }
    }

    private fun save(action: SectionAction.Save) {
        if (!ready() || state.loading || state.saving || action.revision != state.data?.revision) return
        when (action.change) {
            SettingChange.Logout -> if (state.page != SettingPage.Account || state.data?.signedIn != true) return
            is SettingChange.Telemetry -> if (state.page != SettingPage.Privacy) return
            is SettingChange.Access, is SettingChange.Sms, SettingChange.OpenShizuku,
            SettingChange.ResolveRestriction, SettingChange.RequestShizuku -> if (!state.page.accessPage) return
            else -> Unit
        }
        val displayed = when (val change = action.change) {
            is SettingChange.Approve -> change.displayed
            is SettingChange.Forget -> change.displayed
            else -> null
        }
        if (displayed != null && (state.selectedDevice != displayed.id ||
                state.data?.devices?.find { it.id == displayed.id } != displayed)) return
        state = state.copy(saving = true, savedTelemetry = null)
        scope.launch {
            try {
                history.sections.save(action)
                ensureActive()
                val setting = action.change
                if (setting is SettingChange.Telemetry) state = state.copy(savedTelemetry = setting)
                if (setting == SettingChange.ClearPreviews && state.page == SettingPage.Storage) {
                    message(R.string.sec_cleared)
                }
                if (setting is SettingChange.Host && setting.option == HostOption.Apply && setting.enabled) {
                    history.receiptChanges.trySend(Unit)
                }
                when (action.change) {
                    is SettingChange.Cleanup, is SettingChange.Days, is SettingChange.MaxItems,
                    is SettingChange.Excluded, is SettingChange.Storage, SettingChange.ClearPreviews -> invalidate()
                    else -> Unit
                }
            } catch (e: Exception) {
                ensureActive()
                message(R.string.sec_update_failed)
            } finally {
                if (isActive) {
                    state = state.copy(saving = false)
                    refresh()
                }
            }
        }
    }

    private fun destination(target: Destination): Intent {
        val locale = state.language.ifEmpty { app.resources.configuration.locales[0].language }
        val docs = "https://docs.uniclipboard.app" + if (locale.startsWith("zh")) "/zh" else ""
        return when (target) {
            Destination.Overlay -> Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION, "package:${app.packageName}".toUri())
            Destination.AppInfo -> Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, "package:${app.packageName}".toUri())
            Destination.Notifications -> Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, app.packageName)
            Destination.DeviceGuide -> webIntent("$docs/core-features/devices")
            Destination.Desktop -> webIntent("$docs/getting-started/install")
            Destination.Project -> webIntent("https://github.com/UniClipboard/UniClipboard")
            Destination.RelayGuide -> webIntent("$docs/core-features/self-hosting-relay")
        }
    }
}
