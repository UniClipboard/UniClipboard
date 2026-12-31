package quickpanel

import (
	"math"
	"unsafe"

	"github.com/uniclipboard/unic/app/desktop/internal/passivewindow"
)

// OpenHoldSurface uses one top-down DIB for the duration of a press.
// WS_EX_TRANSPARENT passes mouse events through the entire layered window.
func (*windowsPlatform) OpenHoldSurface() *HoldSurface {
	cursor, w, dpi, ok := pointerWorkArea()
	if !ok {
		return nil
	}
	// Compute placement relative to this monitor's physical work origin.

	toDIP := func(v int32) int { return scaledInt(int(v), 96, dpi) }
	scale := func(v int) int32 { return int32(math.Round(float64(v) * float64(dpi) / 96)) }

	x, y := holdPosition(Point{toDIP(cursor.X - w.Left), toDIP(cursor.Y - w.Top)}, Rect{Width: toDIP(w.Right - w.Left), Height: toDIP(w.Bottom - w.Top)})
	origin := winPoint{w.Left + scale(x), w.Top + scale(y)}
	pixels := scale(HoldRingSize)
	return (*HoldSurface)(passivewindow.OpenLayered(origin.X, origin.Y, pixels, pixels))
}

func pointerWorkArea() (winPoint, winRect, int, bool) {
	var cursor winPoint
	if ok, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&cursor))); ok == 0 {
		return winPoint{}, winRect{}, 0, false
	}
	area := winRect{Left: cursor.X, Top: cursor.Y, Right: cursor.X + 1, Bottom: cursor.Y + 1}
	mon, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&area)), monitorDefaultToNearest)
	var monitor winMonitorInfo
	monitor.Size = uint32(unsafe.Sizeof(monitor))
	if result, _, _ := getMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&monitor))); result == 0 {
		return winPoint{}, winRect{}, 0, false
	}

	return cursor, monitor.Work, monitorDPIForRect(area.toRect()), true
}

func (*windowsPlatform) FeedbackBounds(width, height int) (FeedbackBounds, bool) {
	cursor, w, dpi, ok := pointerWorkArea()
	if !ok {
		return FeedbackBounds{}, false
	}
	toDIP := func(v int32) int { return scaledInt(int(v), 96, dpi) }
	b, ok := feedbackBounds(Point{toDIP(cursor.X - w.Left), toDIP(cursor.Y - w.Top)}, Rect{Width: toDIP(w.Right - w.Left), Height: toDIP(w.Bottom - w.Top)}, width, height)
	scale := func(v int) int { return int(math.Round(float64(v) * float64(dpi) / 96)) }
	b.Rect = Rect{int(w.Left) + scale(b.X), int(w.Top) + scale(b.Y), scale(width), scale(height)}
	return b, ok
}

func (*windowsPlatform) OpenFeedback(b FeedbackBounds) *passivewindow.Surface {
	return passivewindow.OpenLayered(int32(b.X), int32(b.Y), int32(b.Width), int32(b.Height))
}

func (*windowsPlatform) StaticFeedback() bool {
	var enabled int32
	ok, _, _ := user32.NewProc("SystemParametersInfoW").Call(0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok != 0 && enabled == 0
}
