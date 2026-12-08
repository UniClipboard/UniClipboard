package windowchrome

import "sync"

type waylandBackdropOps struct {
	monitors   func() []uintptr
	create     func(monitor uintptr) uintptr
	show       func(bg uintptr)
	hide       func(bg uintptr)
	destroy    func(bg uintptr)
	disconnect func(panel uintptr, handlerIDs []uint64)
}

type waylandBackdropController struct {
	mu            sync.Mutex
	id            uintptr
	panel         uintptr
	panelHandlers []uint64
	ops           waylandBackdropOps
	onDismiss     func()
	windows       []uintptr
	shown         bool
	destroyed     bool
}

var (
	backdropRegMu  sync.Mutex
	backdropNextID uintptr = 1
	backdropByID           = map[uintptr]*waylandBackdropController{}
)

func registerWaylandBackdrop(ctrl *waylandBackdropController) uintptr {
	backdropRegMu.Lock()
	defer backdropRegMu.Unlock()
	id := backdropNextID
	backdropNextID++
	backdropByID[id] = ctrl
	return id
}

func lookupWaylandBackdrop(id uintptr) *waylandBackdropController {
	backdropRegMu.Lock()
	defer backdropRegMu.Unlock()
	return backdropByID[id]
}

func unregisterWaylandBackdrop(id uintptr) {
	if id == 0 {
		return
	}
	backdropRegMu.Lock()
	delete(backdropByID, id)
	backdropRegMu.Unlock()
}

func newWaylandBackdropController(ops waylandBackdropOps, panel uintptr, onDismiss func()) *waylandBackdropController {
	return &waylandBackdropController{
		panel:     panel,
		ops:       ops,
		onDismiss: onDismiss,
	}
}

func (c *waylandBackdropController) show() {
	c.mu.Lock()
	if c.destroyed || c.shown {
		c.mu.Unlock()
		return
	}
	if len(c.windows) == 0 && c.ops.monitors != nil && c.ops.create != nil {
		for _, m := range c.ops.monitors() {
			if bg := c.ops.create(m); bg != 0 {
				c.windows = append(c.windows, bg)
			}
		}
	}
	windows := append([]uintptr(nil), c.windows...)
	c.shown = len(windows) > 0
	showFn := c.ops.show
	c.mu.Unlock()

	if showFn != nil {
		for _, bg := range windows {
			showFn(bg)
		}
	}
}

func (c *waylandBackdropController) hide() {
	c.mu.Lock()
	if c.destroyed || !c.shown {
		c.mu.Unlock()
		return
	}
	windows := append([]uintptr(nil), c.windows...)
	c.shown = false
	hideFn := c.ops.hide
	c.mu.Unlock()

	if hideFn != nil {
		for _, bg := range windows {
			hideFn(bg)
		}
	}
}

func (c *waylandBackdropController) handleOutsideClick() {
	c.mu.Lock()
	if c.destroyed || !c.shown {
		c.mu.Unlock()
		return
	}
	windows := append([]uintptr(nil), c.windows...)
	c.shown = false
	hideFn := c.ops.hide
	onDismiss := c.onDismiss
	c.mu.Unlock()

	// Hide immediately before running the dismiss callback so the backdrop can never
	// block subsequent pointer input even if dismissal settles asynchronously.
	if hideFn != nil {
		for _, bg := range windows {
			hideFn(bg)
		}
	}
	if onDismiss != nil {
		onDismiss()
	}
}

func (c *waylandBackdropController) destroy() {
	c.cleanup(true)
}

func (c *waylandBackdropController) destroyFromPanelSignal() {
	c.cleanup(false)
}

func (c *waylandBackdropController) cleanup(disconnectPanel bool) {
	c.mu.Lock()
	if c.destroyed {
		c.mu.Unlock()
		return
	}
	c.destroyed = true
	c.shown = false
	id := c.id
	panel := c.panel
	handlers := c.panelHandlers
	c.panelHandlers = nil
	windows := c.windows
	c.windows = nil
	destroyFn := c.ops.destroy
	disconnectFn := c.ops.disconnect
	c.mu.Unlock()

	unregisterWaylandBackdrop(id)
	if disconnectPanel && disconnectFn != nil && panel != 0 && len(handlers) > 0 {
		disconnectFn(panel, handlers)
	}
	if destroyFn != nil {
		for _, bg := range windows {
			destroyFn(bg)
		}
	}
}
