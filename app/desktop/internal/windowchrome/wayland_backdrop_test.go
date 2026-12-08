package windowchrome

import (
	"slices"
	"testing"
)

func TestWaylandBackdropControllerLifecycle(t *testing.T) {
	t.Parallel()

	var events []string
	nextWin := uintptr(100)
	ctrl := newWaylandBackdropController(waylandBackdropOps{
		monitors: func() []uintptr { return []uintptr{1, 2} },
		create: func(monitor uintptr) uintptr {
			nextWin++
			events = append(events, "create")
			return nextWin
		},
		show: func(bg uintptr) {
			events = append(events, "show")
		},
		hide: func(bg uintptr) {
			events = append(events, "hide")
		},
		destroy: func(bg uintptr) {
			events = append(events, "destroy")
		},
		disconnect: func(panel uintptr, handlerIDs []uint64) {
			events = append(events, "disconnect")
		},
	}, 999, func() {
		events = append(events, "dismiss")
	})
	ctrl.id = registerWaylandBackdrop(ctrl)
	ctrl.panelHandlers = []uint64{11, 12}

	// First show creates and shows one backdrop per monitor.
	ctrl.show()
	// Repeated show while already shown is a no-op.
	ctrl.show()
	wantShow := []string{"create", "create", "show", "show"}
	if !slices.Equal(events, wantShow) {
		t.Fatalf("after show events = %v, want %v", events, wantShow)
	}

	// Outside click must hide all backdrops BEFORE invoking dismiss.
	events = nil
	ctrl.handleOutsideClick()
	// Second click while already hidden must not fire again.
	ctrl.handleOutsideClick()
	wantClick := []string{"hide", "hide", "dismiss"}
	if !slices.Equal(events, wantClick) {
		t.Fatalf("after outside click events = %v, want %v", events, wantClick)
	}

	// Re-showing reuses existing backdrop windows without recreating them.
	events = nil
	ctrl.show()
	wantReshow := []string{"show", "show"}
	if !slices.Equal(events, wantReshow) {
		t.Fatalf("after reshow events = %v, want %v", events, wantReshow)
	}

	// Hide hides all backdrops cleanly.
	events = nil
	ctrl.hide()
	ctrl.hide()
	wantHide := []string{"hide", "hide"}
	if !slices.Equal(events, wantHide) {
		t.Fatalf("after hide events = %v, want %v", events, wantHide)
	}

	// Destroy disconnects panel signals, destroys all backdrops, unregisters ID, and is idempotent.
	events = nil
	ctrl.destroy()
	ctrl.destroy()
	ctrl.show()
	ctrl.handleOutsideClick()
	wantDestroy := []string{"disconnect", "destroy", "destroy"}
	if !slices.Equal(events, wantDestroy) {
		t.Fatalf("after destroy events = %v, want %v", events, wantDestroy)
	}
	if lookupWaylandBackdrop(ctrl.id) != nil {
		t.Fatal("expected backdrop controller to be unregistered on destroy")
	}
}

func TestWaylandBackdropDestroyFromPanelSignalSkipsDisconnect(t *testing.T) {
	t.Parallel()

	var events []string
	ctrl := newWaylandBackdropController(waylandBackdropOps{
		monitors: func() []uintptr { return []uintptr{1} },
		create:   func(uintptr) uintptr { return 201 },
		show:     func(uintptr) {},
		destroy:  func(uintptr) { events = append(events, "destroy") },
		disconnect: func(uintptr, []uint64) {
			events = append(events, "disconnect")
		},
	}, 999, nil)
	ctrl.id = registerWaylandBackdrop(ctrl)
	ctrl.panelHandlers = []uint64{11}
	ctrl.show()

	ctrl.destroyFromPanelSignal()
	if !slices.Equal(events, []string{"destroy"}) {
		t.Fatalf("destroyFromPanelSignal events = %v, want [destroy]", events)
	}
	if lookupWaylandBackdrop(ctrl.id) != nil {
		t.Fatal("expected controller to be unregistered after destroyFromPanelSignal")
	}
}
