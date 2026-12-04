package windowchrome

import "github.com/egoist/mygo"

const (
	winStylePopup      uintptr = 0x80000000 // WS_POPUP
	winStyleCaption    uintptr = 0x00C00000 // WS_CAPTION (WS_BORDER | WS_DLGFRAME)
	winStyleThickFrame uintptr = 0x00040000 // WS_THICKFRAME
)

// needsWindowsPlainTransparentOverlay reports whether a frameless Windows
// window should strip DWM non-client borders, rounded-corner clipping, and
// system drop shadows so only its transparent native UI content is visible.
func needsWindowsPlainTransparentOverlay(opts mygo.WindowOptions) bool {
	return opts.Frameless && opts.Transparent && opts.DisableShadow && opts.Vibrancy == ""
}

// plainOverlayWindowStyle converts a non-resizable overlapped window style into
// a borderless popup style so neither DWM nor legacy GDI paints a frame around
// a transparent overlay window.
func plainOverlayWindowStyle(style uintptr, disableResize bool) uintptr {
	if !disableResize {
		return style
	}
	return (style &^ (winStyleCaption | winStyleThickFrame)) | winStylePopup
}
