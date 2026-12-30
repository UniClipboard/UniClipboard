package app.uniclipboard.engine

import android.content.ClipData
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.MediaStore
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File

internal data class ExportImage(val source: File, val name: String, val mime: String)

// Use the SDK's short-lived export copies for the Sharesheet. Preview paths and
// leased save descriptors are not suitable for readers outside our process.
internal fun exportImages(client: AndroidEngineClient, row: Entry): List<ExportImage> {
    val export = JSONObject(client.stageHistoryExport(row.id, true))
    val files = export.getJSONArray("files")
    check(files.length() > 0)
    return List(files.length()) { i ->
        val file = files.getJSONObject(i)
        ExportImage(File(file.getString("path")), file.getString("name"), file.getString("mime"))
    }
}

internal fun shareIntent(context: Context, text: String, images: List<ExportImage> = emptyList()): Intent {
    require(text.isNotEmpty() || images.isNotEmpty())
    val uris = ArrayList(images.map { file ->
        FileProvider.getUriForFile(context, "${context.packageName}.unic.fileprovider", file.source)
    })
    val send = Intent(if (uris.size > 1) Intent.ACTION_SEND_MULTIPLE else Intent.ACTION_SEND).apply {
        type = when {
            images.isEmpty() -> "text/plain"
            images.all { it.mime == images.first().mime } -> images.first().mime
            else -> "image/*"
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

internal fun saveImage(context: Context, image: ExportImage) {
    require(image.mime.startsWith("image/"))
    val resolver = context.contentResolver
    val values = ContentValues().apply {
        put(MediaStore.MediaColumns.DISPLAY_NAME, image.name)
        put(MediaStore.MediaColumns.MIME_TYPE, image.mime)
        put(MediaStore.MediaColumns.RELATIVE_PATH, "Pictures/UniClipboard")
        put(MediaStore.MediaColumns.IS_PENDING, 1)
    }
    val uri = checkNotNull(resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values))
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
    val url = Uri.parse(text.trim())
    require(url.scheme?.lowercase() in listOf("http", "https") && !url.host.isNullOrBlank() &&
        url.userInfo == null && !url.toString().any(Char::isWhitespace))
    return Intent(Intent.ACTION_VIEW, url)
}
