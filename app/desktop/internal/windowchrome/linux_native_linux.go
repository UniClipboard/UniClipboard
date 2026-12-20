//go:build linux && (amd64 || arm64)

package windowchrome

import (
	"fmt"
	"math"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
)

type xRectangle struct {
	X, Y          int16
	Width, Height uint16
}

const (
	gdkStateMaximized       uint32 = 1 << 1
	gdkStateFullscreen      uint32 = 1 << 3
	gdkStateTiled           uint32 = 1 << 7
	gdkStateTopTiled        uint32 = 1 << 8
	gdkStateTopResizable    uint32 = 1 << 9
	gdkStateRightTiled      uint32 = 1 << 10
	gdkStateRightResizable  uint32 = 1 << 11
	gdkStateBottomTiled     uint32 = 1 << 12
	gdkStateBottomResizable uint32 = 1 << 13
	gdkStateLeftTiled       uint32 = 1 << 14
	gdkStateLeftResizable   uint32 = 1 << 15
)

var (
	gtkOnce               sync.Once
	gtkOK                 bool
	waylandDecorationOnce sync.Once
	waylandPrefersSSD     bool

	gtkNativeGetSurface      func(w uintptr) uintptr
	gtkWidgetAddCSSClass     func(w uintptr, name *byte)
	gtkWidgetRemoveCSSClass  func(w uintptr, name *byte)
	gtkWidgetHasCSSClass     func(w uintptr, name *byte) bool
	gtkWidgetRealize         func(w uintptr)
	gtkBoxNew                func(orientation, spacing int32) uintptr
	gtkWindowNew             func() uintptr
	gtkWindowDestroy         func(win uintptr)
	gtkWindowSetDecorated    func(win uintptr, setting bool)
	gtkWindowSetTitlebar     func(win, titlebar uintptr)
	gtkWindowGetTitlebar     func(win uintptr) uintptr
	gdkDisplayGetDefault     func() uintptr
	gdkDisplayIsComposited   func(display uintptr) bool
	gdkDisplayIsRGBA         func(display uintptr) bool
	gdkToplevelGetType       func() uintptr
	gdkToplevelGetState      func(surface uintptr) uint32
	gdkWaylandSetAppID       func(surface uintptr, id *byte)
	gdkSurfaceGetMapped      func(surface uintptr) bool
	gdkSurfaceGetWidth       func(surface uintptr) int32
	gdkSurfaceGetHeight      func(surface uintptr) int32
	gdkSurfaceGetScaleFactor func(surface uintptr) int32
	gdkX11DisplayGetXDisplay func(display uintptr) uintptr
	gdkX11SurfaceGetXID      func(surface uintptr) uint64
	gTypeCheckInstanceIsA    func(inst, ifaceType uintptr) bool
	gSignalConnectData       func(inst uintptr, signal *byte, handler, data, destroy uintptr, flags int32) uint64
	xFlush                   func(dpy uintptr) int32
	xShapeQueryExtension     func(dpy uintptr, eventBase, errorBase *int32) int32
	xShapeCombineRectangles  func(dpy uintptr, dest uint64, destKind int32, xOff, yOff int32, rects *xRectangle, nRects, op, ordering int32)
	xShapeCombineMask        func(dpy uintptr, dest uint64, destKind int32, xOff, yOff int32, src uint64, op int32)

	shapeCacheMu sync.Mutex
	shapeCache   = map[*mygo.Window]shapeKey{}
)

type shapeKey struct {
	xid   uint64
	w, h  int32
	radii [4]float32
}

func cs(s string) *byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return &b[0]
}

