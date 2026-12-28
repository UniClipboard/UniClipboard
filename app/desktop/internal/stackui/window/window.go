// Package window hosts the ephemeral native Floating Stack overlay.
package window

import (
	"context"
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	stackapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

// Signal delivers state updates or close requests from Helper IPC into the
// ephemeral Floating Stack window process.
type Signal struct {
	Snapshot stack.Snapshot
	Close    bool
}

type stackWindow struct {
	ctx      context.Context
	cancel   context.CancelFunc
	language string
	signals  <-chan Signal
	actions  stackui.Callbacks
	native   quickpanel.Platform

	// The active projection, animator, and native geometry belong to the UI thread.
	snap         stack.Snapshot
	mode         stack.DisplayMode
	cat          stackui.CatAnimator
	view         stackui.ViewState
	reduceMotion bool
	lang         string
	win          *mygo.Window
	lastW        int
	lastH        int
	lastX        int
	lastY        int
	lastBounds   ui.Rect
	closing      bool
}

// RunWindow displays the ephemeral Floating Stack overlay (cursor-following
// click-through cards or clickable bottom control bar) without taking focus,
// and exits cleanly when the session ends.
func RunWindow(ctx context.Context, language, colorMode string, initial stack.Snapshot, signals <-chan Signal, actions stackui.Callbacks) error {
	runCtx, cancel := context.WithCancel(ctx)
	w := &stackWindow{
		ctx:      runCtx,
		cancel:   cancel,
		language: language,
		signals:  signals,
		actions:  actions,
		native:   quickpanel.NewNative(),
		snap:     initial,
	}
	defer w.cancel()

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if colorMode != "" && colorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(colorMode))
	}

	mygo.App.OnWindowAllClosed(func() {
		w.cancel()
		mygo.App.Quit()
	})
	mygo.App.WhenReady(w.onAppReady)
	return mygo.App.Run()
}

func (w *stackWindow) onAppReady() {
	w.lang = i18n.ResolveLanguage(w.language, mygo.App.PreferredLanguages())
	w.cat.Trigger(w.snap.LastEvent, time.Now())
	w.actions.OnLayout = w.onBarLayout

	displays := currentDisplays()
	cursor, hasCursor, targetRect := w.samplePointerAndTarget(displays)
	canPos := len(displays) > 0
	w.mode = stackapp.SelectDisplayMode(w.snap, hasCursor, canPos)
	w.view = stackui.NewViewState(w.mode, w.snap, w.cat.Frame(time.Now(), false))

	width, height := stackui.WindowSize(w.mode, w.snap)
	x, y, _ := w.resolvePosition(w.mode, width, height, cursor, targetRect, displays)
	w.lastW, w.lastH, w.lastX, w.lastY = width, height, x, y

	w.win = windowchrome.NewFramelessWindow(mygo.WindowOptions{
		Title:         "Unic Floating Stack",
		Width:         width,
		Height:        height,
		X:             x,
		Y:             y,
		Hidden:        true,
		Panel:         true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		Transparent:   true,
		DisableShadow: true,
		DisableResize: true,
		// Windows blocks SetBounds moves while DisableMove is set.
		DisableMove:       runtime.GOOS != "windows",
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content: ui.View(func() {
			c := ui.Current()
			ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(reduced, _ bool) {
				w.reduceMotion = reduced
				w.view.Cat.Set(w.cat.Frame(c.Now(), reduced))
			})
			w.view.Render(w.lang, w.actions)
		}),
	})
	if w.mode == stack.DisplayCursorStack {
		w.win.SetInputRegion([]mygo.Rectangle{})
	}
	w.win.ShowInactive()
	go w.runLoop()
}

func (w *stackWindow) onBarLayout(bounds ui.Rect) {
	if w.win == nil || w.mode != stack.DisplayControlBar || bounds == w.lastBounds || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	w.lastBounds = bounds
	w.win.SetInputRegion([]mygo.Rectangle{{
		X:      int(math.Floor(float64(bounds.X))),
		Y:      int(math.Floor(float64(bounds.Y))),
		Width:  int(math.Ceil(float64(bounds.W))),
		Height: int(math.Ceil(float64(bounds.H))),
	}})
}

func (w *stackWindow) runLoop() {
	ticker := time.NewTicker(33 * time.Millisecond)
	defer ticker.Stop()

	var tickCount uint64
	for {
		select {
		case <-w.ctx.Done():
			mygo.RunOnMain(w.quit)
			return
		case sig, ok := <-w.signals:
			if !ok {
				mygo.RunOnMain(w.quit)
				return
			}
			mygo.RunOnMain(func() { w.applySignal(sig) })
		case <-ticker.C:
			tickCount++
			mygo.RunOnMain(func() { w.onTick(tickCount) })
		}
	}
}

