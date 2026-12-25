package cue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// InitialState seeds the Cue window with an Action Cue slot, an active
// inbound cuehelper.ReceiveSnapshot, an outbound cuehelper.SendSnapshot, or combinations thereof.
type InitialState struct {
	Slot       *api.CueSlot
	Receive    *cuehelper.ReceiveSnapshot
	Send       *cuehelper.SendSnapshot
	SendNotice *cuehelper.SendNotice
}

// Signal is a private IPC request to refresh or clear the Cue window.
type Signal struct {
	Context context.Context
	CueID   string
	Send    *cuehelper.SendNotice
	Clear   bool
	Shown   chan<- string
	Handoff chan<- cuehelper.SendNotice
}

type cueWindow struct {
	ctx          context.Context
	cancel       context.CancelFunc
	client       *api.Client
	cfg          config.Desktop
	ctrl         *cuehelper.Controller
	signals      <-chan Signal
	onVisibility func(string)

	expiredSlot chan string
	actionDone  chan struct{}
	opsWake     chan struct{}
	cueWake     chan struct{}

	peerMu    sync.RWMutex
	peerNames map[engineapi.DeviceID]string

	// Main-thread owned UI state.
	win          *mygo.Window
	pill         *ui.Signal[cuehelper.PillState]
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

	activeReceiveID atomic.Value

	activeSendMu sync.Mutex
	activeSend   cuehelper.SendNotice
}

// RunWindow displays the current Cue (receive progress and/or action capsule)
// without activating it. Visibility is reported after the native window is
// shown and the Action Cue capsule has a layout.
func RunWindow(ctx context.Context, client *api.Client, cfg config.Desktop, initial InitialState, signals <-chan Signal, onVisibility func(string)) error {
	w := newCueWindow(ctx, client, cfg, initial, signals, onVisibility)
	defer w.cancel()
	defer w.publish("")

	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	if cfg.ColorMode != "" && cfg.ColorMode != "system" {
		mygo.Theme.SetSource(mygo.ThemeSource(cfg.ColorMode))
	}

	go w.loadPeers()

	mygo.App.OnWindowAllClosed(func() {
		w.animating.Store(false)
		w.publish("")
		w.reply("")
		w.cancel()
		mygo.App.Quit()
	})
	mygo.App.WhenReady(w.onAppReady)
	return mygo.App.Run()
}

func newCueWindow(ctx context.Context, client *api.Client, cfg config.Desktop, initial InitialState, signals <-chan Signal, onVisibility func(string)) *cueWindow {
	runCtx, cancel := context.WithCancel(ctx)
	w := &cueWindow{
		ctx:          runCtx,
		cancel:       cancel,
		client:       client,
		cfg:          cfg,
		signals:      signals,
		onVisibility: onVisibility,
		expiredSlot:  make(chan string, 1),
		actionDone:   make(chan struct{}, 1),
		opsWake:      make(chan struct{}, 1),
		cueWake:      make(chan struct{}, 1),
		peerNames:    map[engineapi.DeviceID]string{},
	}
	duration := time.Duration(cfg.Cue.DurationOrDefault()) * time.Millisecond
	w.ctrl = cuehelper.NewController(duration, cfg.Cue.Shortcut, w.sendKeepAlive)

	now := time.Now()
	if initial.Receive != nil {
		w.ctrl.UpdateReceive(*initial.Receive, now)
		w.activeReceiveID.Store(initial.Receive.OperationID)
	} else {
		w.activeReceiveID.Store("")
	}
	if initial.Send != nil {
		w.ctrl.UpdateSend(*initial.Send, now)
		if initial.Send.Phase == cuehelper.SendPhaseSending {
			notice := cuehelper.SendNotice{
				OperationID: initial.Send.OperationID,
				RequestID:   initial.Send.RequestID,
				TargetName:  initial.Send.TargetName,
				TargetCount: initial.Send.TargetCount,
			}
			if initial.SendNotice != nil {
				notice = *initial.SendNotice
			}
			w.setActiveSend(notice)
		}
	}
	if initial.Slot != nil {
		w.ctrl.Update(*initial.Slot, now)
		w.currentID = initial.Slot.CueID
	}
	return w
}

