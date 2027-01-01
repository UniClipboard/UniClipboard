package app.uniclipboard.engine

import android.content.ClipData
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.provider.MediaStore
import androidx.core.content.FileProvider
import androidx.core.net.toUri
import org.json.JSONObject
import java.io.File

internal data class ExportPart(val source: File, val name: String, val mime: String)

// Use the SDK's short-lived export copies for the Sharesheet. Preview paths and
// leased save descriptors are not suitable for readers outside our process.
internal fun exportParts(client: AndroidEngineClient, row: Entry): List<ExportPart> {
    val export = JSONObject(client.stageHistoryExport(row.id, row.image))
    val files = export.getJSONArray("files")
    check(files.length() > 0)
    return List(files.length()) { i ->
        val file = files.getJSONObject(i)
        ExportPart(File(file.getString("path")), file.getString("name"), file.getString("mime"))
    }
}

internal fun shareIntent(context: Context, text: String, parts: List<ExportPart> = emptyList()): Intent {
    require(text.isNotEmpty() || parts.isNotEmpty())
    val uris = ArrayList(parts.map { file ->
        FileProvider.getUriForFile(context, "${context.packageName}.unic.fileprovider", file.source)
    })
    val send = Intent(if (uris.size > 1) Intent.ACTION_SEND_MULTIPLE else Intent.ACTION_SEND).apply {
        type = when {
            parts.isEmpty() -> "text/plain"
            parts.all { it.mime == parts.first().mime } -> parts.first().mime
            parts.all { it.mime.startsWith("image/") } -> "image/*"
            else -> "*/*"
        }
        if (text.isNotEmpty()) putExtra(Intent.EXTRA_TEXT, text)
        if (uris.isNotEmpty()) {
            if (uris.size == 1) putExtra(Intent.EXTRA_STREAM, uris.first())
            else putParcelableArrayListExtra(Intent.EXTRA_STREAM, uris)
            clipData = ClipData.newRawUri("Unic", uris.first()).also { clip ->
                uris.drop(1).forEach { clip.addItem(ClipData.Item(it)) }
            }
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
    }
    return Intent.createChooser(send, null)
}

internal fun saveMedia(context: Context, image: ExportPart, photo: Boolean) {
    if (photo) require(image.mime.startsWith("image/"))
    val resolver = context.contentResolver
    val values = ContentValues().apply {
        put(MediaStore.MediaColumns.DISPLAY_NAME, image.name)
        put(MediaStore.MediaColumns.MIME_TYPE, image.mime)
        put(MediaStore.MediaColumns.RELATIVE_PATH, if (photo) "Pictures/UniClipboard" else "Download/UniClipboard")
        put(MediaStore.MediaColumns.IS_PENDING, 1)
    }
    val collection = if (photo) MediaStore.Images.Media.EXTERNAL_CONTENT_URI else MediaStore.Downloads.EXTERNAL_CONTENT_URI
    val uri = checkNotNull(resolver.insert(collection, values))
    try {
        checkNotNull(resolver.openOutputStream(uri)).use { output ->
            image.source.inputStream().use { it.copyTo(output) }
        }
        val published = ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }
        check(resolver.update(uri, published, null, null) == 1)
    } catch (error: Exception) {
        resolver.delete(uri, null, null)
        throw error
    }
}

internal fun webIntent(text: String): Intent {
    val url = text.trim().toUri()
    require(url.scheme?.lowercase() in listOf("http", "https") && !url.host.isNullOrBlank() &&
        url.userInfo == null && !url.toString().any(Char::isWhitespace))
    return Intent(Intent.ACTION_VIEW, url)
}
