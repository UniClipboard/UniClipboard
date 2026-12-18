//go:build linux && (amd64 || arm64)

package windowchrome

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/display"
)

const (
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

	bdGtkWidgetShow          func(w uintptr)
	bdGtkWidgetHide          func(w uintptr)
	bdGtkWidgetGetMapped     func(w uintptr) bool
	bdGtkWidgetSetOpacity    func(w uintptr, opacity float64)
	bdGtkWidgetAddController func(w, controller uintptr)
	bdGtkGestureClickNew     func() uintptr
	bdGtkGestureSetButton    func(gesture uintptr, button uint32)
	bdGdkDisplayGetMonitors  func(display uintptr) uintptr
	bdGListModelGetNItems    func(list uintptr) uint32
	bdGListModelGetItem      func(list uintptr, index uint32) uintptr
	bdGObjectUnref           func(obj uintptr)
	bdGSignalDisconnect      func(inst uintptr, id uint64)

	bdLayerIsSupported      func() bool
	bdLayerIsLayerWindow    func(w uintptr) bool
	bdLayerInitForWindow    func(w uintptr)
	bdLayerSetNamespace     func(w uintptr, ns *byte)
	bdLayerSetLayer         func(w uintptr, layer int32)
	bdLayerSetAnchor        func(w uintptr, edge int32, anchor bool)
	bdLayerSetExclusiveZone func(w uintptr, zone int32)
	bdLayerSetMonitor       func(w, monitor uintptr)
	bdLayerSetKeyboardMode  func(w uintptr, mode int32)

	cbBackdropButtonPress uintptr
	cbBackdropPanelMap    uintptr
	cbBackdropPanelHide   uintptr
	cbBackdropPanelDest   uintptr
)

type gtkSymbol struct {
	lib  uintptr
	fn   any
	name string
}

func bindGTKSymbols(syms []gtkSymbol) bool {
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
	cbBackdropButtonPress = purego.NewCallback(func(_ uintptr, _ int32, _, _ float64, data uintptr) {
		if ctrl := lookupWaylandBackdrop(data); ctrl != nil {
			ctrl.handleOutsideClick()
		}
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
		if !loadGTK() {
			return
		}
		libs := []string{"libgtk-4.so.1", "libgobject-2.0.so.0", "libgio-2.0.so.0", "libgtk4-layer-shell.so.0"}
		handles := make([]uintptr, len(libs))
		for i, name := range libs {
			h, err := purego.Dlopen(name, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
			if err != nil {
				return
			}
			handles[i] = h
		}
		libGTK, libGObj, libGIO, libLayer := handles[0], handles[1], handles[2], handles[3]
		ok := bindGTKSymbols([]gtkSymbol{
			{libGTK, &bdGtkWidgetShow, "gtk_widget_show"},
			{libGTK, &bdGtkWidgetHide, "gtk_widget_hide"},
			{libGTK, &bdGtkWidgetGetMapped, "gtk_widget_get_mapped"},
			{libGTK, &bdGtkWidgetSetOpacity, "gtk_widget_set_opacity"},
			{libGTK, &bdGtkWidgetAddController, "gtk_widget_add_controller"},
			{libGTK, &bdGtkGestureClickNew, "gtk_gesture_click_new"},
			{libGTK, &bdGtkGestureSetButton, "gtk_gesture_single_set_button"},
			{libGTK, &bdGdkDisplayGetMonitors, "gdk_display_get_monitors"},
			{libGIO, &bdGListModelGetNItems, "g_list_model_get_n_items"},
			{libGIO, &bdGListModelGetItem, "g_list_model_get_item"},
			{libGObj, &bdGObjectUnref, "g_object_unref"},
			{libGObj, &bdGSignalDisconnect, "g_signal_handler_disconnect"},
			{libLayer, &bdLayerIsSupported, "gtk_layer_is_supported"},
			{libLayer, &bdLayerIsLayerWindow, "gtk_layer_is_layer_window"},
			{libLayer, &bdLayerInitForWindow, "gtk_layer_init_for_window"},
			{libLayer, &bdLayerSetNamespace, "gtk_layer_set_namespace"},
			{libLayer, &bdLayerSetLayer, "gtk_layer_set_layer"},
			{libLayer, &bdLayerSetAnchor, "gtk_layer_set_anchor"},
			{libLayer, &bdLayerSetExclusiveZone, "gtk_layer_set_exclusive_zone"},
			{libLayer, &bdLayerSetMonitor, "gtk_layer_set_monitor"},
			{libLayer, &bdLayerSetKeyboardMode, "gtk_layer_set_keyboard_mode"},
		})
		if !ok || !bdLayerIsSupported() {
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
	if detectLinuxDisplayRuntime() != display.Wayland || !loadWaylandBackdrop() {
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
			monitors := bdGdkDisplayGetMonitors(disp)
			if monitors == 0 {
				return []uintptr{0}
			}
			n := bdGListModelGetNItems(monitors)
			if n == 0 {
				return []uintptr{0}
			}
			out := make([]uintptr, 0, n)
			for i := range n {
				out = append(out, bdGListModelGetItem(monitors, i))
			}
			return out
		},
		create: func(monitor uintptr) uintptr {
			if monitor != 0 {
				defer bdGObjectUnref(monitor)
			}
			bg := gtkWindowNew()
			if bg == 0 {
				return 0
			}
			gtkWindowSetDecorated(bg, false)
			bdGtkWidgetSetOpacity(bg, 0)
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
			bdLayerSetKeyboardMode(bg, layerShellKeyboardNone)
			gesture := bdGtkGestureClickNew()
			bdGtkGestureSetButton(gesture, 0)
			gSignalConnectData(gesture, cs("pressed"), cbBackdropButtonPress, id, 0, 0)
			bdGtkWidgetAddController(bg, gesture)
			return bg
		},
		show: func(bg uintptr) {
			bdGtkWidgetShow(bg)
		},
		hide: func(bg uintptr) {
			bdGtkWidgetHide(bg)
		},
		destroy: func(bg uintptr) {
			gtkWindowDestroy(bg)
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
