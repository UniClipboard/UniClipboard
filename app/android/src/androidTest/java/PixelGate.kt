package app.uniclipboard.engine

import android.graphics.Bitmap
import android.graphics.Rect
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import kotlin.math.abs

/** Only synthetic test surfaces. Never serialize labels, device ids or clipboard contents. */
internal enum class Law {
    Continuity, Authenticity, Refresh, Locality, Idempotency, Motion, Geometry, Identity
}

internal data class Anchor(val id: Int, val bounds: Rect, val value: Boolean? = null, val enabled: Boolean = true)
internal data class Shot(val image: Bitmap, val anchors: List<Anchor> = emptyList())

internal class Violation(val law: Law, detail: String) : AssertionError("$law $detail")

internal object PixelGate {
    fun requireRule(law: Law, valid: Boolean, detail: String) {
        if (!valid) throw Violation(law, detail)
    }

    fun requireContent(region: Bitmap) {
        val row = IntArray(region.width)
        val background = region.getPixel(0, 0)
        for (y in 0 until region.height) {
            region.getPixels(row, 0, row.size, 0, y, row.size, 1)
            if (row.any { it != background }) return
        }
        throw Violation(Law.Continuity, "empty transition frame")
    }

    fun authentic(expected: Boolean?, shown: Boolean?) {
        requireRule(Law.Authenticity, expected == shown, "unknown or incorrect switch state")
    }

    fun repeated(readCount: Int, subscriptionChanges: Int) {
        requireRule(Law.Idempotency, readCount == 0, "redundant refresh")
        requireRule(Law.Identity, subscriptionChanges == 0, "observer churn")
    }

    // No percentage tolerance. A single changed pixel outside the action is a failure.
    fun stable(before: Shot, after: Shot, event: Law, allowed: Rect? = null) {
        val a = before.image
        val b = after.image
        requireRule(Law.Geometry, a.width == b.width && a.height == b.height, "viewport changed")
        requireRule(Law.Continuity, before.anchors.size == after.anchors.size, "node count changed")
        before.anchors.zip(after.anchors).forEachIndexed { i, (old, new) ->
            requireRule(Law.Identity, old.id == new.id, "recreated node $i")
            requireRule(Law.Geometry, old.bounds == new.bounds, "moved node $i")
            authentic(old.value, new.value)
            requireRule(event, old.enabled == new.enabled, "changed availability $i")
        }
        if (allowed == null) {
            requireRule(event, a.sameAs(b), "pixels changed")
            return
        }
        requireRule(Law.Locality, !allowed.isEmpty && Rect(0, 0, a.width, a.height).contains(allowed) &&
            allowed.width().toLong() * allowed.height() * 2 < a.width.toLong() * a.height, "invalid action bounds")
        val left = IntArray(a.width)
        val right = IntArray(a.width)
        for (y in 0 until a.height) {
            a.getPixels(left, 0, a.width, 0, y, a.width, 1)
            b.getPixels(right, 0, a.width, 0, y, a.width, 1)
            for (x in left.indices) if (left[x] != right[x] && !allowed.contains(x, y)) {
                throw Violation(Law.Locality, "unexpected change at ($x,$y)")
            }
        }
    }

    /** Elapsed milliseconds -> position along an axis. Supports either direction. */
    fun travel(samples: List<Pair<Long, Float>>, start: Float, end: Float) {
        fun checkMotion(ok: Boolean, message: String) = requireRule(Law.Motion, ok, message)
        checkMotion(start != end && samples.size >= 8 && samples.first().first == 0L, "missing samples")
        val p = samples.map { (it.second - start) / (end - start) }
        checkMotion(abs(p.first()) <= .05f && abs(p.last() - 1f) <= .05f, "wrong endpoints")
        checkMotion(samples.zipWithNext().all { (a, b) -> b.first - a.first in 1..48 }, "sampling gap")
        checkMotion(p.zipWithNext().all { (a, b) -> b - a in -.05f..0.58f }, "jump or reversal")
        checkMotion(p.filter { it in .06f..0.94f }.distinct().size >= 3, "missing intermediate positions")
        val arrival = samples[p.indexOfFirst { it >= .95f }].first
        checkMotion(arrival in 112L..480L, "unexpected duration $arrival ms")
    }

    fun compare(scene: String, before: Shot, after: Shot, event: Law, allowed: Rect? = null) {
        try {
            stable(before, after, event, allowed)
        } catch (failure: Violation) {
            evidence(scene, before.image, after.image)
            throw Violation(failure.law, "$scene ${failure.message}")
        }
    }

    fun evidence(scene: String, a: Bitmap, b: Bitmap) {
        val dir = File(InstrumentationRegistry.getInstrumentation().targetContext.filesDir, "ui-gate/$scene")
        dir.mkdirs()
        fun save(name: String, image: Bitmap) {
            File(dir, "$name.png").outputStream().use { check(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        }
        save("before", a)
        save("after", b)
        if (a.width != b.width || a.height != b.height) return
        val diff = Bitmap.createBitmap(a.width, a.height, Bitmap.Config.ARGB_8888)
        val x = IntArray(a.width)
        val y = IntArray(a.width)
        for (row in 0 until a.height) {
            a.getPixels(x, 0, a.width, 0, row, a.width, 1)
            b.getPixels(y, 0, a.width, 0, row, a.width, 1)
            for (i in x.indices) x[i] = if (x[i] == y[i]) 0 else android.graphics.Color.MAGENTA
            diff.setPixels(x, 0, a.width, 0, row, a.width, 1)
        }
        save("diff", diff)
    }
}
