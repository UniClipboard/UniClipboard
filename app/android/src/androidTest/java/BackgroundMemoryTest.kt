package app.uniclipboard.engine

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import androidx.core.graphics.createBitmap
import androidx.core.graphics.get
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import org.junit.Assert.*
import org.junit.Test

class BackgroundMemoryTest {
    @Test fun imageVariantsHaveSeparateCacheEntriesAndDeleteTogether() {
        val cache = PreviewCache().apply { active = true }
        for (layout in listOf(null, Layout.Grid, Layout.ListView, Layout.Compact)) {
            val result = cache.getOrLoad("a:v1", layout) { Preview(layout.toString()) }
            assertEquals(layout.toString(), result.text)
        }
        cache.remove("a:v1")
        for (layout in listOf(null, Layout.Grid, Layout.ListView, Layout.Compact)) {
            assertEquals("new", cache.getOrLoad("a:v1", layout) { Preview("new") }.text)
        }
        // Five half-MiB bitmaps exceed the thumbnail budget.
        for (n in 1..5) cache.getOrLoad("row$n") { Preview(bitmap = createBitmap(512, 256)) }
        assertEquals("evicted", cache.getOrLoad("row1") { Preview("evicted") }.text)
        cache.getOrLoad("original") { Preview(bitmap = createBitmap(1024, 1024)) }
        assertNotNull(cache.getOrLoad("row5") { error("unexpected miss") }.bitmap)
    }

    @Test fun thumbnailChurnKeepsTextOnlyWithinTheSameForegroundSession() {
        val cache = PreviewCache().apply { active = true }
        val note = cache.getOrLoad("note:v1") { Preview("note") }
        for (n in 1..6) cache.getOrLoad("row$n", Layout.Grid) {
            Preview(bitmap = createBitmap(512, 256))
        }
        assertSame(note, cache.cached("note:v1", null))
        assertNull(cache.cached("note:v2", null))
        assertNull(cache.cached("row1", Layout.Grid))
        assertNotNull(cache.cached("row6", Layout.Grid))
        assertNull(cache.cached("row6", Layout.ListView))
        cache.active = false
        assertNull(cache.cached("note:v1", null))
        cache.active = true
        assertNull(cache.cached("note:v1", null))
        assertNull(cache.cached("row6", Layout.Grid))
    }

    @Test fun gridFitsTheImageAndListCropsTheCenterWithoutUpscaling() {
        val dir = InstrumentationRegistry.getInstrumentation().targetContext.cacheDir
        val file = File.createTempFile("thumbnail", ".png", dir)
        fun write(bitmap: Bitmap) {
            file.outputStream().use { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        }
        try {
            val wide = createBitmap(1024, 512)
            Canvas(wide).drawRect(260f, 0f, 764f, 512f, Paint().apply { color = Color.GREEN })
            write(wide)
            val grid = decodeThumbnail(file, Layout.Grid, 2f)
            assertEquals(384, grid.width)
            assertEquals(192, grid.height)
            assertEquals(Color.TRANSPARENT, grid[5, 5])
            val icon = decodeThumbnail(file, Layout.ListView, 2f)
            assertEquals(104, icon.width)
            assertEquals(104, icon.height)
            assertEquals(Color.GREEN, icon[8, 8])
            write(createBitmap(24, 48))
            val small = decodeThumbnail(file, Layout.Grid, 2f)
            assertEquals(24, small.width)
            assertEquals(48, small.height)
        } finally {
            file.delete()
        }
    }

    @Test fun onlyCompletedOperationsAllowHeapRelease() {
        assertTrue(allOperationsDone("[]"))
        assertTrue(allOperationsDone("""[{"phase":"completed"},{"phase":"succeeded"},{"phase":"failed"}]"""))
        for (phase in listOf("sending", "receiving", "unknown")) {
            assertFalse(allOperationsDone("""[{"phase":"completed"},{"phase":"$phase"}]"""))
        }
    }

    @Test fun stopDropsCachedEntriesAndRejectsLateLoadsAcrossResume() {
        val cache = PreviewCache()
        cache.active = true
        val first = cache.getOrLoad("one") { Preview("first") }
        assertSame(first, cache.getOrLoad("one") { error("cache miss") })
        val late = cache.getOrLoad("two") {
            cache.active = false
            cache.getOrLoad("one") { Preview("background") }
            cache.active = true
            Preview("late")
        }
        assertEquals("late", late.text)
        assertEquals("fresh", cache.getOrLoad("one") { Preview("fresh") }.text)
        assertEquals("current", cache.getOrLoad("two") { Preview("current") }.text)
    }

    @Test fun fileDecoderChecksFormatBoundsAndRemovesTemporarySource() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        lateinit var staged: File
        val client = AndroidEngineClient { method, args ->
            check(method == "stagePreviewSource")
            staged = File(context.cacheDir, "preview-${args.getString(1)}.tmp")
            staged.outputStream().use {
                val webp = if (android.os.Build.VERSION.SDK_INT >= 30) Bitmap.CompressFormat.WEBP_LOSSLESS
                    else @Suppress("DEPRECATION") Bitmap.CompressFormat.WEBP
                check(createBitmap(1200, 600).compress(webp, 100, it))
            }
            ""
        }
        val mime = systemPreviewMime("Picture.WeBp")
        assertEquals("image/webp", mime)
        val preview = client.withPreviewSource(context, "demo") {
            decodeThumbnail(it, Layout.Grid, 1f, detail = true, expectedMime = mime)
        }
        assertEquals(1024, preview.width)
        assertFalse(staged.exists())
        assertTrue(runCatching {
            client.withPreviewSource(context, "demo") {
                decodeThumbnail(it, Layout.Grid, 1f, expectedMime = "image/gif")
            }
        }.isFailure)
        assertFalse(staged.exists())
    }
}
