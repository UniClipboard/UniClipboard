//go:build linux && (amd64 || arm64)

package windowchrome

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

const (
	gtkWindowToplevel        int32 = 0
	gdkButtonPressMask       int32 = 1 << 8
	cairoOperatorClear       int32 = 0
	layerShellLayerTop       int32 = 2 // Strictly below OVERLAY (3) where Quick Panel & its xdg_popups live.
	layerShellEdgeLeft       int32 = 0
	layerShellEdgeRight      int32 = 1
	layerShellEdgeTop        int32 = 2
	layerShellEdgeBottom     int32 = 3
	layerShellKeyboardNone   int32 = 0
	layerShellExclusiveUncap int32 = -1
)

var (
	backdropOnce sync.Once
	backdropOK   bool

	bdGtkWindowNew             func(kind int32) uintptr
	bdGtkWidgetShow            func(w uintptr)
	bdGtkWidgetHide            func(w uintptr)
	bdGtkWidgetDestroy         func(w uintptr)
	bdGtkWidgetGetMapped       func(w uintptr) bool
	bdGtkWidgetGetScreen       func(w uintptr) uintptr
	bdGtkWidgetSetVisual       func(w, visual uintptr)
	bdGtkWidgetSetAppPaintable func(w uintptr, v bool)
	bdGtkWidgetAddEvents       func(w uintptr, events int32)
	bdGdkScreenGetRGBAVisual   func(screen uintptr) uintptr
	bdGdkDisplayGetNMonitors   func(display uintptr) int32
	bdGdkDisplayGetMonitor     func(display uintptr, num int32) uintptr
	bdGSignalDisconnect        func(inst uintptr, id uint64)
	bdCairoSetOperator         func(cr uintptr, op int32)
	bdCairoPaint               func(cr uintptr)

	bdLayerIsSupported              func() bool
	bdLayerIsLayerWindow            func(w uintptr) bool
	bdLayerInitForWindow            func(w uintptr)
	bdLayerSetNamespace             func(w uintptr, ns *byte)
	bdLayerSetLayer                 func(w uintptr, layer int32)
	bdLayerSetAnchor                func(w uintptr, edge int32, anchor bool)
	bdLayerSetExclusiveZone         func(w uintptr, zone int32)
	bdLayerSetMonitor               func(w, monitor uintptr)
	bdLayerSetKeyboardMode          func(w uintptr, mode int32)
	bdLayerSetKeyboardInteractivity func(w uintptr, v bool)

	cbBackdropDraw        uintptr
	cbBackdropButtonPress uintptr
	cbBackdropPanelMap    uintptr
	cbBackdropPanelHide   uintptr
	cbBackdropPanelDest   uintptr
)

type backdropSym struct {
	lib  uintptr
	fn   any
	name string
}

func bindBackdropSyms(syms []backdropSym) bool {
	for _, s := range syms {
		sym, err := purego.Dlsym(s.lib, s.name)
		if err != nil || sym == 0 {
			return false
		}
		purego.RegisterFunc(s.fn, sym)
	}
	return true
}

func initWaylandBackdropCallbacks() {
	cbBackdropDraw = purego.NewCallback(func(_, cr, _ uintptr) bool {
		if cr != 0 {
			bdCairoSetOperator(cr, cairoOperatorClear)
			bdCairoPaint(cr)
		}
		return true
	})
	cbBackdropButtonPress = purego.NewCallback(func(_, _, data uintptr) bool {
		if ctrl := lookupWaylandBackdrop(data); ctrl != nil {
			ctrl.handleOutsideClick()
		}
		return true
	})
	cbBackdropPanelMap = purego.NewCallback(func(_, data uintptr) {
		if ctrl := lookupWaylandBackdrop(data); ctrl != nil {
			ctrl.show()
		}
	})
	cbBackdropPanelHide = purego.NewCallback(func(_, data uintptr) {
		if ctrl := lookupWaylandBackdrop(data); ctrl != nil {
			ctrl.hide()
		}
	})
	cbBackdropPanelDest = purego.NewCallback(func(_, data uintptr) {
		if ctrl := lookupWaylandBackdrop(data); ctrl != nil {
			ctrl.destroyFromPanelSignal()
		}
	})
}

