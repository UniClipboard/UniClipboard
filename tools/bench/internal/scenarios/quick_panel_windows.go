package scenarios

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only read the panel's interior. Pixels and desktop coordinates stay in memory.
const (
	cropWidth  = 320
	cropHeight = 200
)

var (
	gdi      = windows.NewLazySystemDLL("gdi32.dll")
	blit     = gdi.NewProc("BitBlt")
	flushGDI = gdi.NewProc("GdiFlush")
)

type panelRect struct{ left, top, right, bottom int32 }
type panelCrop struct {
	screen, dc uintptr
	rect       panelRect
	pixels     []byte
}

func (c panelCrop) read(dst []byte) error {
	const srcCopy = 0x00CC0020
	ok, _, _ := blit.Call(c.dc, 0, 0, cropWidth, cropHeight, c.screen, uintptr(c.rect.left+24), uintptr(c.rect.top+24), srcCopy)
	flushed, _, _ := flushGDI.Call()
	if ok == 0 || flushed == 0 {
		return errors.New("could not read desktop pixels")
	}
	for i := range dst {
		dst[i] = c.pixels[4*i+1]
	} // Green channel preserves text contrast.
	return nil
}

func panelBounds(pid int) (panelRect, error) {
	h := windows.GetForegroundWindow()
	var owner uint32
	var rect panelRect
	_, _ = windows.GetWindowThreadProcessId(h, &owner)
	ok, _, _ := hideUser32.NewProc("GetWindowRect").Call(uintptr(h), uintptr(unsafe.Pointer(&rect)))
	if int(owner) != pid || ok == 0 || rect.right-rect.left < cropWidth+48 || rect.bottom-rect.top < cropHeight+48 {
		return rect, errors.New("expected the benchmark panel in the foreground")
	}
	return rect, nil
}

// The system STATIC control supplies a known background and a safe input target.
func panelBackground() (uintptr, error) {
	class, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		return 0, err
	}
	const popupBlackRect = 0x90000004 // WS_POPUP | WS_VISIBLE | SS_BLACKRECT
	metrics := hideUser32.NewProc("GetSystemMetrics")
	width, _, _ := metrics.Call(0)
	height, _, _ := metrics.Call(1)
	w, hgt := min(width, uintptr(880)), min(height, uintptr(660))
	h, _, _ := hideUser32.NewProc("CreateWindowExW").Call(0x80, uintptr(unsafe.Pointer(class)), 0, popupBlackRect, (width-w)/2, (height-hgt)/2, w, hgt, 0, 0, 0, 0)
	if h == 0 {
		return 0, errors.New("cannot create shortcut target")
	}
	return h, nil
}

func sendPanelKeys(target uintptr) error {
	for _, key := range []uintptr{0x10, 0x11, 0x12, 0x5B, 0x5C, 'V'} {
		state, _, _ := hideUser32.NewProc("GetAsyncKeyState").Call(key)
		if state&0x8000 != 0 {
			return errors.New("keyboard in use")
		}
	}
	// INPUT contains a keyboard payload inside a MOUSEINPUT-sized union.
	type keyData struct {
		key, scan    uint16
		flags, stamp uint32
		extra        uintptr
		_            [2]uint32
	}
	type input struct {
		kind uint32
		keyData
	}
	var sequence [6]input
	for i, k := range []uint16{0x11, 0x12, 'V', 'V', 0x12, 0x11} {
		sequence[i].kind = 1
		sequence[i].key = k
		if i >= 3 {
			sequence[i].flags = 2
		}
	}
	if uintptr(windows.GetForegroundWindow()) != target {
		return errors.New("input target changed")
	}
	sent, _, _ := hideUser32.NewProc("SendInput").Call(uintptr(len(sequence)), uintptr(unsafe.Pointer(&sequence[0])), unsafe.Sizeof(sequence[0]))
	if sent != uintptr(len(sequence)) {
		return errors.New("incomplete shortcut input")
	}
	return nil
}

