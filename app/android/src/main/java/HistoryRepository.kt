package app.uniclipboard.engine

import android.content.Context
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.Build
import android.util.LruCache
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.channels.Channel as Signal
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.time.LocalDate
import java.time.ZoneId

internal data class Entry(val id: String, val image: Boolean, val time: Long, val bytes: Long, val revision: String,
                          val tags: List<String>, val file: Boolean = false, val available: Boolean = true,
                          val origin: String = "local_system") {
    val source get() = when (origin) {
        "remote_device" -> R.string.remote
        "external" -> R.string.external_source
        "migration" -> R.string.imported
        "action" -> R.string.plugin
        "local_system", "explicit" -> R.string.local
        else -> R.string.unknown_source
    }
    val text get() = !image && !file
    val pinned get() = "pinned" in tags
    val pinLabel get() = if (pinned) R.string.unpin else R.string.pin
}

private val Entry.previewId get() = "$id:$revision"

internal val reservedTags = setOf("favorite", "starred", "pinned")
internal fun canAddTag(value: String, tags: List<String>) =
    value.isNotBlank() && value.codePointCount(0, value.length) <= 64 && value !in reservedTags && value !in tags

internal fun mergePage(head: List<Entry>, page: List<Entry>) = (head + page).distinctBy { it.id }

private fun JSONObject.entry(): Entry {
    val image = getString("kind") == "image"
    val tags = optJSONArray("tags") ?: JSONArray()
    return Entry(getString("id"), image, getLong("created_at_ms"), getLong("total_bytes"),
        getString("revision"), List(tags.length()) { tags.getString(it) }, getString("kind") in listOf("file", "files"),
        optJSONArray("parts")?.optJSONObject(0)?.optBoolean("available", true) != false,
        optJSONObject("origin")?.optString("kind").orEmpty())
}
internal data class Page(val rows: List<Entry>, val next: String, val revision: String = "", val depth: Int = 1)
internal data class Preview(val text: String = "", val bitmap: Bitmap? = null)
internal data class Filters(
    val term: String = "", val kind: Int = 0, val date: Int = 0,
    val source: Int = 0, val tag: String = ""
) {
    fun query(): JSONObject {
        val query = JSONObject()
        if (term.isNotBlank()) query.put("text_terms", JSONArray(term.trim().split(Regex("\\s+"))))
        val type = when (kind) {
            R.string.image -> "image"
            R.string.text, R.string.link -> "text"
            R.string.file, R.string.archive -> "files"
            else -> null
        }
        if (kind == R.string.archive) query.put("extensions", JSONArray(listOf("zip", "rar", "7z", "tar", "gz", "bz2", "xz", "tgz")))
        if (type != null) query.put("types", JSONArray().put(type))
        val tags = listOf(tag, when (kind) {
            R.string.link -> "builtin:link"
            R.string.text -> "builtin:text"
            else -> ""
        }).filter { it.isNotBlank() }.distinct()
        if (tags.isNotEmpty()) query.put("tags", JSONArray(tags))
        if (date != 0) {
            val today = LocalDate.now()
            fun start(day: LocalDate) = day.atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli()
            val days = when (date) { R.string.yesterday -> 1L; R.string.week -> 6L; else -> 0L }
            query.put("created_from_ms", start(today.minusDays(days)))
            query.put("created_before_ms", start(if (date == R.string.yesterday) today else today.plusDays(1)))
        }
        if (source != 0) {
            val kinds = when (source) {
                R.string.local -> listOf("local")
                R.string.remote -> listOf("remote_device", "external")
                R.string.imported -> listOf("migration")
                R.string.external_source -> listOf("external")
                else -> error("Unsupported history source")
            }
            val sources = JSONArray()
            for (kind in kinds) sources.put(JSONObject().put("kind", kind))
            query.put("sources", sources)
        }
        return query
    }
}

