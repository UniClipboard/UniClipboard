package app.uniclipboard.engine

import android.content.Context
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

internal data class Entry(val id: String, val image: Boolean, val time: Long, val bytes: Long, val revision: String)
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
        val array = answer.optJSONArray(if (search) "hits" else "items") ?: JSONArray()
        val rows = List(array.length()) {
            val row = array.getJSONObject(it)
            val item = if (search) row.getJSONObject("item") else row
            val image = item.getString("kind") == "image" ||
                item.optJSONArray("parts")?.optJSONObject(0)?.optString("mime")?.startsWith("image/") == true
            Entry(item.getString("id"), image, item.getLong("created_at_ms"), item.getLong("total_bytes"), item.getString("revision"))
        }
        return Page(rows, answer.optString("next_cursor"))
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
        JSONObject(client.readHistoryFullText(row.id, 2097152)).getString("text")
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