func loadWaylandBackdrop() bool {
	backdropOnce.Do(func() {
		if !loadGTK() || gSignalConnectData == nil || gdkDisplayGetDefault == nil || gtkWindowSetDecorated == nil {
			return
		}
		libs := []string{"libgtk-3.so.0", "libgdk-3.so.0", "libgobject-2.0.so.0", "libcairo.so.2", "libgtk-layer-shell.so.0"}
		handles := make([]uintptr, len(libs))
		for i, name := range libs {
			h, err := purego.Dlopen(name, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return
			}
			handles[i] = h
		}
		libGTK, libGDK, libGObj, libCairo, libLayer := handles[0], handles[1], handles[2], handles[3], handles[4]
		ok := bindBackdropSyms([]backdropSym{
			{libGTK, &bdGtkWindowNew, "gtk_window_new"},
			{libGTK, &bdGtkWidgetShow, "gtk_widget_show"},
			{libGTK, &bdGtkWidgetHide, "gtk_widget_hide"},
			{libGTK, &bdGtkWidgetDestroy, "gtk_widget_destroy"},
			{libGTK, &bdGtkWidgetGetMapped, "gtk_widget_get_mapped"},
			{libGTK, &bdGtkWidgetGetScreen, "gtk_widget_get_screen"},
			{libGTK, &bdGtkWidgetSetVisual, "gtk_widget_set_visual"},
			{libGTK, &bdGtkWidgetSetAppPaintable, "gtk_widget_set_app_paintable"},
			{libGTK, &bdGtkWidgetAddEvents, "gtk_widget_add_events"},
			{libGDK, &bdGdkScreenGetRGBAVisual, "gdk_screen_get_rgba_visual"},
			{libGDK, &bdGdkDisplayGetNMonitors, "gdk_display_get_n_monitors"},
			{libGDK, &bdGdkDisplayGetMonitor, "gdk_display_get_monitor"},
			{libGObj, &bdGSignalDisconnect, "g_signal_handler_disconnect"},
			{libCairo, &bdCairoSetOperator, "cairo_set_operator"},
			{libCairo, &bdCairoPaint, "cairo_paint"},
			{libLayer, &bdLayerIsSupported, "gtk_layer_is_supported"},
			{libLayer, &bdLayerIsLayerWindow, "gtk_layer_is_layer_window"},
			{libLayer, &bdLayerInitForWindow, "gtk_layer_init_for_window"},
			{libLayer, &bdLayerSetNamespace, "gtk_layer_set_namespace"},
			{libLayer, &bdLayerSetLayer, "gtk_layer_set_layer"},
			{libLayer, &bdLayerSetAnchor, "gtk_layer_set_anchor"},
			{libLayer, &bdLayerSetExclusiveZone, "gtk_layer_set_exclusive_zone"},
			{libLayer, &bdLayerSetMonitor, "gtk_layer_set_monitor"},
		})
		if !ok {
			return
		}
		if !bindBackdropSyms([]backdropSym{{libLayer, &bdLayerSetKeyboardMode, "gtk_layer_set_keyboard_mode"}}) {
			if !bindBackdropSyms([]backdropSym{{libLayer, &bdLayerSetKeyboardInteractivity, "gtk_layer_set_keyboard_interactivity"}}) {
				return
			}
		}
		if !bdLayerIsSupported() {
			return
		}
		initWaylandBackdropCallbacks()
		backdropOK = true
	})
	return backdropOK
}

