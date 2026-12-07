//go:build !darwin && !windows

package quickpanel

// RegisterPasteIntercept is unsupported on non-macOS/Windows platforms.
// Linux X11/Wayland continue using dedicated session shortcuts or the bottom control bar.
func RegisterPasteIntercept(func()) (func(), error) {
	return nil, ErrUnsupported
}
