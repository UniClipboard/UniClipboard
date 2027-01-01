package app.uniclipboard.engine

import android.graphics.Bitmap
import android.graphics.Rect
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Test

class GateFaultTest {
    private val box = Rect(2, 2, 5, 5)
    private val anchor = Anchor(1, box, true)
    private val image = Bitmap.createBitmap(16, 16, Bitmap.Config.ARGB_8888).apply { eraseColor(-1) }
    private val base = Shot(image, listOf(anchor))
    private val valid = (0..12).map { it * 32L to it / 12f }

    @Test fun everyCounterexampleMustFailItsOwnLaw() {
        val cases = InstrumentationRegistry.getInstrumentation().context.assets
            .open("designspec/counterexamples.tsv").bufferedReader().readLines().filterNot { it.startsWith("#") }
        val covered = mutableSetOf<Law>()
        val ids = mutableSetOf<String>()
        PixelGate.stable(base, base, Law.Refresh)
        PixelGate.authentic(null, null)
        PixelGate.repeated(0, 0)
        PixelGate.travel(valid, 0f, 1f)
        val inside = image.copy(Bitmap.Config.ARGB_8888, true).apply { setPixel(3, 3, -2) }
        PixelGate.requireContent(inside)
        PixelGate.stable(base, base.copy(image = inside), Law.Locality, box)
        for (line in cases) {
            val (id, law, fault) = line.split('\t')
            check(ids.add(id))
            val expected = Law.valueOf(law)
            val caught = try {
                inject(fault)
                null
            } catch (e: Violation) { e.law }
            check(caught == expected) { "$id escaped $expected or failed for the wrong reason ($caught)" }
            covered.add(expected)
        }
        check(covered == Law.entries.toSet())
    }

    private fun inject(fault: String) {
        val changed = image.copy(Bitmap.Config.ARGB_8888, true)
        val altered = when (fault) {
            "emptyFrame" -> return PixelGate.requireContent(image)
            "read" -> return PixelGate.repeated(1, 0)
            "detach" -> return PixelGate.repeated(0, 1)
            "unknown" -> return PixelGate.authentic(null, false)
            "wrong" -> return PixelGate.authentic(true, false)
            "jump" -> return PixelGate.travel(valid.map { it.first to if (it.first < 192) 0f else 1f }, 0f, 1f)
            "gap" -> return PixelGate.travel(valid.filterNot { it.first == 64L }, 0f, 1f)
            "rush" -> return PixelGate.travel(valid.map { it.first / 4 to it.second }, 0f, 1f)
            "reverse" -> return PixelGate.travel(valid.map { if (it.first == 192L) it.first to .25f else it }, 0f, 1f)
            "drop" -> base.copy(anchors = emptyList())
            "move" -> base.copy(anchors = listOf(anchor.copy(bounds = Rect(3, 2, 6, 5))))
            "recreate" -> base.copy(anchors = listOf(anchor.copy(id = 9)))
            "dim" -> base.copy(image = changed.apply { eraseColor(0xffeeeeee.toInt()) })
            "blank" -> base.copy(image = changed.apply { eraseColor(0) })
            "black" -> base.copy(image = changed.apply { eraseColor(0xff000000.toInt()) })
            "bleed" -> base.copy(image = changed.apply { setPixel(5, 4, -2) })
            else -> error("Unknown fault $fault")
        }
        val local = fault == "black" || fault == "bleed"
        val law = if (fault == "dim") Law.Refresh else Law.Continuity
        // The first and final samples agree. Only checking endpoints would miss this.
        for (sample in listOf(base, altered, base)) PixelGate.stable(base, sample, law, if (local) box else null)
    }
}
