package app.uniclipboard.engine

import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

internal fun JSONArray?.objects() = List(this?.length() ?: 0) { this!!.getJSONObject(it) }

internal fun JSONObject.deviceRow(lan: Boolean = true, p2p: Boolean = true): DeviceRow {
    val bindings = optJSONArray("bindings").objects()
    val paths = bindings.map { path ->
        val instance = path.optString("instance_id")
        DevicePath(path.getString("id"), path.getLong("revision"), instance,
            path.optString("state") == "authorized", path.optString("connection"),
            path.optBoolean("sync_enabled"), path.optString("state") == "pending",
            if (instance == "engine:lan") lan else p2p)
    }
    val info = optJSONObject("device_info")
    return DeviceRow(getString("id"), getLong("revision"), optString("name").ifBlank { optString("reported_name") },
        optString("fingerprint"), optString("trust") == "trusted",
        optString("trust") == "pending" || bindings.any { it.optString("state") == "pending" },
        info?.optString("kind").orEmpty(), info?.optString("os").orEmpty(), paths, optString("lan_request_id").isNotBlank())
}

// Reuse the home Binder connection and its serial worker. No extra reads on the clipboard tab.
internal class SectionRepository(
    private val client: AndroidEngineClient,
    private val worker: CoroutineDispatcher,
    private val active: () -> Boolean,
    private val clearMemory: () -> Unit,
) {
    suspend fun external(command: String) = withContext(worker) {
        check(active())
        client.externalAccess(command)
    }

    suspend fun load(tab: AppTab, page: SettingPage?) = withContext(worker) {
        check(active())
        val state = JSONObject(client.state)
        val self = state.getJSONObject("self")
        val settings = state.getJSONObject("settings")
        val value = settings.getJSONObject("value")
        val history = value.getJSONObject("history")
        val tags = history.optJSONArray("excluded_tags") ?: JSONArray()
        val sync = value.getJSONObject("sync")
        val transport = sync.optJSONObject("transport_policy")
        val custom = transport?.optBoolean("enabled") == true
        val enabled = sync.optBoolean("enabled")
        val lan = enabled && (if (custom) transport?.optBoolean("lan_direct")
            else sync.optJSONObject("lan_direct")?.optBoolean("enabled")) == true
        val direct = enabled && (!custom || transport?.optBoolean("p2p") == true)
        val devices = state.optJSONArray("devices").objects().map { it.deviceRow(lan, direct) }
            .filter { it.trusted || it.pending }.sortedBy { it.displayStatus }
        val suggested = if (tab == AppTab.Devices) JSONArray(client.listCandidates()).objects()
            .filterNot { it.optBoolean("ignored") }.map {
                Suggestion(it.getString("device_id"), it.getString("backend_id"), it.optString("name"),
                    it.optBoolean("requested"))
            } else emptyList()
        val usage = if (page == SettingPage.Storage) JSONObject(client.fileCacheState).let {
            StorageUsage(it.getLong("total_bytes"), it.getLong("database_bytes"), it.getLong("cache_bytes"),
                it.getLong("received_bytes"), if (it.isNull("app_bytes")) null else it.getLong("app_bytes"))
        } else null
        val host = if (!BuildConfig.LAB && tab == AppTab.Settings) {
            val status = JSONObject(client.nativeSyncStatus)
            val auth = status.getJSONObject("authorization")
            HostSync(status.getBoolean("automatic_capture"), status.getBoolean("auto_apply_received"),
                status.getBoolean("enabled"), status.getBoolean("temp_disabled"), status.getBoolean("running"),
                status.getBoolean("notification_permission_granted"), status.getBoolean("background_download"),
                status.getBoolean("background_upload"), status.getString("network") == "wifi",
                ClipboardAccessMethod.fromWire(status.getString("clipboard_access_method")),
                auth.getString("status"), auth.getString("monitoring_status"),
                auth.optString("setup_command").takeIf { it.isNotBlank() },
                status.getBoolean("sms_permission"), status.getBoolean("sms_enabled"),
                status.getBoolean("foreground_notification"), status.getBoolean("ignoring_battery_optimizations"),
                status.getBoolean("exclude_from_recents"))
        } else null
        val logs = if (page == SettingPage.Diagnostics) JSONObject(client.diagnosticLogLevelState) else null
        SectionData(settings.getString("revision"), value.optString("device_name").ifBlank { self.optString("name") },
            self.getString("id"), state.optString("runtime"), devices, suggested,
            SyncOption.entries.filterTo(mutableSetOf()) { sync.optBoolean(it.field) },
            sync.optJSONObject("relay")?.optBoolean("enabled") == true,
            RoutePolicy(transport?.optBoolean("enabled") == true,
                Channel.entries.filterTo(mutableSetOf()) { transport == null || transport.optBoolean(it.field) }),
            history.optBoolean("auto_cleanup"), history.optInt("retention_days"), history.optInt("max_items"),
            List(tags.length()) { tags.getString(it) }, value.getJSONObject("storage").getLong("max_bytes"),
            sync.optLong("cross_network_file_max_bytes"), usage,
            if (page == SettingPage.Account) JSONObject(client.getCloudStatus()).getBoolean("signed_in") else null,
            if (page == SettingPage.Privacy && BuildConfig.CHANNEL != "fdroid") JSONObject(client.telemetryState).let {
                TelemetryChoice(it.getBoolean("configured_enabled"), it.getBoolean("effective_enabled"))
            } else null,
            logs?.optJSONObject("local")?.optString("effective_level"),
            logs?.optJSONObject("remote")?.optString("effective_level"), host)
    }

    suspend fun finishLogin(grant: JSONObject) = withContext(worker) {
        check(!BuildConfig.LAB && active())
        val sync = JSONObject(client.state).getJSONObject("settings").getJSONObject("value").getJSONObject("sync")
        val configured = sync.optJSONObject("relay")?.optString("url").orEmpty()
        check(active())
        client.finishCloudLogin(grant.put("auto_enable_relay", configured.isBlank()).toString())
    }

    val nearby by lazy { NearbySession(client, worker, active) }

    suspend fun request(candidate: Suggestion) = withContext(worker) {
        check(!BuildConfig.LAB && active() && !candidate.requested)
        client.pairCandidate(JSONObject().put("request_id", java.util.UUID.randomUUID().toString())
            .put("device_id", candidate.id).put("backend_id", candidate.backend).toString())
    }

    suspend fun pairingCode() = withContext(worker) {
        check(!BuildConfig.LAB && active())
        val current = JSONObject(client.pairingCode)
        val code = if (current.optBoolean("exists")) current else JSONObject(client.createPairingCode(null))
        PairingPanel.Code(code.getString("code"), code.getLong("expires_at_ms"))
    }

    suspend fun cancelCode() = withContext(worker) {
        check(!BuildConfig.LAB && active())
        client.cancelPairingCode()
    }

    suspend fun join(raw: String) = withContext(worker) {
        check(!BuildConfig.LAB && active())
        val value = requireNotNull(pairingInput(raw))
        val request = JSONObject().put("request_id", java.util.UUID.randomUUID().toString())
        if (value.startsWith("unic-pair:")) client.joinByTicket(null, request.put("ticket", value).toString())
        else client.joinByCode(null, request.put("code", value).toString())
    }

    suspend fun operation(id: String) = withContext(worker) {
        check(!BuildConfig.LAB && active())
        JSONObject(client.getOperation(id)).getString("phase")
    }

    suspend fun save(request: SectionAction.Save) = withContext(worker) {
        check(active())
        when (val change = request.change) {
            SettingChange.Logout -> {
                check(!BuildConfig.LAB)
                client.logoutCloud()
            }
            is SettingChange.Telemetry -> {
                check(!BuildConfig.LAB && BuildConfig.CHANNEL != "fdroid")
                client.setTelemetryEnabled(change.enabled)
            }
            is SettingChange.Sms -> {
                check(!BuildConfig.LAB)
                check(client.setSmsCapture(change.enabled) == change.enabled)
            }
            is SettingChange.Access -> {
                check(!BuildConfig.LAB)
                client.configureBackground(JSONObject().put("clipboard_access_method", change.method.wireValue).toString())
            }
            SettingChange.ResolveRestriction -> check(!BuildConfig.LAB && client.resolveRestriction())
            SettingChange.RequestShizuku -> check(!BuildConfig.LAB && client.requestShizuku())
            SettingChange.OpenShizuku -> check(!BuildConfig.LAB && client.openShizuku())
            is SettingChange.Host -> {
                check(!BuildConfig.LAB)
                val enabled = change.enabled
                when (change.option) {
                    HostOption.Capture -> client.setCapture(enabled)
                    HostOption.Apply -> client.setApply(enabled)
                    else -> {
                        val patch = JSONObject()
                        when (change.option) {
                            HostOption.Background -> {
                                patch.put("enabled", enabled).put("temp_disabled", false)
                                if (enabled) {
                                    val status = JSONObject(client.nativeSyncStatus)
                                    val resume = status.getBoolean("temp_disabled")
                                    if (!resume || status.getBoolean("foreground_notification"))
                                        check(status.getBoolean("notification_permission_granted"))
                                    if (!resume) patch.put("foreground_notification", true)
                                        .put("background_upload", true).put("background_download", true)
                                }
                            }
                            HostOption.Notification -> {
                                if (enabled) check(JSONObject(client.nativeSyncStatus).getBoolean("notification_permission_granted"))
                                patch.put("foreground_notification", enabled)
                            }
                            HostOption.Recents -> patch.put("exclude_from_recents", enabled)
                            HostOption.Download -> patch.put("background_download", enabled)
                            HostOption.Upload -> patch.put("background_upload", enabled)
                            HostOption.Wifi -> patch.put("network", if (enabled) "wifi" else "any")
                            else -> error("Not a background option")
                        }
                        client.configureBackground(patch.toString())
                    }
                }
            }
            SettingChange.ClearPreviews -> {
                client.clearHistoryPreviews()
                clearMemory()
            }
            is SettingChange.Approve -> {
                val row = change.displayed
                require(!BuildConfig.LAB && row.canReviewCode)
                val bindings = JSONArray()
                row.paths.filter { it.pending }.forEach {
                    bindings.put(JSONObject().put("id", it.id).put("expected_revision", it.revision))
                }
                client.approveDevice(JSONObject().put("id", row.id).put("expected_revision", row.revision)
                    .put("expected_fingerprint", if (row.trusted) "" else row.fingerprint)
                    .put("bindings", bindings).toString())
            }
            is SettingChange.Forget -> {
                val row = change.displayed
                require(!BuildConfig.LAB && row.trusted)
                client.unpairDevice(row.id, row.revision)
            }
            is SettingChange.Rename -> client.renameDevice(JSONObject().put("id", change.id)
                .put("expected_revision", change.revision).put("name", change.name).toString())
            is SettingChange.Binding -> {
                require(change.path.authorized)
                client.setBindingSync(JSONObject().put("id", change.path.id)
                    .put("expected_revision", change.path.revision).put("enabled", change.enabled).toString())
            }
            else -> {
                // Read the complete object so that unknown SDK fields survive a single edit.
                val settings = JSONObject(client.state).getJSONObject("settings")
                check(settings.getString("revision") == request.revision)
                val value = settings.getJSONObject("value")
                val sync = value.getJSONObject("sync")
                val history = value.getJSONObject("history")
                when (change) {
                    is SettingChange.Name -> value.put("device_name", change.value)
                    is SettingChange.Sync -> sync.put(change.option.field, change.enabled)
                    is SettingChange.Cleanup -> history.put("auto_cleanup", change.enabled)
                    is SettingChange.Days -> history.put("retention_days", change.days)
                    is SettingChange.MaxItems -> history.put("max_items", change.count)
                    is SettingChange.Excluded -> history.put("excluded_tags", JSONArray(change.names.distinct()))
                    is SettingChange.Storage -> value.getJSONObject("storage").put("max_bytes", change.bytes)
                    is SettingChange.FileLimit -> sync.put("cross_network_file_max_bytes", change.bytes)
                    is SettingChange.Policy -> {
                        val policy = change.value
                        require(!policy.enabled || policy.channels.isNotEmpty())
                        val json = sync.optJSONObject("transport_policy") ?: JSONObject()
                        json.put("enabled", policy.enabled)
                        for (channel in Channel.entries) json.put(channel.field, channel in policy.channels)
                        sync.put("transport_policy", json)
                    }
                    else -> error("Not a settings change")
                }
                check(active())
                client.updateSettings(JSONObject().put("expected_revision", request.revision).put("value", value).toString())
            }
        }
        Unit
    }
}
