package cue

import (
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	maxVisibleCueLifetime = 30 * time.Second

	// Exact timings from prototype/cue-receive-progress.html:
	completedMorphDelay       = 300 * time.Millisecond
	completedHoldDuration     = 1150 * time.Millisecond
	sendCompletedHoldDuration = 1600 * time.Millisecond
	failedHoldDuration        = 2000 * time.Millisecond
	morphDuration             = 360 * time.Millisecond
)

// Controller owns the ephemeral Floating Pill state machine:
//   - Action Cue countdown, hover pause with bounded keepalive, and in-place refresh
//   - Inbound Receive Progress lifecycle (receiving -> completed/failed)
//   - Seamless in-place morph from completed receive into a follow-up Action Cue
type Controller struct {
	mu            sync.Mutex
	slot          *api.CueSlot
	pendingSlot   *api.CueSlot
	receive       *model.ReceiveSnapshot
	prevRecv      *model.ReceiveSnapshot
	send          *model.SendSnapshot
	phaseEntered  time.Time
	morphStart    time.Time
	morphT        float32
	width         model.WidthTransition
	animOrigin    time.Time
	animTime      float64
	language      string
	total         time.Duration
	remaining     time.Duration
	lastTick      time.Time
	deadline      time.Time
	hovered       bool
	keepAliveFor  string
	lastKeepAlive time.Time
	pulseSeq      int
	shortcut      string
	closed        bool
	onKeepAlive   func(cueID string)
}

// NewController creates a Cue controller with the configured display duration
// and shortcut label (empty hides the inline shortcut badge).
func NewController(defaultDuration time.Duration, shortcut string, onKeepAlive func(cueID string)) *Controller {
	if defaultDuration <= 0 {
		defaultDuration = 5 * time.Second
	}
	return &Controller{
		total:       defaultDuration,
		shortcut:    shortcut,
		morphT:      1,
		onKeepAlive: onKeepAlive,
	}
}

// SetLanguage sets the initial UI language. Standalone Cue resolves the
// system language after seeding the controller but before its first frame.
func (c *Controller) SetLanguage(lang string) {
	c.mu.Lock()
	c.language = lang
	if c.width.To != 0 {
		w := c.targetWidthLocked()
		c.width = model.WidthTransition{From: w, To: w}
	}
	c.mu.Unlock()
}

func (c *Controller) configure(prefs Preferences, now time.Time) {
	c.mu.Lock()
	if c.language != prefs.Language || c.shortcut != prefs.Shortcut {
		c.language, c.shortcut = prefs.Language, prefs.Shortcut
		if c.slot != nil {
			c.resizeLocked(now)
		}
	}
	c.mu.Unlock()
}

func (c *Controller) clearPending() {
	c.mu.Lock()
	c.pendingSlot = nil
	c.mu.Unlock()
}

// Update replaces the active Action Cue slot in place and resets the countdown.
// If the pill is currently showing a completed receive, it smoothly morphs into
// the new Action Cue after the brief 300ms green completion beat.
func (c *Controller) Update(slot api.CueSlot, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ensureAnimOriginLocked(now)

	cp := cloneSlot(slot)
	// If currently showing a receive operation, coordinate a smooth morph
	// instead of abruptly replacing the capsule mid-transfer.
	if c.slot == nil && c.receive != nil {
		switch c.receive.Phase {
		case model.ReceivePhaseReceiving:
			c.pendingSlot = &cp
			return
		case model.ReceivePhaseCompleted:
			if !c.phaseEntered.IsZero() && now.Sub(c.phaseEntered) < completedMorphDelay {
				c.pendingSlot = &cp
				return
			}
			c.beginMorphLocked(cp, now)
			return
		}
	}

	// Defer replacing an active outbound transfer until it finishes.
	if c.slot == nil && c.receive == nil && c.send != nil && c.send.Phase == model.SendPhaseSending {
		c.pendingSlot = &cp
		return
	}

	c.receive = nil
	c.prevRecv = nil
	c.send = nil
	c.pendingSlot = nil
	c.activateSlotLocked(cp, now)
}

