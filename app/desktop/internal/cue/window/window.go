// Package window hosts the native non-activating Cue overlay.
package window

import (
	"context"
	"math"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	cueapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Signal is a private IPC request to refresh or clear the Cue window.
type Signal struct {
	Context context.Context
	CueID   string
	Send    *cuemodel.SendNotice
	Clear   bool
	Shown   chan<- string
	Handoff chan<- cuemodel.SendNotice
}

type cueWindow struct {
	ctx          context.Context
	session      *cueapp.Session
	language     string
	signals      <-chan Signal
	onVisibility func(string)

	actionDone chan struct{}

	// Main-thread owned UI state.
	win          *mygo.Window
	pill         *ui.Signal[cuemodel.PillState]
	hovered      bool
	animating    atomic.Bool
	acting       bool
	nextSlot     *api.CueSlot
	refreshReply chan<- string
	lastBounds   ui.Rect
	lastWinW     int
	lastWinH     int
	currentID    string
	visibleID    string
}

// RunWindow displays the current Cue (receive progress and/or action capsule)
// without activating it. Visibility is reported after the native window is
// shown and the Action Cue capsule has a layout.
func RunWindow(session *cueapp.Session, language, colorMode, initialID string, signals <-chan Signal, onVisibility func(string)) error {
	defer session.Stop()
	w := &cueWindow{
		ctx:          session.Context(),
		session:      session,
		language:     language,
		currentID:    initialID,
		signals:      signals,
		onVisibility: onVisibility,
		actionDone:   make(chan struct{}, 1),
	}
	defer w.publish("")

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if colorMode != "" && colorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(colorMode))
	}

	go w.session.LoadPeers()

	mygo.App.OnWindowAllClosed(func() {
		w.animating.Store(false)
		w.publish("")
		w.reply("")
		session.Stop()
		mygo.App.Quit()
	})
	mygo.App.WhenReady(w.onAppReady)
	return mygo.App.Run()
}

func (w *cueWindow) publish(id string) {
	if w.visibleID != id {
		w.visibleID = id
		w.onVisibility(id)
	}
}

func (w *cueWindow) reply(id string) {
	if w.refreshReply != nil {
		w.refreshReply <- id
		w.refreshReply = nil
	}
}

func (w *cueWindow) hide() {
	w.animating.Store(false)
	w.hovered = false
	w.session.SetHovered(false, time.Now())
	w.publish("")
	w.reply("")
	w.lastBounds = ui.Rect{}
	if w.win != nil {
		w.win.SetInputRegion([]mygo.Rectangle{})
		w.win.Hide()
	}
}

func (w *cueWindow) quit() {
	w.hide()
	w.session.Close()
	if w.win != nil {
		w.win.Close()
	}
	mygo.App.Quit()
}

func (w *cueWindow) clearCue(id string) {
	if w.nextSlot != nil && id == w.nextSlot.CueID {
		w.nextSlot = nil
	}
	snap := w.session.Snapshot()
	if !w.acting && id != "" && id == w.currentID && snap.Receive == nil && snap.Send == nil {
		w.quit()
	}
}

func (w *cueWindow) syncWindowBounds(snap cuemodel.PillState) {
	if w.win == nil {
		return
	}
	width, height := cue.WindowSize(snap)
	if width == w.lastWinW && height == w.lastWinH {
		return
	}
	w.lastWinW, w.lastWinH = width, height
	x, y := bottomCenterPosition(width)
	w.win.SetBounds(mygo.Rectangle{X: x, Y: y, Width: width, Height: height})
}

func (w *cueWindow) beginAction(cueID string, work func()) {
	if w.acting || cueID != w.visibleID || w.ctx.Err() != nil {
		return
	}
	w.startAction(work)
}

func (w *cueWindow) startAction(work func()) {
	w.acting = true
	w.hide()
	go func() {
		work()
		w.actionDone <- struct{}{}
	}()
}

