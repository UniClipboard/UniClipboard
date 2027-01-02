package app.uniclipboard.engine

internal enum class AppTab(val label: Int, val icon: String) {
    Home(R.string.clipboard, "content-paste"), Devices(R.string.devices, "devices"), Settings(R.string.settings, "settings")
}

internal enum class SettingPage(val title: Int, val icon: String) {
    Account(R.string.sec_account, "account-circle"),
    Sync(R.string.sec_sync, "sync"),
    History(R.string.sec_history, "history"),
    Background(R.string.sec_background, "layers"),
    Clipboard(R.string.sec_access, "content-paste"),
    Storage(R.string.sec_storage, "storage"),
    External(R.string.ext_title, "public"),
    Network(R.string.sec_network, "wifi"),
    Diagnostics(R.string.sec_diagnostics, "description"),
    Privacy(R.string.sec_privacy, "privacy-tip"),
    About(R.string.sec_about, "info"),
    Developer(R.string.sec_developer, "code")
}

internal enum class ThemeChoice(val label: Int) {
    System(R.string.sec_system), Light(R.string.sec_light), Dark(R.string.sec_dark)
}

internal enum class Channel(val field: String, val label: Int) {
    Direct("p2p", R.string.sec_direct), Cloud("cloud", R.string.sec_relay), Lan("lan_direct", R.string.sec_lan)
}

internal data class RoutePolicy(val enabled: Boolean = false, val channels: Set<Channel> = Channel.entries.toSet()) {
    fun enable(value: Boolean) = copy(enabled = value, channels = channels.ifEmpty { Channel.entries.toSet() })
    fun toggle(channel: Channel): RoutePolicy {
        if (!enabled) return this
        val next = if (channel in channels) channels - channel else channels + channel
        return if (next.isEmpty()) this else copy(channels = next)
    }
}

internal enum class SyncOption(val field: String, val label: Int) {
    Enabled("enabled", R.string.sec_enabled), Restore("on_restore", R.string.sec_restore),
    Files("files", R.string.sec_files), Introductions("introductions", R.string.sec_intros)
}

internal data class DevicePath(val id: String, val revision: Long, val backend: String,
    val authorized: Boolean, val connection: String, val enabled: Boolean, val pending: Boolean = false,
    val allowed: Boolean = true) {
    val displayStatus = when {
        !authorized -> PeerStatus.NoPath
        !enabled || !allowed -> PeerStatus.Paused
        connection == "connected" -> PeerStatus.Online
        connection == "connecting" -> PeerStatus.Connecting
        connection == "disconnected" -> PeerStatus.Offline
        else -> PeerStatus.Unknown
    }
}

internal enum class PeerStatus(val label: Int) {
    Online(R.string.peer_online), Connecting(R.string.peer_connecting), Unknown(R.string.peer_unknown),
    Offline(R.string.sec_offline), Paused(R.string.peer_paused), NoPath(R.string.peer_no_path),
    Pending(R.string.peer_review)
}

internal class Suggestion(val id: String, val backend: String, val name: String, val requested: Boolean)

internal data class DeviceRow(
    val id: String, val revision: Long, val name: String, val fingerprint: String,
    val trusted: Boolean, val pending: Boolean, val kind: String, val os: String, val paths: List<DevicePath>, val lanReview: Boolean = false
) {
    val canReviewCode get() = !lanReview && pending && fingerprint.isNotBlank() &&
        paths.filter { it.pending }.singleOrNull()?.backend == "builtin.tailcat"
    val online get() = trusted && paths.any { it.authorized && it.connection == "connected" }
    val displayStatus = if (!trusted || pending || lanReview) PeerStatus.Pending
        else paths.minOfOrNull { it.displayStatus } ?: PeerStatus.NoPath
}

internal data class StorageUsage(val total: Long, val database: Long, val cache: Long, val received: Long,
                                val app: Long? = null)

internal data class TelemetryChoice(val configured: Boolean, val effective: Boolean)

internal data class HostSync(
    val capture: Boolean, val applyReceived: Boolean, val background: Boolean, val paused: Boolean,
    val running: Boolean, val notificationGranted: Boolean, val download: Boolean,
    val upload: Boolean, val wifiOnly: Boolean,
    val method: ClipboardAccessMethod, val authorization: String, val monitor: String,
    val setupCommand: String?, val smsPermission: Boolean, val smsEnabled: Boolean,
    val persistent: Boolean, val unrestricted: Boolean, val hidden: Boolean
)

