//go:build linux && (amd64 || arm64)

package windowchrome

import (
	"math"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

type xRectangle struct {
	X, Y          int16
	Width, Height uint16
}

const (
	gdkStateWithdrawn       uint32 = 1 << 0
	gdkStateMaximized       uint32 = 1 << 2
	gdkStateFullscreen      uint32 = 1 << 4
	gdkStateTiled           uint32 = 1 << 8
	gdkStateTopTiled        uint32 = 1 << 9
	gdkStateTopResizable    uint32 = 1 << 10
	gdkStateRightTiled      uint32 = 1 << 11
	gdkStateRightResizable  uint32 = 1 << 12
	gdkStateBottomTiled     uint32 = 1 << 13
	gdkStateBottomResizable uint32 = 1 << 14
	gdkStateLeftTiled       uint32 = 1 << 15
	gdkStateLeftResizable   uint32 = 1 << 16
)

var (
	gtkOnce      sync.Once
	gtkOK        bool
	cairoClipOK  bool
	drawHookOnce sync.Once
	drawHookID   uint64

	gtkWidgetGetType            func() uintptr
	gtkDrawingAreaGetType       func() uintptr
	gtkWidgetGetWindow          func(w uintptr) uintptr
	gtkWidgetGetVisual          func(w uintptr) uintptr
	gtkWidgetGetStyleContext    func(w uintptr) uintptr
	gtkStyleContextAddClass     func(ctx uintptr, name *byte)
	gtkStyleContextRemoveClass  func(ctx uintptr, name *byte)
	gtkStyleContextHasClass     func(ctx uintptr, name *byte) bool
	gtkContainerGetType         func() uintptr
	gtkContainerGetChildren     func(container uintptr) *gListNode
	gtkBinGetChild              func(bin uintptr) uintptr
	gtkWidgetGetAllocatedWidth  func(w uintptr) int32
	gtkWidgetGetAllocatedHeight func(w uintptr) int32
	gtkWidgetQueueDraw          func(w uintptr)
	gListFree                   func(list *gListNode)
	gtkBoxNew                   func(orientation, spacing int32) uintptr
	gtkWindowSetDecorated       func(win uintptr, setting bool)
	gtkWindowSetTitlebar        func(win, titlebar uintptr)
	gtkWindowGetTitlebar        func(win uintptr) uintptr
	gtkGLAreaGetType            func() uintptr
	gtkGLAreaSetHasAlpha        func(area uintptr, alpha bool)
	gtkGLAreaGetError           func(area uintptr) uintptr
	gdkDisplayGetDefault        func() uintptr
	gdkScreenGetDefault         func() uintptr
	gdkScreenIsComposited       func(screen uintptr) bool
	gdkVisualGetDepth           func(visual uintptr) int32
	gdkWindowGetState           func(win uintptr) uint32
	gdkWindowGetWidth           func(win uintptr) int32
	gdkWindowGetHeight          func(win uintptr) int32
	gdkWindowGetScaleFactor     func(win uintptr) int32
	gdkDisplaySupportsShapes    func(display uintptr) bool
	gdkX11DisplayGetType        func() uintptr
	gdkX11DisplayGetXDisplay    func(display uintptr) uintptr
	gdkX11WindowGetXID          func(win uintptr) uint64
	gdkWaylandDisplayGetType    func() uintptr
	gdkWaylandDisplayPrefersSSD func(display uintptr) bool
	gTypeCheckInstanceIsA       func(inst, ifaceType uintptr) bool
	gTypeClassRef               func(typ uintptr) uintptr
	gSignalLookup               func(name *byte, itype uintptr) uint32
	gSignalAddEmissionHook      func(signalID, detail uint32, hookFunc, data, destroy uintptr) uint64
	gSignalConnectData          func(inst uintptr, signal *byte, handler, data, destroy uintptr, flags int32) uint64
	gValueGetObject             func(val uintptr) uintptr
	gValueGetBoxed              func(val uintptr) uintptr
	cairoNewSubPath             func(cr uintptr)
	cairoMoveTo                 func(cr uintptr, x, y float64)
	cairoLineTo                 func(cr uintptr, x, y float64)
	cairoArc                    func(cr uintptr, xc, yc, radius, angle1, angle2 float64)
	cairoClosePath              func(cr uintptr)
	cairoClip                   func(cr uintptr)
	xFlush                      func(dpy uintptr) int32
	xShapeQueryExtension        func(dpy uintptr, eventBase, errorBase *int32) int32
	xShapeCombineRectangles     func(dpy uintptr, dest uint64, destKind int32, xOff, yOff int32, rects *xRectangle, nRects, op, ordering int32)
	xShapeCombineMask           func(dpy uintptr, dest uint64, destKind int32, xOff, yOff int32, src uint64, op int32)

	cbDrawHook   uintptr
	cbBoxDestroy uintptr

	boxClipMu      sync.Mutex
	boxClips       = map[uintptr]*boxClipState{}
	boxClipHandles = map[uintptr]uintptr{}

	shapeCacheMu sync.Mutex
	shapeCache   = map[uintptr]shapeKey{}
)

// gValue preserves the layout of GObject's GValue on 64-bit Linux.
type gValue struct {
	_ uintptr
	_ [2]uint64
}

type boxClipState struct {
	enabled bool
	radii   [4]float32
}

type shapeKey struct {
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
		libGTK, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		libGDK, err := purego.Dlopen("libgdk-3.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		libGObj, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		libGLib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		bind := func(lib uintptr, fn any, name string) bool {
			sym, e := purego.Dlsym(lib, name)
			if e != nil || sym == 0 {
				return false
			}
			purego.RegisterFunc(fn, sym)
			return true
		}
		ok := bind(libGTK, &gtkWidgetGetWindow, "gtk_widget_get_window") &&
			bind(libGTK, &gtkWidgetGetStyleContext, "gtk_widget_get_style_context") &&
			bind(libGTK, &gtkStyleContextAddClass, "gtk_style_context_add_class") &&
			bind(libGTK, &gtkStyleContextRemoveClass, "gtk_style_context_remove_class") &&
			bind(libGTK, &gtkStyleContextHasClass, "gtk_style_context_has_class") &&
			bind(libGTK, &gtkContainerGetType, "gtk_container_get_type") &&
			bind(libGTK, &gtkContainerGetChildren, "gtk_container_get_children") &&
			bind(libGLib, &gListFree, "g_list_free") &&
			bind(libGTK, &gtkGLAreaGetType, "gtk_gl_area_get_type") &&
			bind(libGTK, &gtkGLAreaSetHasAlpha, "gtk_gl_area_set_has_alpha") &&
			bind(libGDK, &gdkDisplayGetDefault, "gdk_display_get_default") &&
			bind(libGDK, &gdkWindowGetState, "gdk_window_get_state") &&
			bind(libGObj, &gTypeCheckInstanceIsA, "g_type_check_instance_is_a")
		// Optional display backend and CSD symbols (may be absent on minimal X11-only or Wayland-only builds).
		_ = bind(libGTK, &gtkWidgetGetType, "gtk_widget_get_type")
		_ = bind(libGTK, &gtkDrawingAreaGetType, "gtk_drawing_area_get_type")
		_ = bind(libGTK, &gtkWidgetGetVisual, "gtk_widget_get_visual")
		_ = bind(libGTK, &gtkBinGetChild, "gtk_bin_get_child")
		_ = bind(libGTK, &gtkWidgetGetAllocatedWidth, "gtk_widget_get_allocated_width")
		_ = bind(libGTK, &gtkWidgetGetAllocatedHeight, "gtk_widget_get_allocated_height")
		_ = bind(libGTK, &gtkWidgetQueueDraw, "gtk_widget_queue_draw")
		_ = bind(libGTK, &gtkGLAreaGetError, "gtk_gl_area_get_error")
		_ = bind(libGTK, &gtkBoxNew, "gtk_box_new")
		_ = bind(libGTK, &gtkWindowSetDecorated, "gtk_window_set_decorated")
		_ = bind(libGTK, &gtkWindowSetTitlebar, "gtk_window_set_titlebar")
		_ = bind(libGTK, &gtkWindowGetTitlebar, "gtk_window_get_titlebar")
		_ = bind(libGDK, &gdkVisualGetDepth, "gdk_visual_get_depth")
		_ = bind(libGDK, &gdkScreenGetDefault, "gdk_screen_get_default")
		_ = bind(libGDK, &gdkScreenIsComposited, "gdk_screen_is_composited")
		_ = bind(libGDK, &gdkX11DisplayGetType, "gdk_x11_display_get_type")
		_ = bind(libGDK, &gdkX11DisplayGetXDisplay, "gdk_x11_display_get_xdisplay")
		_ = bind(libGDK, &gdkX11WindowGetXID, "gdk_x11_window_get_xid")
		_ = bind(libGDK, &gdkWindowGetWidth, "gdk_window_get_width")
		_ = bind(libGDK, &gdkWindowGetHeight, "gdk_window_get_height")
		_ = bind(libGDK, &gdkWindowGetScaleFactor, "gdk_window_get_scale_factor")
		_ = bind(libGDK, &gdkDisplaySupportsShapes, "gdk_display_supports_shapes")
		_ = bind(libGDK, &gdkWaylandDisplayGetType, "gdk_wayland_display_get_type")
		_ = bind(libGDK, &gdkWaylandDisplayPrefersSSD, "gdk_wayland_display_prefers_ssd")
		_ = bind(libGObj, &gTypeClassRef, "g_type_class_ref")
		_ = bind(libGObj, &gSignalLookup, "g_signal_lookup")
		_ = bind(libGObj, &gSignalAddEmissionHook, "g_signal_add_emission_hook")
		_ = bind(libGObj, &gSignalConnectData, "g_signal_connect_data")
		_ = bind(libGObj, &gValueGetObject, "g_value_get_object")
		_ = bind(libGObj, &gValueGetBoxed, "g_value_get_boxed")
		cairoBound := false
		if libCairo, cerr := purego.Dlopen("libcairo.so.2", purego.RTLD_LAZY|purego.RTLD_GLOBAL); cerr == nil {
			cairoBound = bind(libCairo, &cairoNewSubPath, "cairo_new_sub_path") &&
				bind(libCairo, &cairoMoveTo, "cairo_move_to") &&
				bind(libCairo, &cairoLineTo, "cairo_line_to") &&
				bind(libCairo, &cairoArc, "cairo_arc") &&
				bind(libCairo, &cairoClosePath, "cairo_close_path") &&
				bind(libCairo, &cairoClip, "cairo_clip")
		}
		if ok && cairoBound &&
			gtkWidgetGetType != nil &&
			gtkDrawingAreaGetType != nil &&
			gtkBinGetChild != nil &&
			gtkWidgetGetAllocatedWidth != nil &&
			gtkWidgetGetAllocatedHeight != nil &&
			gtkWidgetQueueDraw != nil &&
			gTypeClassRef != nil &&
			gSignalLookup != nil &&
			gSignalAddEmissionHook != nil &&
			gSignalConnectData != nil &&
			gValueGetObject != nil &&
			gValueGetBoxed != nil {
			// Run before mygo's cbSurfaceDraw on the GtkDrawingArea (which owns its own GdkWindow
			// and returns true from draw, blocking later handlers) so CAIRO_OPERATOR_SOURCE paints
			// inside the rounded clip and never erases GTK CSD corner shadows.
			cbDrawHook = purego.NewCallback(func(_ uintptr, nParams uint32, paramValues, _ uintptr) bool {
				if nParams < 2 || paramValues == 0 {
					return true
				}
				widget := gValueGetObject(paramValues)
				if widget == 0 {
					return true
				}
				boxClipMu.Lock()
				st := boxClips[widget]
				var state boxClipState
				if st != nil {
					state = *st
				}
				boxClipMu.Unlock()
				if !state.enabled || state.radii == ([4]float32{}) {
					return true
				}
				cr := gValueGetBoxed(paramValues + unsafe.Sizeof(gValue{}))
				if cr == 0 {
					return true
				}
				w := float64(gtkWidgetGetAllocatedWidth(widget))
				h := float64(gtkWidgetGetAllocatedHeight(widget))
				if w <= 0 || h <= 0 {
					return true
				}
				r := clampCornerRadii(state.radii, w, h)
				if r == ([4]float64{}) {
					return true
				}
				rTL, rTR, rBR, rBL := r[0], r[1], r[2], r[3]
				cairoNewSubPath(cr)
				if rTR > 0 {
					cairoArc(cr, w-rTR, rTR, rTR, -math.Pi/2, 0)
				} else {
					cairoMoveTo(cr, w, 0)
				}
				if rBR > 0 {
					cairoArc(cr, w-rBR, h-rBR, rBR, 0, math.Pi/2)
				} else {
					cairoLineTo(cr, w, h)
				}
				if rBL > 0 {
					cairoArc(cr, rBL, h-rBL, rBL, math.Pi/2, math.Pi)
				} else {
					cairoLineTo(cr, 0, h)
				}
				if rTL > 0 {
					cairoArc(cr, rTL, rTL, rTL, math.Pi, 3*math.Pi/2)
				} else {
					cairoLineTo(cr, 0, 0)
				}
				cairoClosePath(cr)
				cairoClip(cr)
				return true
			})
			cbBoxDestroy = purego.NewCallback(func(widget, _ uintptr) {
				if widget == 0 {
					return
				}
				boxClipMu.Lock()
				delete(boxClips, widget)
				for h, target := range boxClipHandles {
					if target == widget {
						delete(boxClipHandles, h)
					}
				}
				boxClipMu.Unlock()
			})
			cairoClipOK = true
		}
		if libX11, xerr := purego.Dlopen("libX11.so.6", purego.RTLD_LAZY|purego.RTLD_GLOBAL); xerr == nil {
			_ = bind(libX11, &xFlush, "XFlush")
		}
		if libXext, xerr := purego.Dlopen("libXext.so.6", purego.RTLD_LAZY|purego.RTLD_GLOBAL); xerr == nil {
			_ = bind(libXext, &xShapeQueryExtension, "XShapeQueryExtension")
			_ = bind(libXext, &xShapeCombineRectangles, "XShapeCombineRectangles")
			_ = bind(libXext, &xShapeCombineMask, "XShapeCombineMask")
		}
		gtkOK = ok
	})
	return gtkOK
}