func (w *cueWindow) trigger(cueID, actionKey string) {
	w.beginAction(cueID, func() { w.session.Activate(cueID, actionKey) })
}

func (w *cueWindow) dismiss(cueID string) {
	if cueID == "" {
		w.quit()
		return
	}
	w.beginAction(cueID, func() { w.session.Dismiss(cueID) })
}

func (w *cueWindow) cancelReceive(opID string) {
	if w.acting || w.ctx.Err() != nil {
		return
	}
	w.session.StopReceive(opID)
	w.startAction(func() { w.session.Discard(opID) })
}

func (w *cueWindow) cancelSend(opID, reqID string) {
	if w.acting || w.ctx.Err() != nil {
		return
	}
	w.session.StopSend(opID)
	w.startAction(func() { w.session.Cancel(reqID) })
}

func (w *cueWindow) presentSlot(slot *api.CueSlot) {
	if !w.session.Snapshot().IsReceiveMode() {
		w.publish("")
		w.lastBounds = ui.Rect{}
		w.win.SetInputRegion([]mygo.Rectangle{})
	}
	w.currentID = slot.CueID
	w.session.Update(*slot, time.Now())
	w.showPill()
}

func (w *cueWindow) presentReceive(rs cuemodel.ReceiveSnapshot) {
	if w.session.Snapshot().Slot != nil && rs.Phase == cuemodel.ReceivePhaseReceiving {
		w.publish("")
		w.currentID = ""
	}
	w.session.PresentReceive(rs)
	w.showPill()
}

func (w *cueWindow) presentSend(ss cuemodel.SendSnapshot, notice cuemodel.SendNotice) {
	if w.session.Snapshot().Slot != nil {
		w.publish("")
		w.currentID = ""
	}
	w.session.PresentSend(ss, notice)
	w.showPill()
}

func (w *cueWindow) showPill() {
	w.session.SetHovered(w.hovered, time.Now())
	snap := w.session.Snapshot()
	w.syncWindowBounds(snap)
	if !w.win.IsVisible() {
		w.win.ShowInactive()
	}
	w.pill.Set(snap)
	w.animating.Store(true)
}

func (w *cueWindow) onHover(in bool) {
	w.hovered = in
	w.session.SetHovered(in, time.Now())
}

func (w *cueWindow) onLayout(id string, bounds ui.Rect) {
	if w.win == nil || w.acting || !w.win.IsVisible() || w.ctx.Err() != nil {
		return
	}
	wantID := w.pill.Peek().PaintedActionID()
	if id != wantID {
		return
	}
	if bounds != w.lastBounds {
		w.lastBounds = bounds
		w.win.SetInputRegion(pillInputRegion(bounds))
	}
	if id != "" && id == w.currentID {
		w.publish(id)
		w.reply(id)
		return
	}
	if id == "" {
		w.reply("")
	}
}

func (w *cueWindow) onAppReady() {
	w.session.SetLanguage(i18n.ResolveLanguage(w.language, mygo.App.PreferredLanguages()))
	if w.ctx.Err() != nil || w.session.Tick(time.Now()) {
		mygo.App.Quit()
		return
	}
	snap := w.session.Snapshot()
	w.pill = ui.NewSignal(snap)
	width, height := cue.WindowSize(snap)
	w.lastWinW, w.lastWinH = width, height
	x, y := bottomCenterPosition(width)
	w.win = windowchrome.NewFramelessWindow(mygo.WindowOptions{
		Title:             "Unic Cue",
		Width:             width,
		Height:            height,
		X:                 x,
		Y:                 y,
		Hidden:            true,
		Panel:             true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		Transparent:       true,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMove:       true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content: ui.View(func() {
			cue.RenderLivePill(w.pill, cue.PillCallbacks{
				OnTrigger:       w.trigger,
				OnDismiss:       w.dismiss,
				OnCancelReceive: w.cancelReceive,
				OnCancelSend:    w.cancelSend,
				OnHover:         w.onHover,
				OnLayout:        w.onLayout,
			})
		}),
	})
	w.win.SetInputRegion([]mygo.Rectangle{})
	w.win.ShowInactive()
	w.animating.Store(true)

	go w.session.Watch()
	go w.runLoop()
}