// Each foreground session owns its cache. A late decode must never refill
// a replacement session, even when the same card is visible again.
internal class PreviewCache {
    private data class Key(val id: String, val layout: Layout?)
    private class Budget(bytes: Int) : LruCache<Key, Preview>(bytes) {
        override fun sizeOf(key: Key, value: Preview) =
            256 + value.text.length * 2 + (value.bitmap?.allocationByteCount ?: 0)

        fun admit(key: Key, value: Preview) {
            if (sizeOf(key, value) <= maxSize()) put(key, value)
        }
    }

    // A run of thumbnails must not flush all of the cheap text previews.
    // Both budgets together stay within the same 2 MiB foreground limit.
    private class Session {
        val text = Budget(128 * 1024)
        val images = Budget(1920 * 1024)
        // Only mounted grid keys may return a bitmap. Invalidation revokes that permission.
        val mounted = mutableSetOf<PreviewKey>()
        fun get(key: Key) = text.get(key) ?: images.get(key)
        fun clear() {
            text.evictAll()
            images.evictAll()
            mounted.clear()
        }
    }

    @Volatile private var current: Session? = null
    var active: Boolean
        get() = current != null
        @Synchronized set(value) {
            if (value == active) return
            val previous = current
            current = if (value) Session() else null
            previous?.clear()
        }

    fun cached(id: String, layout: Layout?) = current?.get(Key(id, layout))

    fun cached(key: PreviewKey) = cached(key.row.previewId, key.thumbnail)

    @Synchronized fun mountGrid(key: PreviewKey): Preview? {
        val session = current ?: return null
        session.mounted.add(key)
        val id = Key(key.row.previewId, Layout.Grid)
        return session.images.remove(id) ?: session.text.get(id)
    }

    @Synchronized fun unmountGrid(key: PreviewKey, preview: Preview?) {
        val session = current ?: return
        if (!session.mounted.remove(key) || preview == null) return
        val budget = if (preview.bitmap == null) session.text else session.images
        budget.admit(Key(key.row.previewId, Layout.Grid), preview)
    }

    fun getOrLoad(id: String, layout: Layout? = null, load: () -> Preview): Preview {
        val key = Key(id, layout)
        val session = current
        return session?.get(key) ?: load().also {
            if (session != null && session === current) {
                val budget = if (it.bitmap == null) session.text else session.images
                budget.admit(key, it)
            }
        }
    }

    @Synchronized fun remove(id: String) {
        val session = current ?: return
        session.mounted.removeAll { it.row.previewId == id }
        fun forget(key: Key) {
            session.text.remove(key)
            session.images.remove(key)
        }
        forget(Key(id, null))
        Layout.entries.forEach { forget(Key(id, it)) }
    }

    @Synchronized fun evictAll() { current?.clear() }
}

internal class HistoryRepository(private val app: Context) {
    val previews = PreviewCache()
    var active: Boolean
        get() = previews.active
        set(value) { previews.active = value }
    @Volatile var focused = false
    @Volatile private var initialized = false
    // Binder callbacks never retain event bodies or touch Compose. Each signal asks for a fresh snapshot.
    val clipboardChanges = Signal<Unit>(Signal.CONFLATED)
    val sectionChanges = Signal<Unit>(Signal.CONFLATED)
    val receiptChanges = Signal<Unit>(Signal.CONFLATED)
    private fun changed(kind: String?) {
        if (!active || BuildConfig.LAB) return
        when (kind) {
            "history" -> clipboardChanges.trySend(Unit)
            "received", "capabilities" -> receiptChanges.trySend(Unit)
            "devices", "settings", "runtime", "background", "pairing_code" -> sectionChanges.trySend(Unit)
            null -> {
                clipboardChanges.trySend(Unit)
                sectionChanges.trySend(Unit)
                receiptChanges.trySend(Unit)
            }
        }
    }

