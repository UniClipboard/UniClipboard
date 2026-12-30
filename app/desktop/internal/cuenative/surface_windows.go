package cuenative

import (
	"math"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	gdi           = windows.NewLazySystemDLL("gdi32.dll")
	updateLayered = user32.NewProc("UpdateLayeredWindow")
	clipRect      = gdi.NewProc("IntersectClipRect")
	selectClip    = gdi.NewProc("SelectClipRgn")
	active        *surface
	callback      = sync.OnceValue(func() uintptr { return windows.NewCallback(cueProc) })
)

type point struct{ x, y int32 }

type platform struct {
	hwnd, defaultProc uintptr
	frame, mask       bitmap
	text              textRenderer
	origin, size      point
	scale             float64

	systemDark bool
	tracking   bool
}

func cueProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := active
	if w == nil || hwnd != w.hwnd {
		r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case 0x84: // WM_NCHITTEST
		// STATIC defaults to HTTRANSPARENT. The layered window already
		// excludes fully transparent pixels before hit testing.
		return 1 // HTCLIENT
	case 0x21: // WM_MOUSEACTIVATE
		return 3 // MA_NOACTIVATE
	case 0x200, 0x201, 0x202: // WM_MOUSEMOVE, WM_LBUTTONDOWN, WM_LBUTTONUP
		if !w.tracking {
			track := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2, hwnd: hwnd}
			track.size = uint32(unsafe.Sizeof(track))
			ok, _, _ := user32.NewProc("TrackMouseEvent").Call(uintptr(unsafe.Pointer(&track)))
			w.tracking = ok != 0
		}
		w.pointer(pointerEvent(msg-0x200), float64(int16(lp))/w.scale, float64(int16(lp>>16))/w.scale)
		return 0
	case 0x2a3: // WM_MOUSELEAVE
		w.tracking = false
		w.pointer(leave, 0, 0)
		return 0
	case 0x10: // WM_CLOSE
		w.activate(dismiss)
		return 0
	}
	result, _, _ := user32.NewProc("CallWindowProcW").Call(w.defaultProc, hwnd, msg, wp, lp)
	return result
}

func (w *surface) create() bool {
	// A premultiplied layered popup delivers mouse events only on its painted
	// pixels. Keep the transparent corners and the entire work area focus-safe.
	class, _ := windows.UTF16PtrFromString("STATIC")
	const style = 0x08000000 | 0x80 | 0x80000 | 0x8 // NOACTIVATE | TOOLWINDOW | LAYERED | TOPMOST
	w.hwnd, _, _ = user32.NewProc("CreateWindowExW").Call(style, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 0, 0, 0, 0, 0, 0, 0, 0)
	if w.hwnd == 0 {
		return false
	}
	w.defaultProc, _, _ = user32.NewProc("SetWindowLongPtrW").Call(w.hwnd, ^uintptr(3), callback())
	if w.defaultProc == 0 {
		return false
	}
	active = w

	if key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		light, _, err := key.GetIntegerValue("AppsUseLightTheme")
		w.systemDark = err == nil && light == 0
		_ = key.Close()
	}
	return true
}

func (w *surface) present(width float64, mode string) bool {
	first := w.hwnd == 0
	if first && !w.create() {
		return false
	}
	var work [4]int32
	ok, _, _ := user32.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&work)), 0)
	if ok == 0 {
		return false
	}
	dpi := uintptr(96)
	if get := user32.NewProc("GetDpiForWindow"); get.Find() == nil {
		dpi, _, _ = get.Call(w.hwnd)
	}
	scale := max(1, float64(dpi)/96)
	width = min(width, float64(work[2]-work[0])/scale)
	if width < 180 {
		return false
	}
	pixels := point{int32(math.Round(width * scale)), int32(math.Round(float64(w.frameHeight()) * scale))}
	w.origin = point{work[0] + (work[2]-work[0]-pixels.x)/2, work[3] - pixels.y - int32(48*scale)}
	if w.card != nil {
		gap := int32(20 * scale)
		w.origin.x = max(work[0], work[2]-pixels.x-gap)
		if w.card.Position == "left" {
			w.origin.x = min(work[2]-pixels.x, work[0]+gap)
		}
		w.origin.y = max(work[1], work[3]-pixels.y-gap)
	}
	if w.scale != scale || w.size != pixels {
		w.dropBitmap()
		w.countdown = false
		w.scale, w.size = scale, pixels
		if !w.allocate() {
			return false
		}
	}
	w.layout(width, mode == "dark" || mode != "light" && w.systemDark)
	if !w.draw() {
		return false
	}
	if first {
		_, _, _ = user32.NewProc("ShowWindow").Call(w.hwnd, windows.SW_SHOWNOACTIVATE)
		visible, _, _ := user32.NewProc("IsWindowVisible").Call(w.hwnd)
		return visible != 0
	}
	return true
}

func (w *surface) allocate() bool {
	if !w.frame.create(w.size) || !w.mask.create(point{2 * w.size.x, 2 * w.size.y}) {
		return false
	}
	_, _, _ = gdi.NewProc("SetTextColor").Call(w.mask.dc, 0xffffff)
	_, _, _ = gdi.NewProc("SetBkMode").Call(w.mask.dc, 1)
	_, _, _ = gdi.NewProc("SetArcDirection").Call(w.mask.dc, 2)
	return true
}

func (w *surface) draw() bool {
	from := 0
	if w.countdown {
		from = max(0, int(w.size.x)-int(math.Ceil(39*w.scale)))
		rows := min(int(w.size.y), int(math.Ceil(height*w.scale)))
		_, _, _ = clipRect.Call(w.mask.dc, uintptr(2*from), 0, uintptr(2*w.size.x), uintptr(2*rows))
		for row := range rows {
			clear(w.frame.data[row*int(w.size.x)+from : (row+1)*int(w.size.x)])
		}
	} else {
		clear(w.frame.data)
	}
	w.paint(&painter{p: &w.platform, base: true, left: from, lang: w.state.Language}, w.countdown)
	if w.countdown {
		_, _, _ = selectClip.Call(w.mask.dc, 0)
	}
	blend := [4]byte{0, 0, byte(255 * w.cardOpacity()), 1}
	zero := point{}
	result, _, _ := updateLayered.Call(w.hwnd, 0, uintptr(unsafe.Pointer(&w.origin)), uintptr(unsafe.Pointer(&w.size)),
		w.frame.dc, uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	return result != 0
}

func (w *surface) invalidateProgress() {
	w.countdown = true
	if !w.closed && !w.draw() {
		w.input.Lost()
	}
}

func (w *surface) invalidate() {
	w.countdown = false
	if w.frame.dc != 0 && w.mask.dc != 0 {
		w.draw()
	}
}

func (w *surface) dropBitmap() {
	w.text.close()
	w.frame.close()
	w.mask.close()
}

func (w *surface) close() {
	if w.hwnd != 0 {
		if w.defaultProc != 0 {
			_, _, _ = user32.NewProc("SetWindowLongPtrW").Call(w.hwnd, ^uintptr(3), w.defaultProc)
		}
		_, _, _ = user32.NewProc("DestroyWindow").Call(w.hwnd)
	}
	if active == w {
		active = nil
	}
	w.dropBitmap()
	w.platform = platform{}
}