func (w *stackWindow) applySignal(sig Signal) {
	if w.closing {
		return
	}
	if sig.Close || !sig.Snapshot.Active {
		if sig.Snapshot.LastEvent == stack.EventCompleted {
			w.snap = sig.Snapshot
			w.closing = true
			w.view.Snapshot.Set(sig.Snapshot)
			time.AfterFunc(550*time.Millisecond, func() { mygo.RunOnMain(w.quit) })
			return
		}
		w.quit()
		return
	}

	now := time.Now()
	displays := currentDisplays()
	cursor, hasCursor, targetRect := w.samplePointerAndTarget(displays)
	nextMode := stackapp.SelectDisplayMode(sig.Snapshot, hasCursor, len(displays) > 0)

	w.snap = sig.Snapshot
	w.mode = nextMode
	w.cat.Trigger(sig.Snapshot.LastEvent, now)

	if w.win != nil {
		if nextMode == stack.DisplayCursorStack {
			w.lastBounds = ui.Rect{}
			w.win.SetInputRegion([]mygo.Rectangle{})
		}
		w.syncBounds(nextMode, sig.Snapshot, cursor, targetRect, displays)
		w.view.Snapshot.Set(w.snap)
		w.view.Mode.Set(w.mode)
		w.view.Cat.Set(w.cat.Frame(now, w.reduceMotion))
	}
}

func (w *stackWindow) onTick(tickCount uint64) {
	if w.win == nil || w.closing {
		return
	}
	now := time.Now()
	if w.mode == stack.DisplayCursorStack {
		displays := currentDisplays()
		if cursor, hasCursor, _ := w.samplePointerAndTarget(displays); hasCursor {
			w.syncBounds(w.mode, w.snap, cursor, nil, displays)
		}
	}
	if w.cat.NeedsFastTick(now, w.reduceMotion) || tickCount%18 == 0 {
		w.view.Cat.Set(w.cat.Frame(now, w.reduceMotion))
	}
}

func (w *stackWindow) syncBounds(mode stack.DisplayMode, snap stack.Snapshot, cursor quickpanel.Point, targetRect *quickpanel.Rect, displays []quickpanel.Display) {
	width, height := stackui.WindowSize(mode, snap)
	x, y, ok := w.resolvePosition(mode, width, height, cursor, targetRect, displays)
	if !ok {
		x, y = w.lastX, w.lastY
	}
	if width == w.lastW && height == w.lastH && x == w.lastX && y == w.lastY {
		return
	}
	w.lastW, w.lastH, w.lastX, w.lastY = width, height, x, y
	w.win.SetBounds(mygo.Rectangle{X: x, Y: y, Width: width, Height: height})
}

func (w *stackWindow) resolvePosition(mode stack.DisplayMode, width, height int, cursor quickpanel.Point, targetRect *quickpanel.Rect, displays []quickpanel.Display) (int, int, bool) {
	if mode == stack.DisplayCursorStack {
		return ResolveCursorStackPosition(cursor, width, height, displays)
	}
	return ResolveControlBarPosition(width, height, targetRect, 0, displays)
}

func (w *stackWindow) samplePointerAndTarget(displays []quickpanel.Display) (cursor quickpanel.Point, hasCursor bool, targetRect *quickpanel.Rect) {
	resolver, ok := w.native.(quickpanel.PositionResolver)
	if !ok {
		return quickpanel.Point{}, false, nil
	}
	anchor, ok := resolver.CapturePlacement(quickpanel.PositionCursor, quickpanel.Target{})
	if !ok {
		return quickpanel.Point{}, false, nil
	}
	if !anchor.Logical {
		if anchor.HasCursor {
			anchor.Cursor, _, anchor.HasCursor = quickpanel.PhysicalPointToDIP(anchor.Cursor, anchor.Monitors, displays)
		}
		if anchor.HasWindow {
			anchor.Window, _, anchor.HasWindow = quickpanel.PhysicalRectToDIP(anchor.Window, anchor.Monitors, displays)
		}
	}
	if anchor.HasWindow && anchor.Window.Width > 0 && anchor.Window.Height > 0 {
		r := anchor.Window
		targetRect = &r
	}
	return anchor.Cursor, anchor.HasCursor, targetRect
}

func (w *stackWindow) quit() {
	if w.win != nil {
		w.win.SetInputRegion([]mygo.Rectangle{})
		w.win.Hide()
		w.win.Close()
		w.win = nil
	}
	mygo.App.Quit()
}

func currentDisplays() []quickpanel.Display {
	raw := mygo.Screen.Displays()
	if len(raw) == 0 {
		primary := mygo.Screen.PrimaryDisplay()
		if primary.Bounds.Width > 0 || primary.WorkArea.Width > 0 {
			raw = []mygo.Display{primary}
		}
	}
	out := make([]quickpanel.Display, 0, len(raw))
	for _, d := range raw {
		out = append(out, quickpanel.Display{
			ID: d.ID,
			Bounds: quickpanel.Rect{
				X: d.Bounds.X, Y: d.Bounds.Y, Width: d.Bounds.Width, Height: d.Bounds.Height,
			},
			WorkArea: quickpanel.Rect{
				X: d.WorkArea.X, Y: d.WorkArea.Y, Width: d.WorkArea.Width, Height: d.WorkArea.Height,
			},
			ScaleFactor: d.ScaleFactor,
			Primary:     d.Primary,
		})
	}
	return out
}