func loadGTK() bool {
	gtkOnce.Do(func() {
		libGTK, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		libGObj, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		gtkOK = bindGTKSymbols([]gtkSymbol{
			{libGTK, &gtkNativeGetSurface, "gtk_native_get_surface"},
			{libGTK, &gtkWidgetAddCSSClass, "gtk_widget_add_css_class"},
			{libGTK, &gtkWidgetRemoveCSSClass, "gtk_widget_remove_css_class"},
			{libGTK, &gtkWidgetHasCSSClass, "gtk_widget_has_css_class"},
			{libGTK, &gtkWidgetRealize, "gtk_widget_realize"},
			{libGTK, &gtkBoxNew, "gtk_box_new"},
			{libGTK, &gtkWindowNew, "gtk_window_new"},
			{libGTK, &gtkWindowDestroy, "gtk_window_destroy"},
			{libGTK, &gtkWindowSetDecorated, "gtk_window_set_decorated"},
			{libGTK, &gtkWindowSetTitlebar, "gtk_window_set_titlebar"},
			{libGTK, &gtkWindowGetTitlebar, "gtk_window_get_titlebar"},
			{libGTK, &gdkDisplayGetDefault, "gdk_display_get_default"},
			{libGTK, &gdkDisplayIsComposited, "gdk_display_is_composited"},
			{libGTK, &gdkDisplayIsRGBA, "gdk_display_is_rgba"},
			{libGTK, &gdkToplevelGetType, "gdk_toplevel_get_type"},
			{libGTK, &gdkToplevelGetState, "gdk_toplevel_get_state"},
			{libGTK, &gdkSurfaceGetMapped, "gdk_surface_get_mapped"},
			{libGTK, &gdkSurfaceGetWidth, "gdk_surface_get_width"},
			{libGTK, &gdkSurfaceGetHeight, "gdk_surface_get_height"},
			{libGTK, &gdkSurfaceGetScaleFactor, "gdk_surface_get_scale_factor"},
			{libGObj, &gTypeCheckInstanceIsA, "g_type_check_instance_is_a"},
			{libGObj, &gSignalConnectData, "g_signal_connect_data"},
		})
		// GTK can be built with only one of the two display backends.
		_ = bindGTKSymbols([]gtkSymbol{
			{libGTK, &gdkWaylandSetAppID, "gdk_wayland_toplevel_set_application_id"},
		})
		_ = bindGTKSymbols([]gtkSymbol{
			{libGTK, &gdkX11DisplayGetXDisplay, "gdk_x11_display_get_xdisplay"},
			{libGTK, &gdkX11SurfaceGetXID, "gdk_x11_surface_get_xid"},
		})
		if libX11, err := purego.Dlopen("libX11.so.6", purego.RTLD_LAZY|purego.RTLD_LOCAL); err == nil {
			_ = bindGTKSymbols([]gtkSymbol{{libX11, &xFlush, "XFlush"}})
		}
		if libXext, err := purego.Dlopen("libXext.so.6", purego.RTLD_LAZY|purego.RTLD_LOCAL); err == nil {
			_ = bindGTKSymbols([]gtkSymbol{
				{libXext, &xShapeQueryExtension, "XShapeQueryExtension"},
				{libXext, &xShapeCombineRectangles, "XShapeCombineRectangles"},
				{libXext, &xShapeCombineMask, "XShapeCombineMask"},
			})
		}
	})
	return gtkOK
}

func detectLinuxDisplayRuntime() display.Server {
	if !loadGTK() {
		return display.Unknown
	}
	return display.LinuxRuntime()
}

// LinuxX11Composited reports whether the active X11 display has a compositor.
func LinuxX11Composited() bool {
	return detectLinuxDisplayRuntime() == display.X11 && gdkDisplayIsComposited(gdkDisplayGetDefault())
}

// LinuxXShapeSupported reports whether X11 bounding-region clipping is available.
func LinuxXShapeSupported() bool {
	if detectLinuxDisplayRuntime() != display.X11 || gdkX11DisplayGetXDisplay == nil || gdkX11SurfaceGetXID == nil ||
		xShapeQueryExtension == nil || xShapeCombineRectangles == nil || xShapeCombineMask == nil || xFlush == nil {
		return false
	}
	xdpy := gdkX11DisplayGetXDisplay(gdkDisplayGetDefault())
	var events, errors int32
	return xdpy != 0 && xShapeQueryExtension(xdpy, &events, &errors) != 0
}

// LinuxCompositorPrefersSSD reports whether GTK delegates the frame to the Wayland compositor.
func LinuxCompositorPrefersSSD() bool {
	if detectLinuxDisplayRuntime() != display.Wayland {
		return false
	}
	// GTK4 decides whether a decorated window needs CSD when it realizes the window.
	waylandDecorationOnce.Do(func() {
		probe := gtkWindowNew()
		defer gtkWindowDestroy(probe)
		gtkWidgetRealize(probe)
		waylandPrefersSSD = !gtkWidgetHasCSSClass(probe, cs("csd"))
	})
	return waylandPrefersSSD
}

// LinuxTransparentSurface reports whether the current Linux session supports ARGB window transparency.
func LinuxTransparentSurface(systemFrame bool) bool {
	if systemFrame {
		return false
	}
	switch detectLinuxDisplayRuntime() {
	case display.Wayland:
		return true
	case display.X11:
		return LinuxX11Composited()
	default:
		return false
	}
}

// LinuxWindowHasRGBA reports whether GDK creates surfaces with an alpha channel.
func LinuxWindowHasRGBA(win *mygo.Window) bool {
	if win == nil || !loadGTK() {
		return false
	}
	display := gdkDisplayGetDefault()
	return display != 0 && gdkDisplayIsRGBA(display)
}

func configureLinuxMainWindow(win *mygo.Window) {
	switch display.LinuxRuntime() {
	case display.X11:
		_ = win.SetIcon(appicons.PNG)
	case display.Wayland:
		setWaylandAppID(win)
	}
}