internal enum class HostOption { Capture, Apply, Background, Download, Upload, Wifi, Notification, Recents }

internal data class SectionData(
    val revision: String,
    val name: String,
    val localId: String,
    val runtime: String,
    val devices: List<DeviceRow>,
    val suggestions: List<Suggestion>,
    val sync: Set<SyncOption>,
    val relay: Boolean,
    val policy: RoutePolicy,
    val cleanup: Boolean,
    val days: Int,
    val maxItems: Int,
    val excluded: List<String>,
    val maxBytes: Long,
    val fileBytes: Long,
    val usage: StorageUsage? = null,
    val signedIn: Boolean? = null,
    val telemetry: TelemetryChoice? = null,
    val localLog: String? = null,
    val remoteLog: String? = null,
    val hostSync: HostSync? = null
)

internal data class SectionState(
    val tab: AppTab = AppTab.Home,
    val page: SettingPage? = null,
    val selectedDevice: String? = null,
    val data: SectionData? = null,
    val loading: Boolean = false,
    val saving: Boolean = false,
    val savedTelemetry: SettingChange.Telemetry? = null,
    val failed: Boolean = false,
    val theme: ThemeChoice = ThemeChoice.System,
    val language: String = "",
    val pairing: PairingPanel? = null,
    val external: ExternalPanel = ExternalPanel.Empty,
    val updates: UpdateState = UpdateState(),
    val authorizing: Boolean = false,
    val reports: ReportPanel? = null,
    val exporting: Boolean = false,
    val smoothness: SmoothnessSnapshot = SmoothnessSnapshot(),
) {
    val atRoot get() = page == null && selectedDevice == null
    fun navigate(tab: AppTab, page: SettingPage? = null, device: String? = null) = copy(
        tab = tab, page = page, external = ExternalPanel.Empty, selectedDevice = device, failed = false, pairing = null,
        reports = null, exporting = false,
        // Devices snapshots omit hostSync. Never use them as initial switch values.
        data = if (tab == AppTab.Home || (tab == AppTab.Settings && this.tab != tab)) null else data
    )
    fun back() = if (reports != null) copy(reports = null) else navigate(if (atRoot) AppTab.Home else tab)
}

internal sealed interface SectionAction : HomeAction {
    data class Tab(val tab: AppTab) : SectionAction
    data class Page(val page: SettingPage) : SectionAction
    data class Device(val id: String) : SectionAction
    data object Back : SectionAction
    data object Refresh : SectionAction
    data object RefreshFrames : SectionAction
    data object ResetFrames : SectionAction
    data class Theme(val value: ThemeChoice) : SectionAction
    data class Language(val tag: String) : SectionAction
    data object Login : SectionAction
    data object CancelLogin : SectionAction
    data object RequestSms : SectionAction
    data object CopySetup : SectionAction
    data object CopyIdentity : SectionAction
    data class Visit(val target: Destination) : SectionAction
    data class Save(val revision: String, val change: SettingChange) : SectionAction
}

internal val SettingPage?.accessPage get() = this == SettingPage.Background || this == SettingPage.Clipboard

internal enum class Destination { Overlay, AppInfo, Notifications, Desktop, Project, DeviceGuide, RelayGuide }

internal sealed interface SettingChange {
    data object Logout : SettingChange
    data class Access(val method: ClipboardAccessMethod) : SettingChange
    data class Sms(val enabled: Boolean) : SettingChange
    data class Telemetry(val enabled: Boolean) : SettingChange
    data object ResolveRestriction : SettingChange
    data object RequestShizuku : SettingChange
    data object OpenShizuku : SettingChange
    data class Host(val option: HostOption, val enabled: Boolean) : SettingChange
    data class Name(val value: String) : SettingChange
    class Approve(val displayed: DeviceRow) : SettingChange
    class Forget(val displayed: DeviceRow) : SettingChange
    data class Rename(val id: String, val revision: Long, val name: String) : SettingChange
    data class Binding(val path: DevicePath, val enabled: Boolean) : SettingChange
    data class Sync(val option: SyncOption, val enabled: Boolean) : SettingChange
    data class Cleanup(val enabled: Boolean) : SettingChange
    data class Days(val days: Int) : SettingChange
    data class MaxItems(val count: Int) : SettingChange
    data class Excluded(val names: List<String>) : SettingChange
    data class Storage(val bytes: Long) : SettingChange
    data class FileLimit(val bytes: Long) : SettingChange
    data class Policy(val value: RoutePolicy) : SettingChange
    data object ClearPreviews : SettingChange
}
