//go:build !(linux && (amd64 || arm64))

package windowchrome

import "github.com/egoist/mygo"

// AttachWaylandLayerDismissBackdrop is a no-op outside Linux Wayland where native
// window focus blur already dismisses floating panels when clicking another window.
func AttachWaylandLayerDismissBackdrop(_ *mygo.Window, _ func()) func() {
	return func() {}
}
