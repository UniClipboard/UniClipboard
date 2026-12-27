package cue

import (
	"context"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// presentation owns all resources specific to one visible interval. A posted
// tick or input callback can outlive its native window, but not reuse it.
type presentation struct {
	owner       *Coordinator
	ctx         context.Context
	revision    uint64
	ctrl        *Controller
	surface     Surface
	tick        *time.Timer
	stopRenewal context.CancelFunc
	prefs       Preferences
	slot        *api.CueSlot
	state       model.PillState
}

func (c *Coordinator) apply(ctx context.Context, u update, rev uint64) time.Time {
	if u.reset || c.IsSuppressed() {
		c.hide()
		return time.Time{}
	}
	now := time.Now()
	if u.slot != nil && now.UnixMilli() >= u.slot.ExpiresAtMs {
		u.slot = nil
	}
	if u.slot == nil && u.receive == nil && u.send == nil {
		c.clearAction()
		return time.Time{}
	}
	p := c.view
	if p == nil {
		p = &presentation{owner: c, ctx: ctx}
		p.ctrl = NewController(time.Duration(u.prefs.DurationOrDefault())*time.Millisecond, u.prefs.Shortcut, p.keepAlive)
		p.surface = c.open(Input{Hover: p.hover, Activate: p.activate, Dismiss: p.dismiss, Lost: func() {
			if p.live() {
				c.hide()
			}
		}})
		if p.surface == nil {
			return time.Time{}
		}
		c.view = p
	}
	p.revision = rev
	p.update(u, now)
	if !p.draw() {
		return time.Time{}
	}
	if p.state.IsReceiveMode() && p.state.Receive.Phase == model.ReceivePhaseReceiving || p.state.IsSendMode() && p.state.Send.Phase == model.SendPhaseSending {
		return now.Add(150 * time.Millisecond)
	}
	if u.slot != nil {
		return time.UnixMilli(u.slot.ExpiresAtMs)
	}
	return time.Time{}
}

func (p *presentation) update(u update, now time.Time) {
	if u.prefs.Language == "" {
		u.prefs.Language = p.surface.DefaultLanguage()
	}
	p.prefs = u.prefs
	p.ctrl.configure(u.prefs, now)
	// An operation may be discarded while an action is queued behind it.
	if p.state.IsReceiveMode() && p.state.Receive.Phase == model.ReceivePhaseReceiving && u.receive == nil {
		p.ctrl.ClearReceive(p.state.Receive.OperationID)
		p.slot = nil
	}
	if p.state.IsSendMode() && p.state.Send.Phase == model.SendPhaseSending && u.send == nil {
		p.ctrl.ClearSend(p.state.Send.OperationID)
		p.slot = nil
	}
	if u.receive != nil {
		p.ctrl.UpdateReceive(*u.receive, now)
	}
	if u.send != nil {
		p.ctrl.UpdateSend(*u.send, now)
	}
	if u.slot != nil && (p.slot == nil || p.slot.CueID != u.slot.CueID) {
		p.ctrl.Update(*u.slot, now)
	}
	if u.slot == nil && p.slot != nil {
		p.clearPending()
	}
	p.slot = u.slot
}

// Keep a transfer's terminal beat alive even if the matching action clears.
func (c *Coordinator) clearAction() {
	if c.view == nil {
		return
	}
	p := c.view
	s := p.state
	if s.IsReceiveMode() && s.Receive.Phase != model.ReceivePhaseReceiving || s.IsSendMode() && s.Send.Phase != model.SendPhaseSending {
		p.clearPending()
		return
	}
	c.hide()
}

func (p *presentation) clearPending() {
	p.slot = nil
	p.ctrl.clearPending()
}

func (p *presentation) draw() bool {
	c := p.owner
	state := p.ctrl.Snapshot()
	if !p.surface.Present(state, p.prefs.ColorMode) {
		c.hide()
		return false
	}
	starting := p.state.MorphT == 1 && state.MorphT == 0
	p.state = state
	c.presented(p)
	if p.tick == nil {
		p.tick = time.AfterFunc(p.interval(), func() { c.keys.Post(p.advance) })
	} else if starting && p.tick.Stop() {
		// A replacement should not wait for the slower countdown tick.
		// An already posted callback will reschedule itself in advance.
		p.tick.Reset(p.interval())
	}
	return true
}

func (c *Coordinator) presented(p *presentation) {
	now := time.Now()
	s := p.state
	next := model.Status{Visible: true}
	var bindingForFrame binding
	var active transfer
	switch {
	case s.ActionOpacity() > 0 && p.slot != nil && s.Slot.CueID == p.slot.CueID:
		next.CueID = p.slot.CueID
		bindingForFrame = binding{cueID: p.slot.CueID, key: p.prefs.Shortcut, expires: time.UnixMilli(p.slot.ExpiresAtMs)}
	case s.IsReceiveMode() && s.Receive.Phase == model.ReceivePhaseReceiving:
		active = transfer{receiveID: s.Receive.OperationID, peer: s.Receive.PeerName}
	case s.IsSendMode() && s.Send.Phase == model.SendPhaseSending:
		active.send = model.SendNotice{OperationID: s.Send.OperationID, RequestID: s.Send.RequestID, TargetName: s.Send.TargetName, TargetCount: s.Send.TargetCount}
	}
	c.mu.Lock()
	if c.stopped || c.revision != p.revision || len(c.suppressed) > 0 {
		c.mu.Unlock()
		return
	}
	if next.CueID != "" && next.CueID == c.status.CueID {
		next.EventToFrameUS = c.status.EventToFrameUS
	} else if next.CueID != "" && next.CueID == c.eventID {
		next.EventToFrameUS = now.Sub(c.received).Microseconds()
		c.received, c.eventID = time.Time{}, ""
	}
	changed := c.desired != bindingForFrame
	c.desired, c.active, c.status = bindingForFrame, active, next
	c.mu.Unlock()
	if changed {
		c.applyShortcut()
	}
}

func (p *presentation) interval() time.Duration {
	if p.ctrl.NeedsFastTick() {
		return 16 * time.Millisecond
	}
	return 48 * time.Millisecond
}

func (p *presentation) advance() {
	if !p.live() {
		return
	}
	expired, changed := p.ctrl.Advance(time.Now())
	if expired {
		// Hover may have extended the service deadline beyond the local
		// countdown. Retire that exact slot before an operations wake can replay it.
		if p.slot != nil && p.state.Slot != nil && p.slot.CueID == p.state.Slot.CueID && p.slot.ExpiresAtMs > time.Now().UnixMilli() {
			p.dismiss()
			return
		}
		p.owner.hide()
		return
	}
	if (changed || p.ctrl.NeedsFastTick()) && !p.draw() {
		return
	}
	p.tick.Reset(p.interval())
}

func (c *Coordinator) hide() {
	if p := c.view; p != nil {
		c.view = nil
		if p.tick != nil {
			p.tick.Stop()
		}
		if p.stopRenewal != nil {
			p.stopRenewal()
		}
		p.ctrl.Close()
		p.surface.Close()
	}
	c.mu.Lock()
	c.status, c.active, c.desired = model.Status{}, transfer{}, binding{}
	c.mu.Unlock()
	c.applyShortcut()
}

func (p *presentation) live() bool {
	return p.owner.view == p && p.ctx.Err() == nil && !p.owner.IsSuppressed()
}

func (p *presentation) hover(in bool) {
	if p.live() {
		p.ctrl.SetHovered(in, time.Now())
	}
}

func (p *presentation) keepAlive(id string) {
	if p.stopRenewal != nil {
		p.stopRenewal()
	}
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	p.stopRenewal = cancel
	go func() {
		defer cancel()
		state, err := p.owner.client.KeepAliveCue(ctx, id)
		if err == nil {
			p.owner.keys.Post(func() {
				if !p.live() || p.slot == nil || p.slot.CueID != id {
					return
				}
				if state.Slot == nil || state.Slot.CueID != id {
					p.owner.Wake()
					return
				}
				p.slot = state.Slot
				p.owner.presented(p)
			})
		}
	}()
}

func (p *presentation) consume(id string, action func(context.Context)) {
	c, ctx := p.owner, p.ctx
	c.mu.Lock()
	c.retiring = id
	c.invalidateLocked()
	c.mu.Unlock()
	c.hide()
	if action == nil {
		return
	}
	go func() {
		action(ctx)
		c.mu.Lock()
		if c.retiring == id {
			c.retiring = ""
		}
		c.mu.Unlock()
		c.signal()
	}()
}

func (p *presentation) activate(id, key string) {
	if !p.live() || p.state.ActionOpacity() == 0 || p.state.Slot.CueID != id {
		return
	}
	c := p.owner
	// Keep output execution independent of the window that issued the action.
	p.consume(id, func(ctx context.Context) { c.invoke(ctx, id, key) })
}

func (p *presentation) dismiss() {
	if !p.live() {
		return
	}
	c, s := p.owner, p.state
	switch {
	case s.Slot != nil:
		id := s.Slot.CueID
		p.consume(id, func(ctx context.Context) {
			call, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			_ = c.client.DismissCue(call, id)
		})
	case s.IsReceiveMode() && s.Receive.Phase == model.ReceivePhaseReceiving:
		op := s.Receive.OperationID
		p.consume(op, func(ctx context.Context) {
			call, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			_ = c.client.DiscardReceive(call, op)
		})
	case s.IsSendMode() && s.Send.Phase == model.SendPhaseSending && s.Send.RequestID != "":
		req := s.Send.RequestID
		p.consume(s.Send.OperationID, func(ctx context.Context) {
			call, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			_ = c.client.CancelSubmission(call, req)
		})
	default:
		p.consume("", nil)
	}
}