// mygo may already have realized the hidden window to draw its first frame.
func setWaylandAppID(win *mygo.Window) {
	if !loadGTK() || gdkWaylandSetAppID == nil {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	gtkWidgetRealize(handle)
	if surface := gtkNativeGetSurface(handle); surface != 0 {
		gdkWaylandSetAppID(surface, cs(display.LinuxDesktopID))
	}
}

func configureLinuxWindow(win *mygo.Window, _ bool) {
	if !loadGTK() {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	if LinuxX11Composited() && LinuxWindowHasRGBA(win) && !win.IsFlyout() && gtkWindowGetTitlebar(handle) == 0 {
		// A zero-height title bar keeps GTK's X11 decoration margins without adding a second caption.
		gtkWindowSetDecorated(handle, true)
		gtkWindowSetTitlebar(handle, gtkBoxNew(0, 0))
	}
	if LinuxTransparentSurface(false) && LinuxWindowHasRGBA(win) {
		applyLinuxCSS()
		gtkWidgetAddCSSClass(handle, cs("unic-csd"))
	}
	win.OnClosed(func() {
		shapeCacheMu.Lock()
		delete(shapeCache, win)
		shapeCacheMu.Unlock()
	})
}

// applyLinuxCSS registers GTK CSS for floating, tiled and maximized windows.
func applyLinuxCSS() {
	_ = mygo.Theme.SetGTKCSS(fmt.Sprintf(`
window.unic-csd {
  background-color: transparent;
  border-radius: %[1]dpx;
}
window.unic-csd > contents {
  border-radius: %[1]dpx;
}
window.unic-csd.unic-flat,
window.unic-csd.unic-flat > contents {
  border-radius: 0px;
  box-shadow: none;
  margin: 0px;
}
window.unic-csd.unic-tiled > contents {
  box-shadow: none;
  margin: 0px;
}
window.unic-csd.unic-flat-tl,
window.unic-csd.unic-flat-tl > contents {
  border-top-left-radius: 0px;
}
window.unic-csd.unic-flat-tr,
window.unic-csd.unic-flat-tr > contents {
  border-top-right-radius: 0px;
}
window.unic-csd.unic-flat-br,
window.unic-csd.unic-flat-br > contents {
  border-bottom-right-radius: 0px;
}
window.unic-csd.unic-flat-bl,
window.unic-csd.unic-flat-bl > contents {
  border-bottom-left-radius: 0px;
}
`, defaultCornerRadius))
}

func setStyleClass(widget uintptr, name string, enabled bool) {
	class := cs(name)
	has := gtkWidgetHasCSSClass(widget, class)
	if enabled && !has {
		gtkWidgetAddCSSClass(widget, class)
	} else if !enabled && has {
		gtkWidgetRemoveCSSClass(widget, class)
	}
}

// SyncLinuxWindowRadii synchronizes GTK CSS corner and tiling classes with resolved corner radii.
func SyncLinuxWindowRadii(win *mygo.Window, systemFrame bool, radii [4]float32, tiled bool) {
	if win == nil || systemFrame || !loadGTK() {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	setStyleClass(handle, "unic-flat", radii == ([4]float32{}))
	setStyleClass(handle, "unic-tiled", tiled)
	setStyleClass(handle, "unic-flat-tl", radii[0] == 0)
	setStyleClass(handle, "unic-flat-tr", radii[1] == 0)
	setStyleClass(handle, "unic-flat-br", radii[2] == 0)
	setStyleClass(handle, "unic-flat-bl", radii[3] == 0)
}

func cornerSpanInset(r float32, rowDistFromEdge int32) int32 {
	if r <= 0 {
		return 0
	}
	dy := float64(r) - (float64(rowDistFromEdge) + 0.5)
	if dy <= 0 {
		return 0
	}
	rad := float64(r)
	dx := rad - math.Sqrt(max(0, rad*rad-dy*dy)) - 0.5
	if dx <= 0 {
		return 0
	}
	return int32(math.Ceil(dx))
}

// SyncLinuxWindowShape clips an opaque X11 window to the same corners as its content.
func SyncLinuxWindowShape(win *mygo.Window, systemFrame bool, radii [4]float32) {
	if win == nil || systemFrame || !LinuxXShapeSupported() || (LinuxX11Composited() && LinuxWindowHasRGBA(win)) {
		return
	}
	disp := gdkDisplayGetDefault()

	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	gdkWin := gtkNativeGetSurface(handle)
	if gdkWin == 0 {
		return
	}
	w, h := gdkSurfaceGetWidth(gdkWin), gdkSurfaceGetHeight(gdkWin)
	if w <= 0 || h <= 0 {
		return
	}
	scale := max(1, gdkSurfaceGetScaleFactor(gdkWin))
	xw, xh := w*scale, h*scale
	if xw <= 0 || xh <= 0 || xw > math.MaxInt16 || xh > math.MaxInt16 {
		return
	}
	xdpy := gdkX11DisplayGetXDisplay(disp)
	xid := gdkX11SurfaceGetXID(gdkWin)
	if xdpy == 0 || xid == 0 {
		return
	}
	scaledRadii := [4]float32{
		radii[0] * float32(scale),
		radii[1] * float32(scale),
		radii[2] * float32(scale),
		radii[3] * float32(scale),
	}
	key := shapeKey{xid: xid, w: xw, h: xh, radii: scaledRadii}
	if gdkSurfaceGetMapped(gdkWin) {
		shapeCacheMu.Lock()
		prev, ok := shapeCache[win]
		if ok && prev == key {
			shapeCacheMu.Unlock()
			return
		}
		if len(shapeCache) > 64 {
			clear(shapeCache)
		}
		shapeCache[win] = key
		shapeCacheMu.Unlock()
	}

	const (
		shapeBounding = 0
		shapeSet      = 0
		xUnsorted     = 0
	)
	if scaledRadii == ([4]float32{}) {
		xShapeCombineMask(xdpy, xid, shapeBounding, 0, 0, 0, shapeSet)
		_ = xFlush(xdpy)
		return
	}
	topMax := min(xh, int32(math.Ceil(float64(max(scaledRadii[0], scaledRadii[1])))))
	botMax := min(xh-topMax, int32(math.Ceil(float64(max(scaledRadii[2], scaledRadii[3])))))
	midH := max(int32(0), xh-topMax-botMax)
	rects := make([]xRectangle, 0, int(topMax+botMax+1))
	for y := int32(0); y < topMax; y++ {
		left := cornerSpanInset(scaledRadii[0], y)
		right := cornerSpanInset(scaledRadii[1], y)
		if spanW := xw - left - right; spanW > 0 {
			rects = append(rects, xRectangle{X: int16(left), Y: int16(y), Width: uint16(spanW), Height: 1})
		}
	}
	if midH > 0 {
		rects = append(rects, xRectangle{X: 0, Y: int16(topMax), Width: uint16(xw), Height: uint16(midH)})
	}
	for i := botMax - 1; i >= 0; i-- {
		y := xh - 1 - i
		left := cornerSpanInset(scaledRadii[3], i)
		right := cornerSpanInset(scaledRadii[2], i)
		if spanW := xw - left - right; spanW > 0 {
			rects = append(rects, xRectangle{X: int16(left), Y: int16(y), Width: uint16(spanW), Height: 1})
		}
	}
	if len(rects) == 0 {
		return
	}
	xShapeCombineRectangles(xdpy, xid, shapeBounding, 0, 0, &rects[0], int32(len(rects)), shapeSet, xUnsorted)
	_ = xFlush(xdpy)
}

// LinuxWindowEdges queries GDK window state flags for maximize, fullscreen, and directional tiling.
func LinuxWindowEdges(win *mygo.Window) (maximized, fullscreen bool, tiled EdgeFlags) {
	if win == nil {
		return false, false, EdgeFlags{}
	}
	maximized = win.IsMaximized()
	fullscreen = win.IsFullScreen()
	if !loadGTK() {
		return maximized, fullscreen, EdgeFlags{}
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return maximized, fullscreen, EdgeFlags{}
	}
	gdkWin := gtkNativeGetSurface(handle)
	if gdkWin == 0 || !gTypeCheckInstanceIsA(gdkWin, gdkToplevelGetType()) {
		return maximized, fullscreen, EdgeFlags{}
	}
	state := gdkToplevelGetState(gdkWin)
	if state&gdkStateMaximized != 0 {
		maximized = true
	}
	if state&gdkStateFullscreen != 0 {
		fullscreen = true
	}
	tiled = EdgeFlags{
		Top:    state&gdkStateTopTiled != 0,
		Right:  state&gdkStateRightTiled != 0,
		Bottom: state&gdkStateBottomTiled != 0,
		Left:   state&gdkStateLeftTiled != 0,
	}
	if state&gdkStateTiled != 0 && !tiled.Any() {
		// Older GTK / tiling WMs may set only GDK_TOPLEVEL_STATE_TILED without directional bits.
		// Check resizable hints first; if all edges remain marked resizable, straighten all edges.
		topRes := state&gdkStateTopResizable != 0
		rightRes := state&gdkStateRightResizable != 0
		botRes := state&gdkStateBottomResizable != 0
		leftRes := state&gdkStateLeftResizable != 0
		if topRes || rightRes || botRes || leftRes {
			tiled = EdgeFlags{
				Top:    !topRes,
				Right:  !rightRes,
				Bottom: !botRes,
				Left:   !leftRes,
			}
		} else {
			tiled = EdgeFlags{Top: true, Right: true, Bottom: true, Left: true}
		}
	}
	return maximized, fullscreen, tiled
}