func (w *cueWindow) reconcileReceive() {
	rs, ok := w.session.ReadReceive()
	if !ok {
		return
	}
	mygo.RunOnMain(func() {
		if rs.Phase == cuemodel.ReceivePhaseNone {
			w.session.ClearReceive(rs.OperationID)
			if w.acting {
				return
			}
			snap := w.session.Snapshot()
			if snap.Slot == nil {
				w.quit()
			} else {
				w.pill.Set(snap)
			}
			return
		}
		if w.acting || w.ctx.Err() != nil {
			return
		}
		w.presentReceive(rs)
	})
}

func (w *cueWindow) reconcileSend(in *cuemodel.SendNotice) {
	ss, notice, ok := w.session.ReadSend(in)
	if !ok {
		return
	}
	mygo.RunOnMain(func() {
		if ss.Phase == cuemodel.SendPhaseNone {
			w.session.ClearSend(ss.OperationID)
			if w.acting {
				return
			}
			snap := w.session.Snapshot()
			if snap.Slot == nil && snap.Receive == nil {
				w.quit()
			} else {
				w.pill.Set(snap)
			}
			return
		}
		if w.acting || w.ctx.Err() != nil {
			return
		}
		w.presentSend(ss, notice)
	})
}

func (w *cueWindow) reconcileCue() {
	ctx, cancel := context.WithTimeout(w.ctx, time.Second)
	slot := w.session.ReadSlot(ctx, "")
	cancel()
	if slot == nil {
		return
	}
	mygo.RunOnMain(func() {
		if w.acting || w.ctx.Err() != nil || slot.ExpiresAtMs <= time.Now().UnixMilli() || slot.CueID == w.visibleID {
			return
		}
		w.presentSlot(slot)
	})
}

func (w *cueWindow) handleSignal(sig Signal) {
	if sig.Handoff != nil {
		// Finish a running action without reopening a queued slot.
		sig.Handoff <- w.session.ActiveSend()
		mygo.RunOnMain(func() {
			w.nextSlot = nil
			if !w.acting {
				w.quit()
			}
		})
		return
	}
	if sig.Clear {
		mygo.RunOnMain(func() { w.clearCue(sig.CueID) })
		return
	}
	if sig.Send != nil {
		w.reconcileSend(sig.Send)
		sig.Shown <- ""
		return
	}
	if sig.CueID == "" {
		w.reconcileReceive()
	}
	slot := w.session.ReadSlot(sig.Context, sig.CueID)
	if slot == nil {
		sig.Shown <- ""
		return
	}
	mygo.RunOnMain(func() {
		w.applySignalSlot(sig, slot)
	})
}

func (w *cueWindow) applySignalSlot(sig Signal, slot *api.CueSlot) {
	if sig.Context.Err() != nil || slot.ExpiresAtMs <= time.Now().UnixMilli() {
		sig.Shown <- ""
		return
	}
	if w.acting {
		if slot.CueID != w.currentID {
			w.nextSlot = slot
		}
		sig.Shown <- ""
		return
	}
	if slot.CueID == w.visibleID {
		sig.Shown <- w.visibleID
		return
	}
	w.reply("")
	w.refreshReply = sig.Shown
	if slot.CueID != w.currentID {
		w.presentSlot(slot)
	}
	if !w.pill.Peek().ActionVisible() {
		// A receive may keep the action queued without changing the painted layout.
		w.reply("")
	}
}

