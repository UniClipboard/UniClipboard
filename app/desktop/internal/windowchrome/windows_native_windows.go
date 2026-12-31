//go:build windows

package windowchrome

import (
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var (
	chromeUser32            = windows.NewLazySystemDLL("user32.dll")
	chromeSendMessageW      = chromeUser32.NewProc("SendMessageW")
	chromeGetWindowLongPtrW = chromeUser32.NewProc("GetWindowLongPtrW")
	chromeSetWindowLongPtrW = chromeUser32.NewProc("SetWindowLongPtrW")
	chromeSetWindowPos      = chromeUser32.NewProc("SetWindowPos")

	chromeDwmapi                = windows.NewLazySystemDLL("dwmapi.dll")
	chromeDwmSetWindowAttribute = chromeDwmapi.NewProc("DwmSetWindowAttribute")
)

func configureWindowsFramelessWindow(win *mygo.Window, opts mygo.WindowOptions) {
	if win != nil && needsWindowsPlainTransparentOverlay(opts) {
		configurePlainOverlay(win, opts)
	}
}

// ShowInactive leaves DWM's acrylic solid. Request active frame appearance
// only, so the window never takes keyboard focus or interrupts a drag.
func bindPanelMaterial(win *mygo.Window, material mygo.Vibrancy, focusable bool) {
	if win == nil || focusable || material != mygo.VibrancyAcrylic {
		return
	}
	win.OnShow(func() {
		const wmNCActivate = 0x0086
		if hwnd := win.NativeHandle(); hwnd != 0 {
			_, _, _ = chromeSendMessageW.Call(hwnd, wmNCActivate, 1, ^uintptr(0))
		}
	})
}

// mygo v0.9.2 rounds Panel windows with DWMWCP_ROUND and skips DWMNCRP_DISABLED
// for native UI surfaces (o.Surface == true), while keeping WS_CAPTION in
// GWL_STYLE. On Windows 11 that draws a rounded gray border and drop shadow
// around the outer transparent HWND rectangle.
func configurePlainOverlay(win *mygo.Window, opts mygo.WindowOptions) {
	hwnd := win.NativeHandle()
	if hwnd == 0 {
		return
	}

	const (
		dwmwaNCRenderingPolicy      = 2
		dwmwaWindowCornerPreference = 33
		dwmwaBorderColor            = 34

		dwmNCRPDisabled  = int32(1)
		dwmWCPDoNotRound = int32(1)
		dwmColorNone     = uint32(0xFFFFFFFE)
	)
	if chromeDwmSetWindowAttribute.Find() == nil {
		ncPolicy := dwmNCRPDisabled
		_, _, _ = chromeDwmSetWindowAttribute.Call(hwnd, dwmwaNCRenderingPolicy, uintptr(unsafe.Pointer(&ncPolicy)), unsafe.Sizeof(ncPolicy))

		cornerPref := dwmWCPDoNotRound
		_, _, _ = chromeDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))

		borderColor := dwmColorNone
		_, _, _ = chromeDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))
	}

	if opts.DisableResize {
		gwlStyle := int32(-16)
		style, _, _ := chromeGetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle))
		if style != 0 {
			if updated := plainOverlayWindowStyle(style, true); updated != style {
				_, _, _ = chromeSetWindowLongPtrW.Call(hwnd, uintptr(gwlStyle), updated)
			}
		}
	}

	const (
		swpNoSize        = 0x0001
		swpNoMove        = 0x0002
		swpNoZOrder      = 0x0004
		swpNoActivate    = 0x0010
		swpFrameChanged  = 0x0020
		swpNoOwnerZOrder = 0x0200
	)
	_, _, _ = chromeSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoZOrder|swpNoActivate|swpFrameChanged|swpNoOwnerZOrder)
}
