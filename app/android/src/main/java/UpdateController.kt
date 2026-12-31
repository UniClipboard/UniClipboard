package app.uniclipboard.engine

import android.app.Application
import android.content.Intent
import android.content.SharedPreferences
import java.io.File
import android.database.sqlite.SQLiteDatabase
import android.provider.Settings
import androidx.compose.runtime.*
import androidx.core.content.edit
import kotlinx.coroutines.*
import org.json.JSONObject
import java.time.LocalDate
import java.time.ZoneOffset

internal val installedVersion = "${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})"
internal val updateChecks = !BuildConfig.LAB && BuildConfig.CHANNEL in listOf("direct", "dev")

internal data class UpdateApk(val filename: String, val url: String, val sha256: String)
internal data class UpdateOffer(val version: String, val build: Int, val notes: String, val apk: UpdateApk?) {
    val display get() = "$version ($build)"
    val key get() = "$version-build.$build"
    val github get() = "https://github.com/UniClipboard/UniClipboard/releases/download/android/v$key/${requireNotNull(apk).filename}"

    companion object {
        fun parse(raw: String, chinese: Boolean, current: String = BuildConfig.VERSION_NAME,
                  installed: Int = BuildConfig.VERSION_CODE): UpdateOffer? {
            val result = JSONObject(raw)
            if (!result.getBoolean("found")) return null
            val manifest = result.getJSONObject("manifest")
            val version = manifest.getString("version").trim()
            val build = manifest.getString("buildNumber").toInt()
            require(manifest.getString("product") == "android" && version.matches(Regex("[0-9]+[.][0-9]+[.][0-9]+")))
            if (build <= installed) return null
            val old = current.split('.').mapNotNull { it.toIntOrNull() }
            val parts = version.split('.').map { it.toInt() }
            if (old.size == 3 && parts.zip(old).firstOrNull { it.first != it.second }?.let { it.first < it.second } == true)
                return null
            val entries = manifest.getJSONArray("artifacts")
            val targets = result.getJSONArray("supported_abis")
            val abis = List(targets.length()) { targets.getString(it) }
                .filter { it in listOf("arm64-v8a", "armeabi-v7a", "x86_64") } + "universal"
            val files = List(entries.length()) { entries.getJSONObject(it) }
            val apk = abis.firstNotNullOfOrNull { abi ->
                files.firstNotNullOfOrNull { file ->
                    val name = file.optString("filename")
                    val url = file.optString("downloadUrl")
                    val hash = file.optString("sha256")
                    if ((file.optString("architecture") == abi || name.endsWith("-$abi.apk")) &&
                        name.matches(Regex("[A-Za-z0-9._-]+[.]apk")) && url.startsWith("https://") &&
                        hash.matches(Regex("[a-fA-F0-9]{64}"))) UpdateApk(name, url, hash) else null
                }
            }
            val notes = manifest.optJSONObject("notes")
            fun text(language: String) = notes?.optString(language).orEmpty().trim()
            return UpdateOffer(version, build, if (chinese) text("zh").ifEmpty { text("en") }
                else text("en").ifEmpty { text("zh") }, apk)
        }
    }
}

internal data class UpdateState(
    val loaded: Boolean = false, val auto: Boolean = true, val beta: Boolean = false,
    val checking: Boolean = false, val available: UpdateOffer? = null,
    val dialog: Boolean = false, val progress: Float? = null, val install: Intent? = null,
    val cancelPrompt: Boolean = false,
) {
    val pendingInstaller get() = install.takeUnless { cancelPrompt }
    fun cancelDecision(cancel: Boolean) = if (cancel) copy(
        dialog = false, progress = null, install = null, cancelPrompt = false
    ) else copy(cancelPrompt = false)
    val busy get() = !loaded || checking || progress != null || install != null
}

internal enum class UpdateAction : SectionAction { Check, Auto, Beta, Show, Hide, Direct, GitHub, AskCancel, Keep, Cancel }

// The two shipped Android clients stored these three keys in AsyncStorage.
// Import once, read only the update keys and leave the original database untouched.
internal fun updatePreferences(prefs: SharedPreferences, db: File): UpdateState {
    if (!prefs.contains("auto")) {
        val values = mutableMapOf<String, String>()
        if (db.isFile) {
            SQLiteDatabase.openDatabase(db.path, null, SQLiteDatabase.OPEN_READONLY) { error("Unreadable preferences") }.use { storage ->
                storage.rawQuery("SELECT key,value FROM catalystLocalStorage WHERE key IN (?,?,?)",
                    arrayOf("auto-check", "channel", "last-check-date").map { "@unic:android-updates:$it" }.toTypedArray()
                ).use { rows ->
                    while (rows.moveToNext()) values[rows.getString(0).substringAfterLast(':')] = rows.getString(1)
                }
            }
        }
        prefs.edit {
            putBoolean("auto", values["auto-check"] != "false")
            putBoolean("beta", values["channel"] == "alpha")
            putString("date", values["last-check-date"])
        }
    }
    return UpdateState(loaded = true, auto = prefs.getBoolean("auto", true), beta = prefs.getBoolean("beta", false))
}

