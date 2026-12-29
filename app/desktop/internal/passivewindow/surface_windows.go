package passivewindow

import (
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi    = windows.NewLazySystemDLL("gdi32.dll")
)

// OpenLayered uses physical screen pixels and a top-down DIB.
func OpenLayered(x, y, width, height int32) *Surface {
	if width <= 0 || height <= 0 {
		return nil
	}
	type point struct{ x, y int32 }
	origin := point{x, y}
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
		uintptr(unsafe.Pointer(class)), 0, popup, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, 0, 0)
	if hwnd == 0 {
		return nil
	}
	dc, _, _ := gdi.NewProc("CreateCompatibleDC").Call(0)
	// BITMAPINFOHEADER for premultiplied BGRA, BI_RGB, top-down rows.
	info := [10]uint32{40, uint32(width), uint32(-height), 1 | 32<<16}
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
	size, source := point{width, height}, point{}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER with AC_SRC_ALPHA
	shown := false
	w, h := int(width), int(height)
	return &Surface{
		Frame: &image.RGBA{Pix: unsafe.Slice(bits, w*h*4), Stride: w * 4, Rect: image.Rect(0, 0, w, h)},
		Move: func(x, y int) {
			origin = point{int32(x), int32(y)}
			_, _, _ = user32.NewProc("SetWindowPos").Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x0015) // NOSIZE | NOZORDER | NOACTIVATE
		},
		Present: func() {
			result, _, _ := update.Call(hwnd, 0, uintptr(unsafe.Pointer(&origin)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&source)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
			if result != 0 && !shown {
				_, _, _ = user32.NewProc("ShowWindow").Call(hwnd, windows.SW_SHOWNOACTIVATE)
				shown = true
			}
		},
		Close: closeWindow,
	}
}