// gListNode mirrors GLib's public GList layout.
type gListNode struct {
	data uintptr
	next *gListNode
	_    *gListNode
}

func findWidgetChild(root uintptr, match func(uintptr) bool) uintptr {
	if root == 0 {
		return 0
	}
	if match(root) {
		return root
	}
	if gTypeCheckInstanceIsA(root, gtkContainerGetType()) {
		list := gtkContainerGetChildren(root)
		if list != nil {
			defer gListFree(list)
			for node := list; node != nil; node = node.next {
				if found := findWidgetChild(node.data, match); found != 0 {
					return found
				}
			}
		}
	}
	return 0
}

func detectLinuxDisplayRuntime() DisplayServer {
	if !loadGTK() || gdkDisplayGetDefault == nil {
		return DisplayUnknown
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 {
		return DisplayUnknown
	}
	if gdkWaylandDisplayGetType != nil && gTypeCheckInstanceIsA(disp, gdkWaylandDisplayGetType()) {
		return DisplayWayland
	}
	if gdkX11DisplayGetType != nil && gTypeCheckInstanceIsA(disp, gdkX11DisplayGetType()) {
		return DisplayX11
	}
	return DisplayUnknown
}

// LinuxX11Composited reports whether the current X11 screen has a running compositor.
func LinuxX11Composited() bool {
	if !loadGTK() || gdkDisplayGetDefault == nil || gdkX11DisplayGetType == nil || gdkScreenGetDefault == nil || gdkScreenIsComposited == nil {
		return false
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 || !gTypeCheckInstanceIsA(disp, gdkX11DisplayGetType()) {
		return false
	}
	scr := gdkScreenGetDefault()
	return scr != 0 && gdkScreenIsComposited(scr)
}

// LinuxXShapeSupported reports whether X11 XShape bounding-region clipping is available.
func LinuxXShapeSupported() bool {
	if !loadGTK() ||
		gdkDisplayGetDefault == nil || gdkX11DisplayGetType == nil ||
		gdkX11DisplayGetXDisplay == nil || gdkX11WindowGetXID == nil ||
		gdkWindowGetWidth == nil || gdkWindowGetHeight == nil ||
		xShapeCombineRectangles == nil || xShapeCombineMask == nil || xFlush == nil {
		return false
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 || !gTypeCheckInstanceIsA(disp, gdkX11DisplayGetType()) {
		return false
	}
	if gdkDisplaySupportsShapes != nil && !gdkDisplaySupportsShapes(disp) {
		return false
	}
	if xShapeQueryExtension != nil {
		xdpy := gdkX11DisplayGetXDisplay(disp)
		var ev, er int32
		if xdpy == 0 || xShapeQueryExtension(xdpy, &ev, &er) == 0 {
			return false
		}
	}
	return true
}

// LinuxCompositorPrefersSSD reports whether the Wayland compositor advertises server-side decoration preference.
func LinuxCompositorPrefersSSD() bool {
	if !loadGTK() || gdkDisplayGetDefault == nil || gdkWaylandDisplayGetType == nil || gdkWaylandDisplayPrefersSSD == nil {
		return false
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 || !gTypeCheckInstanceIsA(disp, gdkWaylandDisplayGetType()) {
		return false
	}
	return gdkWaylandDisplayPrefersSSD(disp)
}

// LinuxTransparentSurface reports whether the current Linux session supports ARGB window transparency.
func LinuxTransparentSurface(systemFrame bool) bool {
	if systemFrame {
		return false
	}
	switch detectLinuxDisplayRuntime() {
	case DisplayWayland:
		return true
	case DisplayX11:
		return LinuxX11Composited()
	default:
		return false
	}
}

// LinuxWindowHasRGBA reports whether the window surface uses a 32-bit RGBA visual.
func LinuxWindowHasRGBA(win *mygo.Window) bool {
	if win == nil || !loadGTK() {
		return false
	}
	if detectLinuxDisplayRuntime() == DisplayWayland {
		return true
	}
	handle := win.NativeHandle()
	if handle != 0 && gtkWidgetGetVisual != nil && gdkVisualGetDepth != nil {
		if visual := gtkWidgetGetVisual(handle); visual != 0 {
			return gdkVisualGetDepth(visual) == 32
		}
	}
	return LinuxTransparentSurface(false)
}

// ConfigureLinuxWindow enables GTK CSD shadows/rounded borders on composited Linux surfaces
// (both Wayland and composited X11), sets RGBA transparency on the rendering area, and installs
// matching rounded CSS classes on the window.
func ConfigureLinuxWindow(win *mygo.Window, systemFrame bool) {
	if win == nil || systemFrame || !loadGTK() {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	disp := detectLinuxDisplayRuntime()
	transparent := LinuxTransparentSurface(false)
	if disp == DisplayX11 && transparent {
		// On composited X11, Mutter draws no drop shadow around undecorated ARGB windows unless
		// GTK CSD provides the decoration shadow and _GTK_FRAME_EXTENTS. Setting an unshown
		// empty titlebar box before realization keeps zero headerbar height (no second title bar)
		// while inheriting the desktop GTK theme's drop shadow and CSD resize margins.
		if gtkWindowSetDecorated != nil && gtkWindowSetTitlebar != nil && gtkBoxNew != nil &&
			(gtkWindowGetTitlebar == nil || gtkWindowGetTitlebar(handle) == 0) {
			gtkWindowSetDecorated(handle, true)
			gtkWindowSetTitlebar(handle, gtkBoxNew(0, 0))
		}
		transparent = LinuxWindowHasRGBA(win)
	}
	if transparent {
		ApplyLinuxCSS(false)
	}
	if style := gtkWidgetGetStyleContext(handle); style != 0 {
		if transparent {
			gtkStyleContextAddClass(style, cs("unic-csd"))
		} else {
			gtkStyleContextRemoveClass(style, cs("unic-csd"))
		}
	}
	areaType := gtkGLAreaGetType()
	if area := findWidgetChild(handle, func(w uintptr) bool {
		return gTypeCheckInstanceIsA(w, areaType)
	}); area != 0 {
		gtkGLAreaSetHasAlpha(area, transparent)
	}
	if transparent && cairoClipOK {
		attachBoxClipHook(win, handle)
	}
}

func ensureDrawHook() {
	drawHookOnce.Do(func() {
		wtype := gtkWidgetGetType()
		if wtype == 0 {
			return
		}
		if cls := gTypeClassRef(wtype); cls == 0 {
			return
		}
		sig := gSignalLookup(cs("draw"), wtype)
		if sig == 0 {
			return
		}
		drawHookID = gSignalAddEmissionHook(sig, 0, cbDrawHook, 0, 0)
	})
}

func findBoxClipTarget(handle uintptr) uintptr {
	if handle == 0 || gtkBinGetChild == nil || gtkDrawingAreaGetType == nil {
		return 0
	}
	box := gtkBinGetChild(handle)
	if box == 0 {
		return 0
	}
	daType := gtkDrawingAreaGetType()
	glType := gtkGLAreaGetType()
	return findWidgetChild(box, func(w uintptr) bool {
		return (daType != 0 && gTypeCheckInstanceIsA(w, daType)) ||
			(glType != 0 && gTypeCheckInstanceIsA(w, glType))
	})
}

func attachBoxClipHook(win *mygo.Window, handle uintptr) {
	if !cairoClipOK || handle == 0 {
		return
	}
	ensureDrawHook()
	if drawHookID == 0 {
		return
	}
	target := findBoxClipTarget(handle)
	if target == 0 {
		return
	}
	initial := boxClipState{}
	if !LinuxWindowUsesGL(win) {
		if caps := DetectCurrentSessionCaps(false); caps.SupportsRoundedSurface && caps.CornerRadius > 0 {
			r := caps.CornerRadius
			initial = boxClipState{enabled: true, radii: [4]float32{r, r, r, r}}
		}
	}
	boxClipMu.Lock()
	if _, exists := boxClips[target]; exists {
		boxClipHandles[handle] = target
		boxClipMu.Unlock()
		return
	}
	boxClips[target] = &initial
	boxClipHandles[handle] = target
	boxClipMu.Unlock()
	gSignalConnectData(target, cs("destroy"), cbBoxDestroy, 0, 0, 0)
}

// LinuxWindowUsesGL reports whether the window renders via an error-free GtkGLArea.
func LinuxWindowUsesGL(win *mygo.Window) bool {
	if win == nil || !loadGTK() {
		return false
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return false
	}
	areaType := gtkGLAreaGetType()
	if areaType == 0 {
		return false
	}
	area := findWidgetChild(handle, func(w uintptr) bool {
		return gTypeCheckInstanceIsA(w, areaType)
	})
	if area == 0 {
		return false
	}
	return gtkGLAreaGetError == nil || gtkGLAreaGetError(area) == 0
}

// LinuxWindowUsesBoxClip reports whether the window currently clips its content area via Cairo.
func LinuxWindowUsesBoxClip(win *mygo.Window) bool {
	if win == nil || !cairoClipOK || drawHookID == 0 || !loadGTK() {
		return false
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return false
	}
	boxClipMu.Lock()
	target := boxClipHandles[handle]
	if target == 0 {
		target = findBoxClipTarget(handle)
	}
	st := boxClips[target]
	enabled := st != nil && st.enabled
	boxClipMu.Unlock()
	return enabled
}

// SyncLinuxWindowBoxClip updates the content area Cairo rounded-corner clip state and queues
// a window redraw when the clip geometry or activation state changes.
func SyncLinuxWindowBoxClip(win *mygo.Window, enabled bool, radii [4]float32) bool {
	if win == nil || !cairoClipOK || drawHookID == 0 || !loadGTK() {
		return false
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return false
	}
	next := boxClipState{
		enabled: enabled && radii != ([4]float32{}),
		radii:   radii,
	}
	if !next.enabled {
		next.radii = [4]float32{}
	}
	boxClipMu.Lock()
	target := boxClipHandles[handle]
	if target == 0 {
		target = findBoxClipTarget(handle)
	}
	st, ok := boxClips[target]
	if !ok {
		boxClipMu.Unlock()
		return false
	}
	changed := *st != next
	*st = next
	boxClipMu.Unlock()
	if changed && gtkWidgetQueueDraw != nil {
		gtkWidgetQueueDraw(handle)
	}
	return next.enabled
}

// ApplyLinuxCSS registers GTK CSS coordinating rounded CSD borders and tiled/flat edge states.
func ApplyLinuxCSS(_ bool) {
	_ = mygo.Theme.SetGTKCSS(`
window.unic-csd {
  background-color: transparent;
  border-radius: 12px;
}
window.unic-csd decoration {
  border-radius: 12px;
}
window.unic-csd.unic-flat,
window.unic-csd.unic-flat decoration {
  border-radius: 0px;
  box-shadow: none;
  margin: 0px;
}
window.unic-csd.unic-tiled decoration {
  box-shadow: none;
  margin: 0px;
}
window.unic-csd.unic-flat-tl,
window.unic-csd.unic-flat-tl decoration {
  border-top-left-radius: 0px;
}
window.unic-csd.unic-flat-tr,
window.unic-csd.unic-flat-tr decoration {
  border-top-right-radius: 0px;
}
window.unic-csd.unic-flat-br,
window.unic-csd.unic-flat-br decoration {
  border-bottom-right-radius: 0px;
}
window.unic-csd.unic-flat-bl,
window.unic-csd.unic-flat-bl decoration {
  border-bottom-left-radius: 0px;
}
`)
}

func setStyleClass(style uintptr, name string, enabled bool) {
	class := cs(name)
	has := gtkStyleContextHasClass(style, class)
	if enabled && !has {
		gtkStyleContextAddClass(style, class)
	} else if !enabled && has {
		gtkStyleContextRemoveClass(style, class)
	}
}

// SyncLinuxWindowState synchronizes the CSS unic-flat class with maximized/fullscreen/all-tiled state.
func SyncLinuxWindowState(win *mygo.Window, systemFrame bool, flat bool) {
	if flat {
		SyncLinuxWindowRadii(win, systemFrame, [4]float32{}, false)
		return
	}
	SyncLinuxWindowRadii(win, systemFrame, [4]float32{defaultLinuxCornerRadius, defaultLinuxCornerRadius, defaultLinuxCornerRadius, defaultLinuxCornerRadius}, false)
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
	style := gtkWidgetGetStyleContext(handle)
	if style == 0 {
		return
	}
	setStyleClass(style, "unic-flat", radii == ([4]float32{}))
	setStyleClass(style, "unic-tiled", tiled)
	setStyleClass(style, "unic-flat-tl", radii[0] == 0)
	setStyleClass(style, "unic-flat-tr", radii[1] == 0)
	setStyleClass(style, "unic-flat-br", radii[2] == 0)
	setStyleClass(style, "unic-flat-bl", radii[3] == 0)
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

// SyncLinuxWindowShape applies an X11 XShape bounding region directly on the underlying
// X11 window for non-RGBA client-decorated windows (needed on non-composited X11 where GTK3
// does not forward gdk_window_shape_combine_region to top-level XShape, or if an X11 window
// lacks an RGBA visual), and clears it when straight.
func SyncLinuxWindowShape(win *mygo.Window, systemFrame bool, radii [4]float32) {
	if win == nil || systemFrame || (LinuxX11Composited() && LinuxWindowHasRGBA(win)) || !loadGTK() ||
		gdkDisplayGetDefault == nil || gdkX11DisplayGetType == nil ||
		gdkX11DisplayGetXDisplay == nil || gdkX11WindowGetXID == nil ||
		gdkWindowGetWidth == nil || gdkWindowGetHeight == nil ||
		xShapeCombineRectangles == nil || xShapeCombineMask == nil || xFlush == nil {
		return
	}
	disp := gdkDisplayGetDefault()
	if disp == 0 || !gTypeCheckInstanceIsA(disp, gdkX11DisplayGetType()) {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	gdkWin := gtkWidgetGetWindow(handle)
	if gdkWin == 0 {
		return
	}
	w, h := gdkWindowGetWidth(gdkWin), gdkWindowGetHeight(gdkWin)
	if w <= 0 || h <= 0 {
		return
	}
	scale := int32(1)
	if gdkWindowGetScaleFactor != nil {
		if s := gdkWindowGetScaleFactor(gdkWin); s > 1 {
			scale = s
		}
	}
	xw, xh := w*scale, h*scale
	if xw <= 0 || xh <= 0 || xw > math.MaxInt16 || xh > math.MaxInt16 {
		return
	}
	scaledRadii := [4]float32{
		radii[0] * float32(scale),
		radii[1] * float32(scale),
		radii[2] * float32(scale),
		radii[3] * float32(scale),
	}
	key := shapeKey{w: xw, h: xh, radii: scaledRadii}
	withdrawn := (gdkWindowGetState(gdkWin) & gdkStateWithdrawn) != 0
	if !withdrawn {
		shapeCacheMu.Lock()
		prev, ok := shapeCache[gdkWin]
		if ok && prev == key {
			shapeCacheMu.Unlock()
			return
		}
		if len(shapeCache) > 64 {
			clear(shapeCache)
		}
		shapeCache[gdkWin] = key
		shapeCacheMu.Unlock()
	}

	xdpy := gdkX11DisplayGetXDisplay(disp)
	xid := gdkX11WindowGetXID(gdkWin)
	if xdpy == 0 || xid == 0 {
		return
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

// ClearLinuxWindowShapeCache releases any cached shape key and box clip state for a closed window.
func ClearLinuxWindowShapeCache(win *mygo.Window) {
	if win == nil || !loadGTK() {
		return
	}
	handle := win.NativeHandle()
	if handle == 0 {
		return
	}
	boxClipMu.Lock()
	target := boxClipHandles[handle]
	delete(boxClipHandles, handle)
	if target == 0 {
		target = findBoxClipTarget(handle)
	}
	if target != 0 {
		delete(boxClips, target)
	}
	boxClipMu.Unlock()
	gdkWin := gtkWidgetGetWindow(handle)
	if gdkWin == 0 {
		return
	}
	shapeCacheMu.Lock()
	delete(shapeCache, gdkWin)
	shapeCacheMu.Unlock()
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
	gdkWin := gtkWidgetGetWindow(handle)
	if gdkWin == 0 {
		return maximized, fullscreen, EdgeFlags{}
	}
	state := gdkWindowGetState(gdkWin)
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
		// Older GTK / tiling WMs may set only GDK_WINDOW_STATE_TILED without directional bits.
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