// AttachWaylandLayerDismissBackdrop installs transparent full-output wlr-layer-shell
// click-catcher surfaces on LAYER_TOP whenever win is a Wayland gtk-layer-shell surface
// (which holds EXCLUSIVE keyboard interactivity and therefore never receives focus-out
// events when the user clicks another window). Clicking anywhere outside the panel or
// its OVERLAY-layer popups hides the backdrop immediately and invokes onOutsideClick.
func AttachWaylandLayerDismissBackdrop(win *mygo.Window, onOutsideClick func()) func() {
	if win == nil || onOutsideClick == nil {
		return func() {}
	}
	if detectLinuxDisplayRuntime() != DisplayWayland || !loadWaylandBackdrop() {
		return func() {}
	}
	handle := win.NativeHandle()
	if handle == 0 || !bdLayerIsLayerWindow(handle) {
		return func() {}
	}

	var id uintptr
	ctrl := newWaylandBackdropController(waylandBackdropOps{
		monitors: func() []uintptr {
			disp := gdkDisplayGetDefault()
			if disp == 0 {
				return []uintptr{0}
			}
			n := bdGdkDisplayGetNMonitors(disp)
			if n <= 0 {
				return []uintptr{0}
			}
			out := make([]uintptr, 0, n)
			for i := range n {
				out = append(out, bdGdkDisplayGetMonitor(disp, i))
			}
			return out
		},
		create: func(monitor uintptr) uintptr {
			bg := bdGtkWindowNew(gtkWindowToplevel)
			if bg == 0 {
				return 0
			}
			gtkWindowSetDecorated(bg, false)
			bdGtkWidgetSetAppPaintable(bg, true)
			if scr := bdGtkWidgetGetScreen(bg); scr != 0 {
				if vis := bdGdkScreenGetRGBAVisual(scr); vis != 0 {
					bdGtkWidgetSetVisual(bg, vis)
				}
			}
			bdLayerInitForWindow(bg)
			bdLayerSetNamespace(bg, cs("unic-quick-panel-backdrop"))
			bdLayerSetLayer(bg, layerShellLayerTop)
			bdLayerSetExclusiveZone(bg, layerShellExclusiveUncap)
			if monitor != 0 {
				bdLayerSetMonitor(bg, monitor)
			}
			bdLayerSetAnchor(bg, layerShellEdgeLeft, true)
			bdLayerSetAnchor(bg, layerShellEdgeRight, true)
			bdLayerSetAnchor(bg, layerShellEdgeTop, true)
			bdLayerSetAnchor(bg, layerShellEdgeBottom, true)
			if bdLayerSetKeyboardMode != nil {
				bdLayerSetKeyboardMode(bg, layerShellKeyboardNone)
			} else if bdLayerSetKeyboardInteractivity != nil {
				bdLayerSetKeyboardInteractivity(bg, false)
			}
			bdGtkWidgetAddEvents(bg, gdkButtonPressMask)
			gSignalConnectData(bg, cs("draw"), cbBackdropDraw, 0, 0, 0)
			gSignalConnectData(bg, cs("button-press-event"), cbBackdropButtonPress, id, 0, 0)
			return bg
		},
		show: func(bg uintptr) {
			bdGtkWidgetShow(bg)
		},
		hide: func(bg uintptr) {
			bdGtkWidgetHide(bg)
		},
		destroy: func(bg uintptr) {
			bdGtkWidgetDestroy(bg)
		},
		disconnect: func(panel uintptr, handlerIDs []uint64) {
			for _, hid := range handlerIDs {
				if hid != 0 {
					bdGSignalDisconnect(panel, hid)
				}
			}
		},
	}, handle, onOutsideClick)

	id = registerWaylandBackdrop(ctrl)
	ctrl.id = id
	ctrl.panelHandlers = []uint64{
		gSignalConnectData(handle, cs("map"), cbBackdropPanelMap, id, 0, 0),
		gSignalConnectData(handle, cs("unmap"), cbBackdropPanelHide, id, 0, 0),
		gSignalConnectData(handle, cs("hide"), cbBackdropPanelHide, id, 0, 0),
		gSignalConnectData(handle, cs("destroy"), cbBackdropPanelDest, id, 0, 0),
	}
	if bdGtkWidgetGetMapped(handle) {
		ctrl.show()
	}
	return ctrl.destroy
}