func (w *cueWindow) setActiveSend(notice cuehelper.SendNotice) {
	w.activeSendMu.Lock()
	w.activeSend = notice
	w.activeSendMu.Unlock()
}

func (w *cueWindow) getActiveSend() cuehelper.SendNotice {
	w.activeSendMu.Lock()
	defer w.activeSendMu.Unlock()
	return w.activeSend
}

func (w *cueWindow) clearActiveSend(opID string) {
	w.activeSendMu.Lock()
	if opID == "" || w.activeSend.OperationID == opID {
		w.activeSend = cuehelper.SendNotice{}
	}
	w.activeSendMu.Unlock()
}

func (w *cueWindow) sendKeepAlive(cueID string) {
	go func() {
		kctx, kcancel := context.WithTimeout(w.ctx, 2*time.Second)
		defer kcancel()
		state, err := w.client.KeepAliveCue(kctx, cueID)
		if err == nil && state.Slot == nil {
			select {
			case w.expiredSlot <- cueID:
			case <-w.ctx.Done():
			}
		}
	}()
}

func (w *cueWindow) wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (w *cueWindow) loadPeers() {
	pctx, pcancel := context.WithTimeout(w.ctx, time.Second)
	defer pcancel()
	st, err := w.client.Status(pctx)
	if err != nil {
		return
	}
	m := make(map[engineapi.DeviceID]string, len(st.Peers))
	for _, p := range st.Peers {
		name := peerDisplayName(p)
		if name != "" {
			m[engineapi.DeviceID(p.ID)] = name
		}
	}
	w.peerMu.Lock()
	w.peerNames = m
	w.peerMu.Unlock()
}

func (w *cueWindow) resolvePeerName(id engineapi.DeviceID) string {
	w.peerMu.RLock()
	name := w.peerNames[id]
	w.peerMu.RUnlock()
	if name != "" {
		return name
	}
	w.loadPeers()
	w.peerMu.RLock()
	name = w.peerNames[id]
	w.peerMu.RUnlock()
	return name
}

func peerDisplayName(p api.PeerStatus) string {
	if p.Name != "" {
		return p.Name
	}
	if p.UserName != "" {
		return p.UserName
	}
	return p.ReportedName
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
	w.ctrl.SetHovered(false, time.Now())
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
	w.ctrl.Close()
	if w.win != nil {
		w.win.Close()
	}
	mygo.App.Quit()
}

func (w *cueWindow) clearCue(id string) {
	if w.nextSlot != nil && id == w.nextSlot.CueID {
		w.nextSlot = nil
	}
	snap := w.ctrl.Snapshot()
	if !w.acting && id != "" && id == w.currentID && snap.Receive == nil && snap.Send == nil {
		w.quit()
	}
}

func (w *cueWindow) syncWindowBounds(snap cuehelper.PillState) {
	if w.win == nil {
		return
	}
	width, height := WindowSize(snap)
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
	w.acting = true
	w.hide()
	go func() {
		work()
		w.actionDone <- struct{}{}
	}()
}

func (w *cueWindow) trigger(cueID, actionKey string) {
	w.beginAction(cueID, func() {
		tctx, tcancel := context.WithTimeout(w.ctx, 15*time.Second)
		defer tcancel()
		var b [12]byte
		_, _ = rand.Read(b[:])
		res, err := w.client.TriggerCue(tctx, api.CueTriggerRequest{
			CueID:     cueID,
			ActionKey: actionKey,
			RequestID: "cue-" + hex.EncodeToString(b[:]),
		})
		if err == nil && res.Triggered && res.Result != nil {
			_ = cuehelper.ExecuteActionOutput(res.Result)
		}
	})
}