    private val ui = object : IEngineUi.Stub() {
        override fun hasWindowFocus() = active && focused
        override fun event(value: String?) {
            if (active && !BuildConfig.LAB) changed(runCatching { JSONObject(value.orEmpty()).getString("kind") }.getOrNull())
        }
        override fun resync(reason: String?) = changed(null)
        override fun backgroundChanged(reason: String?) = changed("background")
        override fun migrationProgress(stage: String?, processed: Long, total: Long) = Unit
    }
    @Volatile var sharing = false
    private val bridge = EngineBridgeConnection(app, ui, { active }, { sharing }, {})
    private val client = AndroidEngineClient(bridge::call)
    private val worker = Dispatchers.IO.limitedParallelism(1)
    private val home get() = app.filesDir.resolve("unic-v2")
    val sections by lazy { SectionRepository(client, worker, { active && initialized }, { previews.evictAll() }) }
    // Keep blocking decodes out of the foreground command queue.
    private val previewWorker = Dispatchers.IO.limitedParallelism(2)

    private fun call(method: String, vararg args: Any?) = bridge.call(method, bridgeArgs(*args))

    val transfers = Transfers(app, client, { token -> call("observeCurrentForegroundClipboard", true, token) },
        { active && initialized })
    fun beginSend() = call("beginSendSession")
    fun cancelSend(id: String) { call("cancelSendSession", id) }
    suspend fun record(id: String) = withContext(worker) { JSONObject(client.getHistoryItem(id)).entry() }

    suspend fun foreground(visible: Boolean) = withContext(worker) {
        if (initialized) call("foreground", visible)
    }

    suspend fun focusGained() = withContext(worker) {
        if (active && focused && initialized && !sharing) {
            call("foregroundFocus")
            receiptChanges.trySend(Unit)
        }
    }

    private val attempted = mutableSetOf<String>()
    suspend fun applyLatest() = withContext(worker) {
        if (!active || !focused || !initialized || BuildConfig.LAB || sharing) return@withContext
        if (!JSONObject(client.nativeSyncStatus).getBoolean("auto_apply_received")) return@withContext
        if (JSONObject(client.capabilities).optJSONObject("effective")?.optString("apply") != "available") return@withContext
        val items = JSONArray(client.listReceived())
        val ids = mutableSetOf<String>()
        var latest: JSONObject? = null
        for (i in 0 until items.length()) {
            val item = items.getJSONObject(i)
            ids.add(item.getString("receipt_id"))
            if (latest == null && !item.optBoolean("auto_apply_superseded")) latest = item
        }
        attempted.retainAll(ids)
        if (latest?.optString("apply_state") != "available") return@withContext
        val id = latest.getString("receipt_id")
        if (active && focused && !sharing && attempted.add(id)) call("applyReceivedToClipboard", id, true)
    }

    private val inbox by lazy { IncomingShare(app) }

    // A slow stream provider must not block lifecycle messages on the Binder queue.
    private val shareIO = Dispatchers.IO.limitedParallelism(1)

    suspend fun stageShare(intent: Intent): Boolean = withContext(shareIO) {
        check(!BuildConfig.LAB)
        call("beginIncomingShare")
        try {
            inbox.stage(intent)
        } finally {
            call("finishIncomingShare")
        }
    }

    private fun stagedIds(): List<String> {
        val ids = JSONArray(inbox.list())
        return List(ids.length()) { ids.getString(it) }
    }

    suspend fun prepareShares() = withContext(worker) {
        if (stagedIds().isNotEmpty()) sharing = true
        if (sharing) call("setShareSessionActive", true)
    }

    suspend fun releaseShare() = withContext(worker) {
        if (!sharing) call("setShareSessionActive", false)
    }

    suspend fun pendingShares() = withContext(worker) { stagedIds() }

    suspend fun importShare(id: String) = withContext(worker) {
        check(active && initialized && sharing && !BuildConfig.LAB)
        val dir = requireNotNull(inbox.item(id))
        // An empty device argument selects LocalOnly. The UUID is also the durable request key.
        val result = JSONObject(client.commitSharedItem(dir.path, ""))
        val historyId = result.optString("history_id")
        if (historyId.isBlank()) {
            inbox.remove(id)
            error("No history retained")
        }
        val row = JSONObject(client.getHistoryItem(historyId)).entry()
        inbox.remove(id)
        row
    }