// UpdateReceive updates the active receive-progress state in place.
func (c *Controller) UpdateReceive(snap model.ReceiveSnapshot, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ensureAnimOriginLocked(now)

	prevPhase := model.ReceivePhaseNone
	prevOpID := ""
	if c.receive != nil {
		prevPhase = c.receive.Phase
		prevOpID = c.receive.OperationID
	}

	// Do not regress a completed/failed state back to receiving for the same op.
	if prevOpID == snap.OperationID && (prevPhase == model.ReceivePhaseCompleted || prevPhase == model.ReceivePhaseFailed) && snap.Phase == model.ReceivePhaseReceiving {
		return
	}

	cp := snap
	if cp.Phase == model.ReceivePhaseCompleted {
		cp.Fraction = 1
	}

	// Switching from an Action Cue or Send Cue to a new inbound receive clears them.
	if snap.Phase == model.ReceivePhaseReceiving && (c.slot != nil || c.send != nil) {
		c.slot = nil
		c.send = nil
		c.prevRecv = nil
		c.pendingSlot = nil
		c.hovered = false
	}

	c.receive = &cp
	if prevOpID != cp.OperationID || prevPhase != cp.Phase {
		c.phaseEntered = now
		c.pulseSeq++
		c.resizeLocked(now)
	}
	c.lastTick = now
	if cp.Phase == model.ReceivePhaseReceiving {
		// Active transfers are bounded by the transfer itself, not the 30s Cue cap.
		c.deadline = time.Time{}
	}
}

// ClearReceive cancels the active receive view (e.g., when discarded).
func (c *Controller) ClearReceive(opID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.receive != nil && (opID == "" || c.receive.OperationID == opID) {
		c.receive = nil
		c.pendingSlot = nil
	}
}

// UpdateSend updates the active outbound send-progress or completion state in place.
func (c *Controller) UpdateSend(snap model.SendSnapshot, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ensureAnimOriginLocked(now)

	prevPhase := model.SendPhaseNone
	prevOpID := ""
	if c.send != nil {
		prevPhase = c.send.Phase
		prevOpID = c.send.OperationID
	}

	// Do not regress a terminal send state back to sending for the same op.
	if prevOpID != "" && prevOpID == snap.OperationID && prevPhase != model.SendPhaseNone && prevPhase != model.SendPhaseSending && snap.Phase == model.SendPhaseSending {
		return
	}

	cp := snap
	if cp.Phase == model.SendPhaseCompleted {
		cp.Fraction = 1
		cp.Indeterminate = false
	}

	// An explicit send takes over from an Action Cue or non-active Receive beat.
	if c.slot != nil {
		c.slot = nil
		c.prevRecv = nil
		c.pendingSlot = nil
		c.hovered = false
	}
	if c.receive != nil && c.receive.Phase != model.ReceivePhaseReceiving {
		c.receive = nil
	}

	c.send = &cp
	if prevOpID != cp.OperationID || prevPhase != cp.Phase {
		c.phaseEntered = now
		c.pulseSeq++
		c.resizeLocked(now)
	}
	c.lastTick = now
	if cp.Phase == model.SendPhaseSending {
		c.deadline = time.Time{}
	}
}

// ClearSend clears the active outbound send view (e.g., when cancelled or dismissed).
func (c *Controller) ClearSend(opID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.send != nil && (opID == "" || c.send.OperationID == opID) {
		c.send = nil
		c.pendingSlot = nil
	}
}

// SetHovered pauses the local Action Cue countdown on pointer enter (requesting
// one bounded keepalive per slot from unicd) and resumes on pointer leave.
func (c *Controller) SetHovered(hovered bool, now time.Time) {
	c.mu.Lock()
	if c.closed || c.hovered == hovered {
		c.mu.Unlock()
		return
	}
	if !c.hovered && c.slot != nil && !c.lastTick.IsZero() && !now.IsZero() {
		if dt := now.Sub(c.lastTick); dt > 0 {
			c.remaining -= dt
			if c.remaining < 0 {
				c.remaining = 0
			}
		}
	}
	c.hovered = hovered
	if !now.IsZero() {
		c.lastTick = now
	}
	var notifyID string
	if hovered && c.slot != nil && c.keepAliveFor != c.slot.CueID && c.onKeepAlive != nil {
		c.keepAliveFor = c.slot.CueID
		c.lastKeepAlive = now
		notifyID = c.slot.CueID
	}
	fn := c.onKeepAlive
	c.mu.Unlock()

	if notifyID != "" && fn != nil {
		fn(notifyID)
	}
}