func (w *cueWindow) dismiss(cueID string) {
	if cueID == "" {
		w.quit()
		return
	}
	w.beginAction(cueID, func() {
		dctx, dcancel := context.WithTimeout(w.ctx, 2*time.Second)
		defer dcancel()
		_ = w.client.DismissCue(dctx, cueID)
	})
}

func (w *cueWindow) cancelReceive(opID string) {
	if w.acting || w.ctx.Err() != nil {
		return
	}
	w.acting = true
	w.activeReceiveID.Store("")
	w.ctrl.ClearReceive(opID)
	w.hide()
	go func() {
		if opID != "" {
			dctx, dcancel := context.WithTimeout(w.ctx, 2*time.Second)
			defer dcancel()
			_ = w.client.DiscardReceive(dctx, opID)
		}
		w.actionDone <- struct{}{}
	}()
}

func (w *cueWindow) cancelSend(opID, reqID string) {
	if w.acting || w.ctx.Err() != nil {
		return
	}
	w.acting = true
	w.clearActiveSend(opID)
	w.ctrl.ClearSend(opID)
	w.hide()
	go func() {
		if reqID != "" {
			dctx, dcancel := context.WithTimeout(w.ctx, 2*time.Second)
			defer dcancel()
			_ = w.client.CancelSubmission(dctx, reqID)
		}
		w.actionDone <- struct{}{}
	}()
}

func (w *cueWindow) presentSlot(slot *api.CueSlot) {
	if !w.ctrl.Snapshot().IsReceiveMode() {
		w.publish("")
		w.lastBounds = ui.Rect{}
		w.win.SetInputRegion([]mygo.Rectangle{})
	}
	w.currentID = slot.CueID
	w.ctrl.Update(*slot, time.Now())
	w.showPill()
}

func (w *cueWindow) presentReceive(rs cuehelper.ReceiveSnapshot) {
	if w.ctrl.Snapshot().Slot != nil && rs.Phase == cuehelper.ReceivePhaseReceiving {
		w.publish("")
		w.currentID = ""
	}
	w.ctrl.UpdateReceive(rs, time.Now())
	if rs.Phase == cuehelper.ReceivePhaseReceiving {
		w.activeReceiveID.Store(rs.OperationID)
	} else {
		w.activeReceiveID.Store("")
	}
	w.showPill()
}

func (w *cueWindow) presentSend(ss cuehelper.SendSnapshot, notice cuehelper.SendNotice) {
	if w.ctrl.Snapshot().Slot != nil {
		w.publish("")
		w.currentID = ""
	}
	w.ctrl.UpdateSend(ss, time.Now())
	if ss.Phase == cuehelper.SendPhaseSending {
		notice.OperationID = ss.OperationID
		notice.RequestID = ss.RequestID
		w.setActiveSend(notice)
	} else {
		w.clearActiveSend(ss.OperationID)
	}
	w.showPill()
}

func (w *cueWindow) showPill() {
	w.ctrl.SetHovered(w.hovered, time.Now())
	snap := w.ctrl.Snapshot()
	w.syncWindowBounds(snap)
	if !w.win.IsVisible() {
		w.win.ShowInactive()
	}
	w.pill.Set(snap)
	w.animating.Store(true)
}

func (w *cueWindow) onHover(in bool) {
	w.hovered = in
	w.ctrl.SetHovered(in, time.Now())
}

