package quickpanel

import (
	"image"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var gdi = windows.NewLazySystemDLL("gdi32.dll")

// OpenHoldSurface uses one top-down DIB for the duration of a press.
// WS_EX_TRANSPARENT passes mouse events through the entire layered window.
func (*windowsPlatform) OpenHoldSurface() *HoldSurface {
	var cursor winPoint
	if ok, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&cursor))); ok == 0 {
		return nil
	}
	area := winRect{Left: cursor.X, Top: cursor.Y, Right: cursor.X + 1, Bottom: cursor.Y + 1}
	mon, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&area)), monitorDefaultToNearest)
	var monitor winMonitorInfo
	monitor.Size = uint32(unsafe.Sizeof(monitor))
	if result, _, _ := getMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&monitor))); result == 0 {
		return nil
	}
	// Compute placement relative to this monitor's physical work origin.
	dpi := monitorDPIForRect(area.toRect())
	toDIP := func(v int32) int { return scaledInt(int(v), 96, dpi) }
	scale := func(v int) int32 { return int32(math.Round(float64(v) * float64(dpi) / 96)) }
	w := monitor.Work
	x, y := holdPosition(Point{toDIP(cursor.X - w.Left), toDIP(cursor.Y - w.Top)}, Rect{Width: toDIP(w.Right - w.Left), Height: toDIP(w.Bottom - w.Top)})
	origin := winPoint{w.Left + scale(x), w.Top + scale(y)}
	pixels := scale(HoldRingSize)
	const (
		popup       = 0x80000000
		layered     = 0x80000
		transparent = 0x20
		toolWindow  = 0x80
		noActivate  = 0x08000000
		topmost     = 0x8
		ulwAlpha    = 2
	)
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, _ := user32.NewProc("CreateWindowExW").Call(layered|transparent|toolWindow|noActivate|topmost,
		uintptr(unsafe.Pointer(class)), 0, popup, uintptr(origin.X), uintptr(origin.Y), uintptr(pixels), uintptr(pixels), 0, 0, 0, 0)
	if hwnd == 0 {
		return nil
	}
	dc, _, _ := gdi.NewProc("CreateCompatibleDC").Call(0)
	// BITMAPINFOHEADER for premultiplied BGRA, BI_RGB, top-down rows.
	info := [10]uint32{40, uint32(pixels), uint32(-pixels), 1 | 32<<16}
	var bits *byte
	bitmap, _, _ := gdi.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	selectObject := gdi.NewProc("SelectObject")
	var previous uintptr
	closeWindow := func() {
		_, _, _ = user32.NewProc("DestroyWindow").Call(hwnd)
		if previous != 0 {
			_, _, _ = selectObject.Call(dc, previous)
		}
		_, _, _ = gdi.NewProc("DeleteObject").Call(bitmap)
		_, _, _ = gdi.NewProc("DeleteDC").Call(dc)
	}
	if dc == 0 || bitmap == 0 || bits == nil {
		closeWindow()
		return nil
	}
	if previous, _, _ = selectObject.Call(dc, bitmap); previous == 0 {
		closeWindow()
		return nil
	}
	update := user32.NewProc("UpdateLayeredWindow")
	size, source := winPoint{pixels, pixels}, winPoint{}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER with AC_SRC_ALPHA
	shown := false
	n := int(pixels)
	return &HoldSurface{
		Frame: &image.RGBA{Pix: unsafe.Slice(bits, n*n*4), Stride: n * 4, Rect: image.Rect(0, 0, n, n)},
		Present: func() {
			result, _, _ := update.Call(hwnd, 0, uintptr(unsafe.Pointer(&origin)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
			if result != 0 && !shown {
				_, _, _ = showWindow.Call(hwnd, windows.SW_SHOWNOACTIVATE)
				shown = true
			}
		},
		Close: closeWindow,
	}
}
