//go:build !linux || (!amd64 && !arm64)

package windowchrome

import "github.com/egoist/mygo"

func detectLinuxDisplayRuntime() DisplayServer { return DisplayUnknown }

// ConfigureLinuxWindow is a no-op outside Linux GTK hosts.
func ConfigureLinuxWindow(*mygo.Window, bool) {}

// ApplyLinuxCSS is a no-op outside Linux GTK hosts.
func ApplyLinuxCSS(bool) {}

// SyncLinuxWindowState is a no-op outside Linux GTK hosts.
func SyncLinuxWindowState(*mygo.Window, bool, bool) {}

// SyncLinuxWindowShape is a no-op outside Linux GTK hosts.
func SyncLinuxWindowShape(*mygo.Window, bool, [4]float32) {}

// LinuxWindowEdges returns platform window state flags cleanly on non-GTK hosts.
func LinuxWindowEdges(win *mygo.Window) (maximized, fullscreen bool, tiled EdgeFlags) {
	if win == nil {
		return false, false, EdgeFlags{}
	}
	return win.IsMaximized(), win.IsFullScreen(), EdgeFlags{}
}

// LinuxX11Composited reports whether the current X11 screen has a running compositor.
func LinuxX11Composited() bool { return false }

// LinuxXShapeSupported reports whether XShape region clipping is available.
func LinuxXShapeSupported() bool { return false }

// LinuxCompositorPrefersSSD reports whether the Wayland compositor advertises server-side decoration preference.
func LinuxCompositorPrefersSSD() bool { return false }

// LinuxTransparentSurface reports whether the current Linux session supports ARGB window transparency.
func LinuxTransparentSurface(bool) bool { return false }

// ClearLinuxWindowShapeCache releases any cached shape key for a closed window.
func ClearLinuxWindowShapeCache(*mygo.Window) {}

// LinuxWindowHasRGBA reports whether the window surface uses a 32-bit RGBA visual.
func LinuxWindowHasRGBA(*mygo.Window) bool { return false }

// SyncLinuxWindowRadii updates GTK CSS classes for rounded, tiled, and flat window states.
func SyncLinuxWindowRadii(*mygo.Window, bool, [4]float32, bool) {}

// LinuxWindowUsesGL reports whether the window renders via an error-free GtkGLArea.
func LinuxWindowUsesGL(*mygo.Window) bool { return false }

// LinuxWindowUsesBoxClip reports whether the window uses Cairo rounded-corner clipping on its content GtkBox.
func LinuxWindowUsesBoxClip(*mygo.Window) bool { return false }

// SyncLinuxWindowBoxClip updates the content GtkBox Cairo rounded-corner clip state.
func SyncLinuxWindowBoxClip(*mygo.Window, bool, [4]float32) bool { return false }