func (w *cueWindow) onLayout(id string, bounds ui.Rect) {
	if w.win == nil || w.acting || !w.win.IsVisible() || w.ctx.Err() != nil {
		return
	}
	wantID := ""
	if snap := w.pill.Peek(); actionVisible(snap) {
		wantID = snap.Slot.CueID
	}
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
	w.ctrl.SetLanguage(i18n.ResolveLanguage(w.cfg.Language, mygo.App.PreferredLanguages()))
	if w.ctx.Err() != nil || w.ctrl.Tick(time.Now()) {
		mygo.App.Quit()
		return
	}
	snap := w.ctrl.Snapshot()
	w.pill = ui.NewSignal(snap)
	width, height := WindowSize(snap)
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
			RenderLivePill(w.pill, PillCallbacks{
				OnTrigger:       w.trigger,
				OnDismiss:       w.dismiss,
				OnCancelReceive: w.cancelReceive,
				OnCancelSend:    w.cancelSend,
				OnHover:         w.onHover,
				onLayout:        w.onLayout,
			})
		}),
	})
	w.win.SetInputRegion([]mygo.Rectangle{})
	w.win.ShowInactive()
	w.animating.Store(true)

	go w.runEventStream()
	go w.runLoop()
}

func (w *cueWindow) runEventStream() {
	for w.ctx.Err() == nil {
		_ = w.client.Events(w.ctx, func(ev api.Event) {
			switch ev.Kind {
			case "operations":
				w.wake(w.opsWake)
			case "cue.updated":
				w.wake(w.cueWake)
			case "cue.cleared":
				if ev.Info != "" {
					select {
					case w.expiredSlot <- ev.Info:
					case <-w.ctx.Done():
					}
				}
			}
		})
		select {
		case <-w.ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (w *cueWindow) reconcileReceive() {
	tracked, _ := w.activeReceiveID.Load().(string)
	rctx, rcancel := context.WithTimeout(w.ctx, time.Second)
	ops, err := w.client.Operations(rctx, api.OperationsFilter{})
	rcancel()
	if err != nil {
		return
	}
	target := selectReceiveOperation(ops, tracked)
	if target == nil {
		if tracked != "" {
			w.activeReceiveID.Store("")
			w.wake(w.cueWake)
		}
		return
	}
	if target.Receive.State == engineapi.ReceiveDiscarded {
		opID := string(target.ID)
		w.activeReceiveID.Store("")
		mygo.RunOnMain(func() {
			w.ctrl.ClearReceive(opID)
			snap := w.ctrl.Snapshot()
			if snap.Slot == nil && !w.acting {
				w.quit()
			} else if !w.acting {
				w.pill.Set(snap)
			}
		})
		return
	}
	rs, ok := cuehelper.ReceiveSnapshotFromOperation(*target, w.resolvePeerName(target.Receive.PeerID))
	if !ok {
		return
	}
	if rs.Phase == cuehelper.ReceivePhaseCompleted {
		w.wake(w.cueWake)
	}
	mygo.RunOnMain(func() {
		if w.acting || w.ctx.Err() != nil {
			return
		}
		w.presentReceive(rs)
	})
}

func selectReceiveOperation(ops []engine.Operation, tracked string) *engine.Operation {
	var foundTracked, activeOp *engine.Operation
	for i := range ops {
		op := &ops[i]
		if op.Kind != engineapi.OperationReceive || op.Receive == nil {
			continue
		}
		if tracked != "" && string(op.ID) == tracked {
			foundTracked = op
		}
		if activeOp == nil && cuehelper.ShouldShowReceiveCue(op.Receive) {
			activeOp = op
		}
	}
	if foundTracked != nil {
		return foundTracked
	}
	return activeOp
}

func (w *cueWindow) reconcileSend(notice cuehelper.SendNotice, fromSignal bool) {
	if notice.OperationID == "" {
		notice = w.getActiveSend()
		if notice.OperationID == "" {
			return
		}
	}
	rctx, rcancel := context.WithTimeout(w.ctx, time.Second)
	op, err := w.client.Operation(rctx, notice.OperationID)
	rcancel()
	if err != nil {
		if fromSignal {
			ss := cuehelper.SendSnapshotFromNotice(notice)
			mygo.RunOnMain(func() {
				if w.acting || w.ctx.Err() != nil {
					return
				}
				w.presentSend(ss, notice)
			})
		}
		return
	}
	ss, ok := cuehelper.SendSnapshotFromOperation(op, w.resolvePeerName, notice)
	if !ok {
		opID := notice.OperationID
		w.clearActiveSend(opID)
		mygo.RunOnMain(func() {
			w.ctrl.ClearSend(opID)
			snap := w.ctrl.Snapshot()
			if snap.Slot == nil && snap.Receive == nil && !w.acting {
				w.quit()
			} else if !w.acting {
				w.pill.Set(snap)
			}
		})
		return
	}
	mygo.RunOnMain(func() {
		if w.acting || w.ctx.Err() != nil {
			return
		}
		w.presentSend(ss, notice)
	})
}

func (w *cueWindow) reconcileCue() {
	cctx, ccancel := context.WithTimeout(w.ctx, time.Second)
	st, err := w.client.Cue(cctx)
	ccancel()
	if err != nil || st.Slot == nil {
		return
	}
	slot := st.Slot
	mygo.RunOnMain(func() {
		if w.acting || w.ctx.Err() != nil || slot.ExpiresAtMs <= time.Now().UnixMilli() || slot.CueID == w.visibleID {
			return
		}
		w.presentSlot(slot)
	})
}

func (w *cueWindow) handleSignal(sig Signal) {
	if sig.Handoff != nil {
		// A running action owns its result until completion. Its surface is
		// already hidden. Finish the action without reopening a queued slot.
		sig.Handoff <- w.getActiveSend()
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
		notice := *sig.Send
		w.setActiveSend(notice)
		w.reconcileSend(notice, true)
		sig.Shown <- ""
		return
	}
	if sig.CueID == "" {
		w.reconcileReceive()
	}
	st, err := w.client.Cue(sig.Context)
	if err != nil || st.Slot == nil || (sig.CueID != "" && st.Slot.CueID != sig.CueID) {
		sig.Shown <- ""
		return
	}
	slot := st.Slot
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
	if !actionVisible(w.pill.Peek()) {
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
	if !w.ctrl.NeedsFastTick() && tickCount%3 != 0 {
		return
	}
	mygo.RunOnMain(func() {
		if !w.animating.Load() || w.ctx.Err() != nil {
			return
		}
		expired, changed := w.ctrl.Advance(time.Now())
		if expired {
			if !w.acting {
				w.quit()
			}
			return
		}
		if !changed {
			return
		}
		snap := w.ctrl.Snapshot()
		previous := w.pill.Peek()
		slotChanged := snap.Slot != nil && snap.Slot.CueID != w.currentID
		if slotChanged {
			w.currentID = snap.Slot.CueID
		}
		if slotChanged || snap.IsMorphing() != previous.IsMorphing() {
			w.syncWindowBounds(snap)
		}
		w.pill.Set(snap)
	})
}

func (w *cueWindow) runLoop() {
	fastTicker := time.NewTicker(16 * time.Millisecond)
	opsPollTicker := time.NewTicker(150 * time.Millisecond)
	defer fastTicker.Stop()
	defer opsPollTicker.Stop()

	var tickCount uint64
	for {
		select {
		case <-w.ctx.Done():
			mygo.RunOnMain(w.quit)
			return
		case id := <-w.expiredSlot:
			mygo.RunOnMain(func() { w.clearCue(id) })
		case <-w.opsWake:
			w.reconcileReceive()
			w.reconcileSend(cuehelper.SendNotice{}, false)
		case <-opsPollTicker.C:
			if tracked, _ := w.activeReceiveID.Load().(string); tracked != "" {
				w.reconcileReceive()
			}
			if w.getActiveSend().OperationID != "" {
				w.reconcileSend(cuehelper.SendNotice{}, false)
			}
		case <-w.cueWake:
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
	rects := make([]mygo.Rectangle, 0, PillHeight)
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
	y := max(wa.Y+wa.Height-PillHeight-48-ShadowPadTop, wa.Y+8)
	return x, y
}