internal class UpdateController(
    private val app: Application, private val scope: CoroutineScope,
    private val message: (Int) -> Unit, private val chinese: () -> Boolean,
) {
    var state by mutableStateOf(UpdateState())
        private set
    private val prefs by lazy { app.getSharedPreferences("android-updates", 0) }
    private var active = false
    private var session = 0L
    private var manualCheck = false
    private var loading = false
    private var transfer: AppUpdateManager? = null
    private var job: Job? = null
    private val worker = Dispatchers.IO.limitedParallelism(1)

    fun resume() {
        if (!updateChecks) return
        active = true
        if (loading) return
        loading = true
        scope.launch {
            try {
                if (!state.loaded) state = withContext(worker) { updatePreferences(prefs, app.getDatabasePath("RKStorage")) }
                val today = LocalDate.now(ZoneOffset.UTC).toString()
                if (active && BuildConfig.CHANNEL == "direct" && state.auto && !state.busy &&
                    state.available == null && prefs.getString("date", null) != today) {
                    prefs.edit { putString("date", today) }
                    checkUpdate(automatic = true)
                }
            } catch (e: Exception) {
                ensureActive()
                if (active) message(R.string.sec_update_failed)
            } finally {
                loading = false
            }
        }
    }

    fun leaveAbout() {
        if (manualCheck || state.cancelPrompt) session++
        if (state.cancelPrompt) state = state.copy(install = null, cancelPrompt = false)
    }

    fun stop() {
        session++
        active = false
        state = state.copy(install = null, cancelPrompt = false)
    }

    fun close() { transfer?.cancelDownload() }

    fun consume(intent: Intent): Boolean {
        if (!active || state.pendingInstaller !== intent) return false
        state = state.copy(install = null)
        if (intent.action == Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES) message(R.string.up_download_needsinstallpermission)
        return true
    }

    fun handle(action: UpdateAction) {
        if (!active || !updateChecks) return
        when (action) {
            UpdateAction.Show -> if (state.available != null) state = state.copy(dialog = true)
            UpdateAction.Hide -> state = state.copy(dialog = false)
            UpdateAction.AskCancel -> if (state.progress != null) state = state.copy(cancelPrompt = true)
            UpdateAction.Keep -> state = state.cancelDecision(false)
            UpdateAction.Cancel -> if (state.cancelPrompt) {
                job?.cancel()
                transfer?.cancelDownload()
                transfer = null
                state = state.cancelDecision(true)
                message(R.string.up_download_canceled)
            }
            UpdateAction.Check -> if (!state.busy) checkUpdate(false)
            UpdateAction.Auto -> if (!state.busy) {
                prefs.edit { putBoolean("auto", !state.auto) }
                state = state.copy(auto = !state.auto)
            }
            UpdateAction.Beta -> if (!state.busy) {
                prefs.edit { putBoolean("beta", !state.beta) }
                state = state.copy(beta = !state.beta, available = null, dialog = false)
                if (state.beta) checkUpdate(false)
            }
            UpdateAction.Direct, UpdateAction.GitHub -> download(action == UpdateAction.GitHub)
        }
    }

    private fun checkUpdate(automatic: Boolean) {
        val request = session
        val channel = if (state.beta) "alpha" else "stable"
        val zh = chinese()
        manualCheck = !automatic
        state = state.copy(checking = true)
        scope.launch {
            try {
                val offer = withContext(worker) {
                    val manager = AppUpdateManager()
                    val from = "${BuildConfig.VERSION_NAME}-build.${BuildConfig.VERSION_CODE}"
                    val result = UpdateOffer.parse(manager.checkUpdate(channel, null, from), zh)
                    manager.cleanCache(app, result?.key)
                    result
                }
                ensureActive()
                if (request != session) return@launch
                state = state.copy(available = offer, dialog = active && offer != null)
                if (active && offer == null && !automatic) message(R.string.up_update_uptodate)
            } catch (e: Exception) {
                ensureActive()
                if (active && session == request && !automatic) message(R.string.up_update_checkfailed)
            } finally {
                manualCheck = false
                state = state.copy(checking = false)
            }
        }
    }

    private fun download(github: Boolean) {
        if (state.busy || !state.dialog || BuildConfig.CHANNEL != "direct") return
        val offer = state.available ?: return
        val apk = offer.apk ?: return
        val manager = AppUpdateManager()
        val request = session
        transfer = manager
        state = state.copy(progress = 0f)
        job = scope.launch {
            try {
                val intent = withContext(worker) {
                    val file = manager.downloadApk(app, if (github) offer.github else apk.url,
                        apk.filename, apk.sha256, offer.key, null) { progress, _, _ ->
                        scope.launch {
                            if (transfer === manager) state = state.copy(progress = progress.toFloat())
                        }
                    }
                    ensureActive()
                    manager.installer(app, file)
                }
                ensureActive()
                if (active && request == session) state = state.copy(install = intent)
            } catch (e: Exception) {
                ensureActive()
                if (active && request == session) message(R.string.up_download_failed)
            } finally {
                if (transfer === manager) {
                    transfer = null
                    state = state.copy(progress = null, dialog = false,
                        cancelPrompt = state.cancelPrompt && state.install != null)
                }
            }
        }
    }
}
