package app.uniclipboard.engine

import android.content.ClipData
import android.os.Build
import android.os.PersistableBundle
import java.security.MessageDigest
import java.util.UUID

internal const val EMPTY_CLIPBOARD_VERSION = "empty"
internal const val CLIPBOARD_WRITE_CONFLICT = "conflict"
private const val CLIPBOARD_WRITE_ID = "app.uniclipboard.engine.CLIPBOARD_WRITE_ID"

// Callers distinguish a readable empty clipboard from a denied or failed read.
internal fun androidClipboardVersion(clip: ClipData?): String? {
  if (clip == null || clip.itemCount == 0) return EMPTY_CLIPBOARD_VERSION
  // Android 7 supplies the clip payload and write extras but has no copy timestamp.
  val timestamp = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) clip.description.timestamp else 0L
  val fields = buildString {
    fun field(value: CharSequence?) {
      append(value?.length ?: -1).append(':').append(value ?: "")
    }
    field(clip.description.label)
    field(clip.description.extras?.getString(CLIPBOARD_WRITE_ID))
    append(clip.description.mimeTypeCount).append(':')
    for (index in 0 until clip.description.mimeTypeCount) {
      field(clip.description.getMimeType(index))
    }
    for (index in 0 until clip.itemCount) {
      val item = clip.getItemAt(index)
      field(item.text)
      field(item.htmlText)
      field(item.uri?.toString())
      field(item.intent?.toUri(0))
    }
  }
  val version = "$timestamp:${clip.itemCount}:${sha256Hex(fields.toByteArray(Charsets.UTF_8))}"
  val marker = clip.description.extras?.getString(CLIPBOARD_WRITE_ID)
  return if (marker != null && marker.length == 36 && runCatching { UUID.fromString(marker) }.isSuccess) {
    "$version:$marker"
  } else version
}

internal fun imageCopyId(version: String): String {
  val generation = sha256Hex(version.toByteArray(Charsets.UTF_8))
  val marker = version.substringAfterLast(':')
  return if (marker.length == 36) "unic-image-write:$marker:$generation" else "android-image:$generation"
}

internal fun ClipData.markClipboardWrite(): String {
  val writeId = UUID.randomUUID().toString()
  if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
    description.extras = (description.extras ?: PersistableBundle()).apply {
      putString(CLIPBOARD_WRITE_ID, writeId)
    }
  }
  return writeId
}

internal fun verifiedClipboardWriteVersion(clip: ClipData?, writeId: String): String? {
  if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return null
  if (clip?.description?.extras?.getString(CLIPBOARD_WRITE_ID) != writeId) return null
  return androidClipboardVersion(clip)
}

internal fun sha256Hex(bytes: ByteArray): String {
  val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
  val hex = StringBuilder(digest.size * 2)
  for (byte in digest) {
    hex.append(String.format("%02x", byte))
  }
  return hex.toString()
}
