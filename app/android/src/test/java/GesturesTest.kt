package app.uniclipboard.engine

import androidx.compose.ui.unit.dp
import org.junit.Assert.*
import org.junit.Test

class GesturesTest {
    @Test fun springOvershootNeverShrinksTouchTargetOrProducesNegativePadding() {
        assertEquals(48.dp, boundedPillHeight(47.5.dp))
        assertEquals(54.dp, boundedPillHeight(54.dp))
        assertEquals(64.dp, boundedPillHeight(65.dp))
    }

    @Test fun navigationIgnoresJitter() {
        assertNull(collapseBar(false, false, -12f))
        assertNull(collapseBar(false, true, -4f))
        assertEquals(true, collapseBar(false, true, -5f))
        assertNull(collapseBar(false, true, 8f))
        assertEquals(false, collapseBar(false, true, 9f))
        assertEquals(false, collapseBar(true, false, 0f))
    }

    @Test fun releaseInsideThresholdCancelsEvenAfterCrossing() {
        for (direction in listOf(-1f, 1f)) {
            assertEquals(0f, rowOffset(24f * direction), 0f)
            assertEquals(112f * direction, rowOffset(400f * direction), 0f)
            assertEquals(if (direction > 0) SwipeAction.Copy else SwipeAction.Delete,
                swipeAction(rowOffset(184f * direction)))
            assertNull(swipeAction(rowOffset(183f * direction)))
            assertNull(swipeAction(rowOffset(0f)))
        }
    }

    @Test fun releaseUsesUpPositionInsteadOfPreviousMove() {
        assertEquals(SwipeAction.Delete, swipeAction(rowOffset(-190f)))
        assertNull(releaseAction(-170f))
        assertNull(releaseAction(170f))
        assertEquals(SwipeAction.Delete, releaseAction(-184f))
    }

    @Test fun onlyDownwardDragOrFlingDismissesPreview() {
        assertFalse(dismissPreview(71f, 799f))
        assertFalse(dismissPreview(-90f, -900f))
        assertTrue(dismissPreview(72f, 0f))
        assertTrue(dismissPreview(8f, 800f))
    }
}