// Tick advances the state machine and reports whether the Cue has expired or
// been closed.
func (c *Controller) Tick(now time.Time) bool {
	expired, _ := c.Advance(now)
	return expired
}

// NeedsFastTick reports whether the pill has active continuous motion (receive
// progress shimmer/glide or receive->action morph) that benefits from ~60fps.
func (c *Controller) NeedsFastTick() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	if c.morphT < 1 {
		return true
	}
	if c.slot == nil && c.receive != nil && c.receive.Phase == model.ReceivePhaseReceiving {
		return true
	}
	return c.slot == nil && c.receive == nil && c.send != nil && c.send.Phase == model.SendPhaseSending
}

// Advance updates a visible frame and reports expiration and visual changes.
func (c *Controller) Advance(now time.Time) (expired, changed bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return true, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	c.ensureAnimOriginLocked(now)
	c.animTime = now.Sub(c.animOrigin).Seconds()

	changed = c.advanceMorphLocked(now)

	// 1. Receive-only or Send-only states
	if c.slot == nil {
		var updated bool
		if c.receive != nil {
			expired, updated = c.advanceReceiveLocked(now)
		} else {
			expired, updated = c.advanceSendLocked(now)
		}
		c.mu.Unlock()
		return expired, changed || updated
	}

	// 2. Action Cue state (possibly morphing from prevRecv)
	if !c.deadline.IsZero() && !now.Before(c.deadline) {
		c.mu.Unlock()
		return true, false
	}

	remaining := c.remaining
	var renewID string
	var fn func(string)
	if c.hovered {
		if c.onKeepAlive != nil {
			interval := max(c.total/2, 500*time.Millisecond)
			if c.lastKeepAlive.IsZero() || now.Sub(c.lastKeepAlive) >= interval {
				c.keepAliveFor = c.slot.CueID
				c.lastKeepAlive = now
				renewID = c.slot.CueID
				fn = c.onKeepAlive
			}
		}
	} else if !c.lastTick.IsZero() && !now.IsZero() {
		if dt := now.Sub(c.lastTick); dt > 0 {
			c.remaining -= dt
			if c.remaining < 0 {
				c.remaining = 0
			}
		}
	}
	if now.After(c.lastTick) {
		c.lastTick = now
	}
	expired = c.remaining <= 0
	changed = changed || c.remaining != remaining
	c.mu.Unlock()
	if renewID != "" && fn != nil {
		fn(renewID)
	}
	return expired, changed
}

// Close marks the controller closed so subsequent ticks terminate the Cue.
func (c *Controller) Close() {
	c.mu.Lock()
	c.closed = true
	c.slot = nil
	c.pendingSlot = nil
	c.receive = nil
	c.prevRecv = nil
	c.send = nil
	c.mu.Unlock()
}

// Snapshot returns a copy of the current render state.
func (c *Controller) Snapshot() model.PillState {
	c.mu.Lock()
	defer c.mu.Unlock()
	var recvCopy *model.ReceiveSnapshot
	if c.receive != nil {
		cp := *c.receive
		recvCopy = &cp
	}
	var prevCopy *model.ReceiveSnapshot
	if c.prevRecv != nil {
		cp := *c.prevRecv
		prevCopy = &cp
	}
	var sendCopy *model.SendSnapshot
	if c.send != nil {
		cp := *c.send
		sendCopy = &cp
	}
	var progress float32
	if c.total > 0 && c.remaining > 0 {
		progress = float32(c.remaining) / float32(c.total)
		if progress > 1 {
			progress = 1
		}
	}
	return model.PillState{
		Slot:       displaySlot(c.slot),
		Receive:    recvCopy,
		PrevRecv:   prevCopy,
		Send:       sendCopy,
		MorphT:     c.morphT,
		Transition: c.width,
		AnimTime:   c.animTime,
		Language:   c.language,
		Shortcut:   c.shortcut,
		Progress:   progress,
		Hovered:    c.hovered,
		PulseSeq:   c.pulseSeq,
		Closed:     c.closed,
	}
}

func (c *Controller) ensureAnimOriginLocked(now time.Time) {
	if c.animOrigin.IsZero() {
		c.animOrigin = now
	}
}

func (c *Controller) beginMorphLocked(slot api.CueSlot, now time.Time) {
	if c.receive != nil {
		prev := *c.receive
		c.prevRecv = &prev
	}
	c.receive = nil
	c.activateSlotLocked(slot, now)
}

