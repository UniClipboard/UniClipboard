package quickpanel

import (
	"math"

	"github.com/ebitengine/purego/objc"

	"github.com/uniclipboard/unic/app/desktop/internal/passivewindow"
)

// OpenHoldSurface uses a nonactivating NSPanel and one AppKit bitmap.
func (*macPlatform) OpenHoldSurface() *HoldSurface {
	cursor, work, primaryHeight, scale := macCursorScreen()
	if work.Width <= 0 || work.Height <= 0 {
		return nil
	}
	x, y := holdPosition(cursor, work)
	return (*HoldSurface)(passivewindow.OpenPanel(x, primaryHeight-y-HoldRingSize, HoldRingSize, HoldRingSize, scale))
}

// NSScreen uses a lower-left origin. Placement and accessibility use the
// top-left of the same primary display. Keep negative display origins intact.
func macCursorScreen() (cursor Point, work Rect, primaryHeight, scale int) {
	sel := objc.RegisterName
	screens := macSend(objc.ID(objc.GetClass("NSScreen")), "screens")
	count := int(macSend(screens, "count"))
	if count == 0 {
		return
	}
	first := macSend(screens, "objectAtIndex:", 0)
	primary := objc.Send[macAXRect](first, sel("frame"))
	primaryHeight = int(primary.H)
	pt := objc.Send[macAXPoint](objc.ID(objc.GetClass("NSEvent")), sel("mouseLocation"))
	cursor = Point{int(math.Floor(pt.X)), int(math.Floor(primary.H - pt.Y))}
	screen := first
	for i := range count {
		d := macSend(screens, "objectAtIndex:", i)
		f := objc.Send[macAXRect](d, sel("frame"))
		if pt.X >= f.X && pt.X < f.X+f.W && pt.Y >= f.Y && pt.Y < f.Y+f.H {
			screen = d
			break
		}
	}
	r := objc.Send[macAXRect](screen, sel("visibleFrame"))
	work = Rect{int(r.X), int(primary.H - r.Y - r.H), int(r.W), int(r.H)}
	scale = int(objc.Send[float64](screen, sel("backingScaleFactor")))
	return
}

func (*macPlatform) FeedbackBounds(w, h int) (FeedbackBounds, bool) {
	cursor, work, primaryHeight, scale := macCursorScreen()
	b, ok := feedbackBounds(cursor, work, w, h)
	b.Y = primaryHeight - b.Y - h
	b.Scale = max(1, scale)
	return b, ok
}

func (*macPlatform) OpenFeedback(b FeedbackBounds) *passivewindow.Surface {
	return passivewindow.OpenPanel(b.X, b.Y, b.Width, b.Height, b.Scale)
}

func (*macPlatform) StaticFeedback() bool {
	workspace := macSend(objc.ID(objc.GetClass("NSWorkspace")), "sharedWorkspace")
	return objc.Send[bool](workspace, objc.RegisterName("accessibilityDisplayShouldReduceMotion"))
}