    suspend fun open() = withContext(worker) {
        if (initialized) return@withContext
        if (BuildConfig.LAB) {
            check(Build.HARDWARE.startsWith("ranchu") || Build.HARDWARE.startsWith("goldfish"))
            val marker = app.filesDir.resolve("home-p0")
            check(marker.exists() || (!home.exists() && marker.createNewFile()))
            call("setAutomaticCapture", false)
            call("setAutoApplyReceived", false)
        } else {
            call("nativeClipboardDefaults")
        }
        call("initialize", home.canonicalPath, app.cacheDir.resolve("unic-cache").canonicalPath, null, null)
        initialized = true
    }

    suspend fun populate() = withContext(worker) {
        check(BuildConfig.LAB && pageData(Filters(), "").rows.isEmpty())
        val result = app.contentResolver.call("${app.packageName}.p0.samples", "populate", null, null)
        check(result?.getInt("count") == 200)
    }

    suspend fun page(filters: Filters, cursor: String) = withContext(worker) {
        pageData(filters, cursor)
    }

    suspend fun count(filters: Filters) = withContext(worker) {
        val request = JSONObject().put("queries", JSONArray().put(filters.query()))
        JSONObject(client.countHistorySearches(null, request.toString())).getJSONArray("counts").getInt(0)
    }

    suspend fun tags() = withContext(worker) {
        val tags = JSONArray(client.listHistoryTags())
        List(tags.length()) { tags.getString(it) }
    }

    private fun pageData(filters: Filters, cursor: String): Page {
        val request = JSONObject().put("limit", 50)
        if (cursor.isNotEmpty()) request.put("cursor", cursor)
        val search = filters != Filters()
        val answer = if (search) {
            JSONObject(client.searchHistory(null, request.put("query", filters.query()).toString()))
        } else JSONObject(client.listHistory(request.toString()))
        fun rows(page: JSONObject): List<Entry> {
            val array = page.optJSONArray(if (search) "hits" else "items") ?: return emptyList()
            return List(array.length()) {
                val row = array.getJSONObject(it)
                (if (search) row.getJSONObject("item") else row).entry()
            }
        }
        val items = rows(answer)
        // As in Expo, only prepend pins from the same history snapshot on the unfiltered first page.
        val pins = if (!search && cursor.isEmpty() && items.isNotEmpty()) {
            request.put("filter", JSONObject().put("tags", JSONArray().put("pinned")))
            val pinned = JSONObject(client.listHistory(request.toString()))
            if (pinned.getString("history_revision") == answer.getString("history_revision")) rows(pinned)
            else emptyList()
        } else emptyList()
        return Page(if (pins.isEmpty()) items else mergePage(pins, items), answer.optString("next_cursor"),
            answer.optString("history_revision"))
    }

    suspend fun preview(row: Entry, thumbnail: Layout?): Preview {
        val key = row.previewId
        // A hit only reads the in-memory LRU. Never queue it behind a slow decode.
        previews.cached(key, thumbnail)?.let { return it }
        return withContext(previewWorker) {
            fun read(): Preview {
                return if (row.file || row.image) {
                    val files = if (row.file && row.available) JSONArray(client.historyFileMetadata(row.id)) else null
                    val part = files?.optJSONObject(0)
                    val name = if (row.file) part?.optString("name").orEmpty().ifBlank { app.getString(R.string.file) }
                        else ""
                    if (thumbnail == Layout.Compact || (row.file && (files?.length() != 1 ||
                            !supportsFilePreview(name, part?.optString("mime").orEmpty())))) {
                        return Preview(name)
                    }
                    try {
                        ensureActive()
                        val expected = if (row.file) systemPreviewMime(name) else null
                        fun decode(file: File): Bitmap {
                            ensureActive()
                            if (thumbnail == null && !row.file) return checkNotNull(BitmapFactory.decodeFile(file.path))
                            return decodeThumbnail(file, thumbnail ?: Layout.Grid, app.resources.displayMetrics.density,
                                detail = thumbnail == null, expectedMime = expected)
                        }
                        val bitmap = if (expected != null) client.withPreviewSource(app, row.id, ::decode)
                            else decode(File(JSONObject(client.exportHistoryImagePreview(row.id)).getString("path")))
                        ensureActive()
                        if (thumbnail != null || row.file) bitmap.prepareToDraw()
                        Preview(name, bitmap)
                    } catch (error: Exception) {
                        ensureActive()
                        if (!row.file) throw error
                        Preview(name)
                    }
                } else {
                    Preview(JSONObject(client.readHistoryTextPreview(row.id, 512)).getString("text"))
                }
            }
            // The store owns visible grid thumbnails until their last observer leaves.
            if (thumbnail == Layout.Grid) read() else previews.getOrLoad(key, thumbnail, ::read)
        }
    }

