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
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.time.LocalDate
import java.time.ZoneId

internal data class Entry(val id: String, val image: Boolean, val time: Long, val bytes: Long, val revision: String,
                          val tags: List<String>) {
    val pinned get() = "pinned" in tags
    val pinLabel get() = if (pinned) "取消置顶" else "置顶"
}

internal val reservedTags = setOf("favorite", "starred", "pinned")
internal fun canAddTag(value: String, tags: List<String>) =
    value.isNotBlank() && value.codePointCount(0, value.length) <= 64 && value !in reservedTags && value !in tags

internal fun mergePage(head: List<Entry>, page: List<Entry>) = (head + page).distinctBy { it.id }

private fun JSONObject.entry(): Entry {
    val image = getString("kind") == "image" ||
        optJSONArray("parts")?.optJSONObject(0)?.optString("mime")?.startsWith("image/") == true
    val tags = optJSONArray("tags") ?: JSONArray()
    return Entry(getString("id"), image, getLong("created_at_ms"), getLong("total_bytes"),
        getString("revision"), List(tags.length()) { tags.getString(it) })
}
internal data class Page(val rows: List<Entry>, val next: String)
internal data class Preview(val text: String = "", val bitmap: Bitmap? = null)
internal data class Filters(
    val term: String = "", val kind: String = "", val date: String = "",
    val source: String = "", val tag: String = ""
) {
    fun query(): JSONObject {
        val query = JSONObject()
        if (term.isNotBlank()) query.put("text_terms", JSONArray(term.trim().split(Regex("\\s+"))))
        val type = when (kind) {
            "图片" -> "image"
            "文本", "链接" -> "text"
            "文件", "归档" -> "files"
            else -> null
        }
        if (type != null) query.put("types", JSONArray().put(type))
        // The fixture has only local text, links and PNGs with built-in tags.
        val tags = listOf(tag, when (kind) {
            "链接" -> "builtin:link"
            "文本" -> "builtin:text"
            else -> ""
        }).filter { it.isNotBlank() }.distinct()
        if (tags.isNotEmpty()) query.put("tags", JSONArray(tags))
        if (date.isNotEmpty()) {
            val today = LocalDate.now()
            fun start(day: LocalDate) = day.atStartOfDay(ZoneId.systemDefault()).toInstant().toEpochMilli()
            val days = when (date) { "昨天" -> 1L; "近 7 天" -> 6L; else -> 0L }
            query.put("created_from_ms", start(today.minusDays(days)))
            query.put("created_before_ms", start(if (date == "昨天") today else today.plusDays(1)))
        }
        if (source.isNotBlank()) {
            val kind = if (source == "本机") "local" else "external"
            query.put("sources", JSONArray().put(JSONObject().put("kind", kind)))
        }
        return query
    }
}

internal class History(private val app: Context) {
    @Volatile var active = false
    @Volatile var focused = false
    private var initialized = false
    // This isolated profile has no automatic capture or remote writers. Refresh on resume.
    private val ui = object : IEngineUi.Stub() {
        override fun hasWindowFocus() = active && focused
        override fun event(value: String?) = Unit
        override fun resync(reason: String?) = Unit
        override fun backgroundChanged(reason: String?) = Unit
        override fun migrationProgress(stage: String?, processed: Long, total: Long) = Unit
    }
    private val bridge = EngineBridgeConnection(app, ui, { active }, { false }, {})
    private val client = AndroidEngineClient(bridge::call)
    private val worker = Dispatchers.IO.limitedParallelism(1)
    private val previews = LruCache<String, Preview>(48)

    private fun call(method: String, vararg args: Any?) = bridge.call(method, bridgeArgs(*args))

    suspend fun foreground(visible: Boolean) = withContext(worker) {
        if (initialized) call("foreground", visible)
    }

    suspend fun open() = withContext(worker) {
        // Never initialize an existing Expo profile or a physical device.
        check(Build.HARDWARE.startsWith("ranchu") || Build.HARDWARE.startsWith("goldfish"))
        val home = app.filesDir.resolve("unic-v2")
        val marker = app.filesDir.resolve("home-p0")
        check(marker.exists() || (!home.exists() && marker.createNewFile()))
        call("setAutomaticCapture", false)
        call("setAutoApplyReceived", false)
        call("initialize", home.canonicalPath, app.cacheDir.resolve("unic-cache").canonicalPath, null, null)
        initialized = true
    }

    suspend fun populate() = withContext(worker) {
        check(pageData(Filters(), "").rows.isEmpty())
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
        return Page(if (pins.isEmpty()) items else mergePage(pins, items), answer.optString("next_cursor"))
    }

    suspend fun preview(row: Entry): Preview = withContext(worker) {
        previews.get(row.id) ?: (if (row.image) {
            val file = JSONObject(client.exportHistoryImagePreview(row.id)).getString("path")
            Preview(bitmap = checkNotNull(BitmapFactory.decodeFile(file)))
        } else {
            Preview(JSONObject(client.readHistoryTextPreview(row.id, 512)).getString("text"))
        }).also { previews.put(row.id, it) }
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

    suspend fun copyPlain(text: String) {
        check(text.isNotEmpty() && ui.hasWindowFocus())
        withContext(worker) { call("markSelfAppliedText", text) }
        check(ui.hasWindowFocus())
        app.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("Unic", text))
    }

    suspend fun share(rows: List<Entry>): Intent = withContext(worker) {
        check(active && rows.isNotEmpty())
        val text = rows.filterNot { it.image }.map { fullText(it) }.filter { it.isNotEmpty() }.joinToString("\n\n")
        val files = rows.filter { it.image }.flatMap { row ->
            check(active)
            exportImages(client, row)
        }
        shareIntent(app, text, files)
    }

    suspend fun save(row: Entry) = withContext(worker) {
        check(active && row.image)
        saveImage(app, exportImages(client, row).single())
    }

    suspend fun copy(row: Entry) = withContext(worker) {
        check(ui.hasWindowFocus())
        JSONObject(call("applyHistoryToClipboard", row.id)).getBoolean("applied")
    }

    suspend fun delete(row: Entry) = withContext(worker) {
        check(active && initialized)
        client.deleteHistoryItem(row.id, row.revision)
        previews.remove(row.id)
    }

    suspend fun close() = withContext(worker) { bridge.close() }
}