func (r *panelReceipt) timeHotkeys(ctx context.Context, s *benchSession) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpi := hideUser32.NewProc("SetThreadDpiAwarenessContext")
	prev, _, _ := dpi.Call(^uintptr(3)) // Per-monitor V2, physical pixels.
	if prev == 0 {
		return errors.New("cannot set physical pixel coordinates")
	}
	defer func() { _, _, _ = dpi.Call(prev) }()
	bg, err := panelBackground()
	if err != nil {
		return err
	}
	defer func() { _, _, _ = hideUser32.NewProc("DestroyWindow").Call(bg) }()
	_, _, _ = procHideShowWindow.Call(bg, 5)
	_, _, _ = procHideSetForeground.Call(bg)
	_, _, _ = hideUser32.NewProc("UpdateWindow").Call(bg)
	if err := sleepWindow(ctx, 1300*time.Millisecond); err != nil {
		return err
	}
	pumpPanelMessages()
	if uintptr(windows.GetForegroundWindow()) != bg {
		return errors.New("cannot focus shortcut target on this desktop")
	}
	if err := sendPanelKeys(bg); err != nil {
		return err
	}
	var rect panelRect
	err = waitUntil(ctx, 2*time.Second, func() (bool, error) {
		pumpPanelMessages()
		var e error
		rect, e = panelBounds(r.ProductionPID)
		return e == nil, nil
	})
	if err != nil {
		return fmt.Errorf("calibration hotkey did not activate the panel: %w", err)
	}
	if err := sleepWindow(ctx, 400*time.Millisecond); err != nil {
		return err
	}
	screen, _, _ := hideUser32.NewProc("GetDC").Call(0)
	if screen == 0 {
		return errors.New("desktop capture unavailable")
	}
	defer func() { _, _, _ = hideUser32.NewProc("ReleaseDC").Call(0, screen) }()
	dc, _, _ := gdi.NewProc("CreateCompatibleDC").Call(screen)
	if dc == 0 {
		return errors.New("cannot allocate capture context")
	}
	defer func() { _, _, _ = gdi.NewProc("DeleteDC").Call(dc) }()
	// Top-down, uncompressed 32-bit BITMAPINFOHEADER.
	info := [11]int32{40, cropWidth, -cropHeight, 32<<16 | 1}
	var bits *byte
	bitmap, _, _ := gdi.NewProc("CreateDIBSection").Call(screen, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return errors.New("cannot allocate desktop crop")
	}
	defer func() { _, _, _ = gdi.NewProc("DeleteObject").Call(bitmap) }()
	old, _, _ := gdi.NewProc("SelectObject").Call(dc, bitmap)
	if old == 0 {
		return errors.New("cannot select desktop crop")
	}
	defer func() { _, _, _ = gdi.NewProc("SelectObject").Call(dc, old) }()
	crop := panelCrop{screen, dc, rect, unsafe.Slice(bits, 4*cropWidth*cropHeight)}
	return r.measureHotkeys(ctx, s, bg, crop)
}

func (r *panelReceipt) measureHotkeys(ctx context.Context, s *benchSession, bg uintptr, crop panelCrop) error {
	ref := make([]byte, cropWidth*cropHeight)
	if err := crop.read(ref); err != nil {
		return err
	}
	if err := s.closeQuickPanel(ctx); err != nil {
		return err
	}
	frame := make([]byte, len(ref))
	var pattern panelPattern
	var err error
	for i := 0; i <= panelReopens; i++ {
		if err := sleepWindow(ctx, 1300*time.Millisecond); err != nil {
			return err
		}
		pumpPanelMessages()
		if uintptr(windows.GetForegroundWindow()) != bg {
			return errors.New("shortcut target lost foreground")
		}
		if err := crop.read(frame); err != nil {
			return err
		}
		if i == 0 {
			pattern, err = makePanelPattern(ref, frame)
			if err != nil {
				return err
			}
		}
		if pattern.matches(frame) {
			return errors.New("panel content still visible before shortcut")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		elapsed, err := crop.waitForContent(bg, pattern, frame)
		if err != nil {
			return fmt.Errorf("reopen %d: %w", i, err)
		}
		if i > 0 {
			r.Reopens = append(r.Reopens, float64(elapsed.Microseconds())/1000)
		}
		if current, e := panelBounds(r.ProductionPID); e != nil || current != crop.rect {
			return errors.New("panel ownership or position changed during shortcut")
		}
		if err := s.closeQuickPanel(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (c panelCrop) waitForContent(bg uintptr, pattern panelPattern, frame []byte) (time.Duration, error) {
	start := time.Now()
	if err := sendPanelKeys(bg); err != nil {
		return 0, err
	}
	for {
		pumpPanelMessages()
		if err := c.read(frame); err != nil {
			return 0, err
		}
		elapsed := time.Since(start)
		if elapsed > 2*time.Second {
			return 0, errors.New("no matching panel pixels")
		}
		if pattern.matches(frame) {
			return elapsed, nil
		}
		runtime.Gosched()
	}
}

// Dispatch activation and paint messages for the calling thread's input target.
func pumpPanelMessages() {
	var msg [8]uintptr
	peek := hideUser32.NewProc("PeekMessageW")
	dispatch := hideUser32.NewProc("DispatchMessageW")
	for {
		ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
		if ok == 0 {
			return
		}
		_, _, _ = dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