    suspend fun fullText(row: Entry) = withContext(worker) {
        val result = JSONObject(client.readHistoryFullText(row.id, 2097152))
        check(!result.optBoolean("truncated"))
        result.optString("text").ifEmpty { result.optString("html") }
    }

    suspend fun setTag(row: Entry, value: String, present: Boolean) = withContext(worker) {
        check(active && initialized)
        val tags = if (present) row.tags + value else row.tags - value
        val request = JSONObject().put("id", row.id).put("expected_revision", row.revision)
            .put("tags", JSONArray(tags.distinct()))
        JSONObject(client.updateHistoryItem(request.toString())).entry()
    }

    suspend fun openReports() = withContext(worker) {
        check(active && initialized)
        call("openReports", home.canonicalPath)
    }

    suspend fun closeReports(id: String) = withContext(Dispatchers.IO) { call("closeReports", id) }

    suspend fun reportAction(id: String, command: String, index: Int) = withContext(Dispatchers.IO) {
        check(active && initialized)
        JSONObject(call("reportAction", id, command, index))
    }

    suspend fun diagnosticArchive() = withContext(worker) {
        check(active && initialized)
        val meta = JSONObject().put("app_version", BuildConfig.VERSION_NAME).put("app_build", BuildConfig.VERSION_CODE.toString())
            .put("platform", "android").put("bundle_id", app.packageName).put("os_version", Build.VERSION.RELEASE)
        val file = JSONObject(client.exportDiagnosticArchive(meta.toString()))
        val part = ExportPart(File(file.getString("path")), file.getString("file_name"), "application/zip")
        shareIntent(app, "", listOf(part))
    }

    suspend fun copyPlain(text: String, expiresAt: Long? = null, hasFocus: () -> Boolean = { focused }) {
        check(text.isNotEmpty() && active && hasFocus())
        withContext(worker) { call("markSelfAppliedText", text) }
        check(active && hasFocus())
        val clip = ClipData.newPlainText("Unic", text)
        if (expiresAt != null) {
            check(System.currentTimeMillis() < expiresAt)
            clip.description.extras = android.os.PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
        }
        app.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
    }

    suspend fun share(rows: List<Entry>): Intent = withContext(worker) {
        check(active && rows.isNotEmpty())
        val text = rows.filter { it.text }.map { fullText(it) }.filter { it.isNotEmpty() }.joinToString("\n\n")
        val files = rows.filterNot { it.text }.flatMap { row ->
            check(active)
            exportParts(client, row)
        }
        shareIntent(app, text, files)
    }

    suspend fun save(row: Entry) = withContext(worker) {
        check(active && !row.text)
        saveMedia(app, exportParts(client, row).single(), row.image)
    }

    suspend fun copy(row: Entry) = withContext(worker) {
        check(ui.hasWindowFocus())
        JSONObject(call("applyHistoryToClipboard", row.id)).getBoolean("applied")
    }

    suspend fun delete(row: Entry) = withContext(worker) {
        check(active && initialized)
        client.deleteHistoryItem(row.id, row.revision)
        previews.remove(row.previewId)
    }

    // Final Binder detach must finish off the UI thread even after the screen scope is cancelled.
    suspend fun close() = withContext(worker) { bridge.close() }
}