func (w *cueWindow) handleActionDone() {
	if w.ctx.Err() != nil {
		return
	}
	w.acting = false
	slot := w.nextSlot
	w.nextSlot = nil
	if slot != nil && slot.ExpiresAtMs > time.Now().UnixMilli() {
		w.presentSlot(slot)
		return
	}
	w.quit()
}

func (w *cueWindow) handleTick(tickCount uint64) {
	if !w.animating.Load() {
		return
	}
	if !w.session.NeedsFastTick() && tickCount%3 != 0 {
		return
	}
	mygo.RunOnMain(func() {
		if !w.animating.Load() || w.ctx.Err() != nil {
			return
		}
		expired, changed := w.session.Advance(time.Now())
		if expired {
			if !w.acting {
				w.quit()
			}
			return
		}
		if !changed {
			return
		}
		snap := w.session.Snapshot()
		if snap.Slot != nil && snap.Slot.CueID != w.currentID {
			w.currentID = snap.Slot.CueID
		}
		w.syncWindowBounds(snap)
		w.pill.Set(snap)
	})
}

func (w *cueWindow) runLoop() {
	fastTicker := time.NewTicker(16 * time.Millisecond)
	opsPollTicker := time.NewTicker(150 * time.Millisecond)
	defer fastTicker.Stop()
	defer opsPollTicker.Stop()

	expired, operations, slots := w.session.Changes()
	var tickCount uint64
	for {
		select {
		case <-w.ctx.Done():
			mygo.RunOnMain(w.quit)
			return
		case id := <-expired:
			mygo.RunOnMain(func() { w.clearCue(id) })
		case <-operations:
			w.reconcileReceive()
			w.reconcileSend(nil)
		case <-opsPollTicker.C:
			if w.session.Receiving() {
				w.reconcileReceive()
			}
			if w.session.Sending() {
				w.reconcileSend(nil)
			}
		case <-slots:
			w.reconcileCue()
		case <-w.actionDone:
			mygo.RunOnMain(w.handleActionDone)
		case sig, ok := <-w.signals:
			if !ok {
				mygo.RunOnMain(w.quit)
				return
			}
			w.handleSignal(sig)
		case <-fastTicker.C:
			tickCount++
			w.handleTick(tickCount)
		}
	}
}

// Native input regions are unions of rectangles. Combine adjacent rows with
// equal widths so the transparent shadow and rounded corners pass input through.
func pillInputRegion(bounds ui.Rect) []mygo.Rectangle {
	left, top := float64(bounds.X), float64(bounds.Y)
	right := left + float64(bounds.W)
	bottom := top + float64(bounds.H)
	radius := min(float64(bounds.W), float64(bounds.H)) / 2
	rects := make([]mygo.Rectangle, 0, cue.PillHeight)
	for y := int(math.Ceil(top)); y < int(math.Floor(bottom)); y++ {
		inset := 0.0
		dist := min(float64(y)+0.5-top, bottom-float64(y)-0.5)
		if dist < radius {
			delta := radius - dist
			inset = radius - math.Sqrt(radius*radius-delta*delta)
		}
		x := int(math.Ceil(left + inset))
		width := int(math.Floor(right-inset)) - x
		if width <= 0 {
			continue
		}
		if n := len(rects); n > 0 {
			last := &rects[n-1]
			if last.X == x && last.Width == width && last.Y+last.Height == y {
				last.Height++
				continue
			}
		}
		rects = append(rects, mygo.Rectangle{X: x, Y: y, Width: width, Height: 1})
	}
	return rects
}

func bottomCenterPosition(winW int) (int, int) {
	disp := mygo.Screen.PrimaryDisplay()
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return 0, 0
	}
	x := wa.X + (wa.Width-winW)/2
	// Position so the visible 44px pill itself floats 48 DIPs above the bottom
	// of the work area, accounting for the transparent top shadow padding.
	y := max(wa.Y+wa.Height-cue.PillHeight-48-cue.ShadowPadTop, wa.Y+8)
	return x, y
}