func (c *Controller) advanceReceiveLocked(now time.Time) (expired, changed bool) {
	if c.receive == nil {
		return true, false
	}
	switch c.receive.Phase {
	case model.ReceivePhaseReceiving:
		c.lastTick = now
		return false, true
	case model.ReceivePhaseCompleted:
		elapsed := now.Sub(c.phaseEntered)
		if c.pendingSlot != nil && elapsed >= completedMorphDelay {
			slot := *c.pendingSlot
			c.pendingSlot = nil
			if slot.ExpiresAtMs > now.UnixMilli() {
				c.beginMorphLocked(slot, now)
				return false, true
			}
		}
		if elapsed >= completedHoldDuration {
			c.receive = nil
			return true, true
		}
		c.lastTick = now
		return false, false
	case model.ReceivePhaseFailed:
		if now.Sub(c.phaseEntered) >= failedHoldDuration {
			c.receive = nil
			return true, true
		}
		c.lastTick = now
		return false, false
	default:
		return true, false
	}
}

func (c *Controller) advanceSendLocked(now time.Time) (expired, changed bool) {
	if c.send == nil {
		return true, false
	}
	switch c.send.Phase {
	case model.SendPhaseSending:
		c.lastTick = now
		return false, true
	case model.SendPhaseCompleted:
		elapsed := now.Sub(c.phaseEntered)
		if c.pendingSlot != nil && elapsed >= completedMorphDelay {
			slot := *c.pendingSlot
			c.pendingSlot = nil
			if slot.ExpiresAtMs > now.UnixMilli() {
				c.send = nil
				c.activateSlotLocked(slot, now)
				return false, true
			}
		}
		if elapsed >= sendCompletedHoldDuration {
			c.send = nil
			return true, true
		}
		c.lastTick = now
		return false, false
	case model.SendPhasePartial, model.SendPhaseFailed:
		if now.Sub(c.phaseEntered) >= failedHoldDuration {
			c.send = nil
			return true, true
		}
		c.lastTick = now
		return false, false
	default:
		return true, false
	}
}

func (c *Controller) advanceMorphLocked(now time.Time) bool {
	if c.morphStart.IsZero() {
		return false
	}
	t := float32(now.Sub(c.morphStart)) / float32(morphDuration)
	if t >= 1 {
		c.morphT = 1
		c.prevRecv = nil
		c.morphStart = time.Time{}
		return true
	}
	t = max(t, 0)
	if t == c.morphT {
		return false
	}
	c.morphT = t
	return true
}

func (c *Controller) activateSlotLocked(slot api.CueSlot, now time.Time) {
	rem := max(time.UnixMilli(slot.ExpiresAtMs).Sub(now), 0)
	total := max(rem, c.total)
	c.slot = &slot
	c.total = total
	c.remaining = rem
	c.lastTick = now
	c.deadline = now.Add(maxVisibleCueLifetime)
	c.keepAliveFor = ""
	c.pulseSeq++
	c.resizeLocked(now)
}

func (c *Controller) targetWidthLocked() int {
	return cueview.Measure(model.PillState{Slot: displaySlot(c.slot), Receive: c.receive, Send: c.send, Language: c.language, Shortcut: c.shortcut})
}

// Only a new operation, phase or action can retarget a visible capsule.
func (c *Controller) resizeLocked(now time.Time) {
	target := c.targetWidthLocked()
	from := c.width.At(c.morphT)
	if from == 0 {
		from = target
	}
	c.width = model.WidthTransition{From: from, To: target}
	if from == target && c.prevRecv == nil {
		c.morphStart = time.Time{}
		c.morphT = 1
		return
	}
	c.morphStart = now
	c.morphT = 0
}

func cloneSlot(slot api.CueSlot) api.CueSlot {
	cp := slot
	cp.Actions = append([]api.CueActionItem(nil), slot.Actions...)
	return cp
}

func displaySlot(slot *api.CueSlot) *model.Slot {
	if slot == nil {
		return nil
	}
	out := &model.Slot{CueID: slot.CueID}
	if len(slot.Actions) > 0 {
		out.Actions = make([]model.Action, len(slot.Actions))
	}
	for i, a := range slot.Actions {
		out.Actions[i] = model.Action{Key: a.Key, Title: a.Title, Icon: a.Icon, HostOpen: a.Kind == api.CueActionKindHostOpen}
	}
	return out
}
