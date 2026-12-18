//go:build linux && (amd64 || arm64)

package display

import (
	"sync"

	"github.com/ebitengine/purego"
)

// Resolve only display identity here. The resident shortcut host does not need
// window creation, decorations, XShape, or the Wayland backdrop machinery.
var loadGDK = sync.OnceValue(func() bool {
	gtk, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return false
	}
	obj, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return false
	}
	bind := func(lib uintptr, dest any, name string) bool {
		symbol, err := purego.Dlsym(lib, name)
		if err != nil || symbol == 0 {
			return false
		}
		purego.RegisterFunc(dest, symbol)
		return true
	}
	// Distributions can build GTK with only one display backend.
	bind(gtk, &gdkWaylandDisplayGetType, "gdk_wayland_display_get_type")
	bind(gtk, &gdkX11DisplayGetType, "gdk_x11_display_get_type")
	return bind(gtk, &gdkDisplayGetDefault, "gdk_display_get_default") &&
		bind(obj, &gTypeCheckInstanceIsA, "g_type_check_instance_is_a")
})

var (
	gdkDisplayGetDefault     func() uintptr
	gdkX11DisplayGetType     func() uintptr
	gdkWaylandDisplayGetType func() uintptr
	gTypeCheckInstanceIsA    func(inst, ifaceType uintptr) bool
)

// LinuxRuntime reports the active GTK display without guessing from the environment.
func LinuxRuntime() Server {
	if !loadGDK() {
		return Unknown
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 {
		return Unknown
	}
	if gdkWaylandDisplayGetType != nil && gTypeCheckInstanceIsA(disp, gdkWaylandDisplayGetType()) {
		return Wayland
	}
	if gdkX11DisplayGetType != nil && gTypeCheckInstanceIsA(disp, gdkX11DisplayGetType()) {
		return X11
	}
	return Unknown
}
