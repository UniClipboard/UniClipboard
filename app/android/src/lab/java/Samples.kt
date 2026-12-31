package app.uniclipboard.engine

import android.content.ContentProvider
import android.content.ContentValues
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.net.Uri
import android.os.Bundle
import androidx.core.graphics.createBitmap
import org.json.JSONObject

// Runs only in :sync, after explicit selection on an empty emulator profile.
class Samples : ContentProvider() {
    override fun onCreate() = true
    override fun query(uri: Uri, columns: Array<out String>?, where: String?, args: Array<out String>?, order: String?) = null
    override fun getType(uri: Uri) = null
    override fun insert(uri: Uri, values: ContentValues?) = null
    override fun delete(uri: Uri, where: String?, args: Array<out String>?) = 0
    override fun update(uri: Uri, values: ContentValues?, where: String?, args: Array<out String>?) = 0

    @Synchronized
    override fun call(method: String, arg: String?, extras: Bundle?): Bundle {
        val app = checkNotNull(context)
        check(method == "populate" && app.filesDir.resolve("home-p0").exists())
        val engine = checkNotNull(UnicEngineHost.engine)
        val notes = listOf(
            "周末徒步计划\n沿湖边步道向北，去看山顶的日落。",
            "Meeting notes\nReview the Android home screen and search experience.",
            "https://developer.android.com/jetpack/compose",
            "旅行清单\n相机、充电器、手帐、折叠伞和耳机。",
            "Color palette\nIris · Apricot · Sea glass",
            "阅读笔记\n好的设计让信息自然地出现在需要它的地方。",
            "浅烘焙手冲\n咖啡粉 15 g，水温 92°C，分三段注水。",
            "val history = engine.listHistory(query)"
        )
        for (index in 199 downTo 0) {
            val handle = if (index % 5 == 1) {
                val image = app.cacheDir.resolve("p0-sample.png")
                image.outputStream().use { landscape(index).compress(Bitmap.CompressFormat.PNG, 100, it) }
                try {
                    val source = AndroidContentFileOpener(app, Uri.fromFile(image), image.length(), "sample-$index")
                    engine.importRepresentationSource("image/png", "", 1048576L, source)
                } finally {
                    image.delete()
                }
            } else {
                val note = notes[(index - (index + 3) / 5) % notes.size]
                val text = if (index < 10) note else "$note · $index"
                engine.importText(text, "", "p0-$index")
            }
            val lease = JSONObject(handle).getString("lease_id")
            try {
                engine.commitContent(null, JSONObject().put("request_id", "p0-$index")
                    .put("lease_id", lease).put("local_only", true).toString())
            } finally {
                engine.releaseContent(lease)
            }
        }
        return Bundle().apply { putInt("count", 200) }
    }

    private fun landscape(index: Int): Bitmap {
        val image = createBitmap(480, 350)
        val canvas = Canvas(image)
        val brush = Paint(Paint.ANTI_ALIAS_FLAG)
        val hue = (index * 29 + 190) % 360
        fun paint(offset: Int, saturation: Float, light: Float): Paint {
            brush.color = Color.HSVToColor(floatArrayOf(((hue + offset) % 360).toFloat(), saturation, light))
            return brush
        }
        canvas.drawColor(paint(0, .18f, 1f).color)
        canvas.drawCircle(335f - index, 108f, 61f, paint(171, .51f, 1f))
        canvas.drawCircle(70f, 472f, 335f, paint(10, .34f, .93f))
        canvas.drawCircle(420f, 510f, 339f, paint(33, .57f, .80f))
        canvas.drawCircle(180f, 690f, 425f, paint(5, .61f, .52f))
        return image
    }
}
