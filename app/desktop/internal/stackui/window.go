package stackui

import (
	"context"
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Signal delivers state updates or close requests from Helper IPC into the
// ephemeral Floating Stack window process.
type Signal struct {
	Snapshot stackhelper.Snapshot
	Close    bool
}

// Actions connects clickable bottom control bar buttons back to Helper IPC.
type Actions struct {
	Prev  func()
	Next  func()
	Paste func()
	Skip  func()
	Exit  func()
}

type stackWindow struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cfg     config.Desktop
	signals <-chan Signal
	actions Actions
	native  quickpanel.Platform

	// The active projection, animator, and native geometry belong to the UI thread.
	snap         stackhelper.Snapshot
	mode         DisplayMode
	cat          CatAnimator
	view         stackViewState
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
func RunWindow(ctx context.Context, cfg config.Desktop, initial stackhelper.Snapshot, signals <-chan Signal, actions Actions) error {
	runCtx, cancel := context.WithCancel(ctx)
	w := &stackWindow{
		ctx:     runCtx,
		cancel:  cancel,
		cfg:     cfg,
		signals: signals,
		actions: actions,
		native:  quickpanel.NewNative(),
		snap:    initial,
	}
	defer w.cancel()

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if cfg.ColorMode != "" && cfg.ColorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(cfg.ColorMode))
	}

	mygo.App.OnWindowAllClosed(func() {
		w.cancel()
		mygo.App.Quit()
	})
	mygo.App.WhenReady(w.onAppReady)
	return mygo.App.Run()
}

func (w *stackWindow) onAppReady() {
	w.lang = i18n.ResolveLanguage(w.cfg.Language, mygo.App.PreferredLanguages())
	w.cat.Trigger(w.snap.LastEvent, time.Now())

	displays := currentDisplays()
	cursor, hasCursor, targetRect := w.samplePointerAndTarget(displays)
	canPos := len(displays) > 0
	w.mode = SelectDisplayMode(w.snap, hasCursor, canPos)
	w.view = newStackViewState(w.mode, w.snap, w.cat.Frame(time.Now(), false))

	width, height := WindowSize(w.mode, w.snap)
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
				w.view.cat.Set(w.cat.Frame(c.Now(), reduced))
			})
			renderStack(w.view, w.lang, Callbacks{
				OnPrev:   w.actions.Prev,
				OnNext:   w.actions.Next,
				OnPaste:  w.actions.Paste,
				OnSkip:   w.actions.Skip,
				OnExit:   w.actions.Exit,
				onLayout: w.onBarLayout,
			})
		}),
	})
	if w.mode == DisplayCursorStack {
		w.win.SetInputRegion([]mygo.Rectangle{})
	}
	w.win.ShowInactive()
	go w.runLoop()
}

func (w *stackWindow) onBarLayout(bounds ui.Rect) {
	if w.win == nil || w.mode != DisplayControlBar || bounds == w.lastBounds || bounds.W <= 0 || bounds.H <= 0 {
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
		if sig.Snapshot.LastEvent == stackhelper.EventCompleted {
			w.snap = sig.Snapshot
			w.closing = true
			w.view.snapshot.Set(sig.Snapshot)
			time.AfterFunc(550*time.Millisecond, func() { mygo.RunOnMain(w.quit) })
			return
		}
		w.quit()
		return
	}

	now := time.Now()
	displays := currentDisplays()
	cursor, hasCursor, targetRect := w.samplePointerAndTarget(displays)
	nextMode := SelectDisplayMode(sig.Snapshot, hasCursor, len(displays) > 0)

	w.snap = sig.Snapshot
	w.mode = nextMode
	w.cat.Trigger(sig.Snapshot.LastEvent, now)

	if w.win != nil {
		if nextMode == DisplayCursorStack {
			w.lastBounds = ui.Rect{}
			w.win.SetInputRegion([]mygo.Rectangle{})
		}
		w.syncBounds(nextMode, sig.Snapshot, cursor, targetRect, displays)
		w.view.snapshot.Set(w.snap)
		w.view.mode.Set(w.mode)
		w.view.cat.Set(w.cat.Frame(now, w.reduceMotion))
	}
}

func (w *stackWindow) onTick(tickCount uint64) {
	if w.win == nil || w.closing {
		return
	}
	now := time.Now()
	if w.mode == DisplayCursorStack {
		displays := currentDisplays()
		if cursor, hasCursor, _ := w.samplePointerAndTarget(displays); hasCursor {
			w.syncBounds(w.mode, w.snap, cursor, nil, displays)
		}
	}
	if w.cat.NeedsFastTick(now, w.reduceMotion) || tickCount%18 == 0 {
		w.view.cat.Set(w.cat.Frame(now, w.reduceMotion))
	}
}

func (w *stackWindow) syncBounds(mode DisplayMode, snap stackhelper.Snapshot, cursor quickpanel.Point, targetRect *quickpanel.Rect, displays []quickpanel.Display) {
	width, height := WindowSize(mode, snap)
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

func (w *stackWindow) resolvePosition(mode DisplayMode, width, height int, cursor quickpanel.Point, targetRect *quickpanel.Rect, displays []quickpanel.Display) (int, int, bool) {
	if mode == DisplayCursorStack {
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
