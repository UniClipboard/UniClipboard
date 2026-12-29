// Package passivewindow owns temporary, non-activating bitmap windows.
// Callers choose placement and paint on the native thread.
package passivewindow

import "image"

// Surface borrows its frame until Close. Pixels use the platform byte order
// (RGBA on macOS, BGRA on Windows, native ZPixmap on X11). Present publishes
// the first complete frame. The owner must close the surface once.
type Surface struct {
	Frame   *image.RGBA
	Present func()
	Move    func(x, y int)
	Close   func()
}
