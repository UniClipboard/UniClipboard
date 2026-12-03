package cue

import (
	"sync"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

const maxVisibleCueLifetime = 30 * time.Second

// Controller owns the ephemeral Action Cue state machine: countdown, hover
// pause with bounded keepalive notification, and in-place slot refresh.
type Controller struct {
	mu            sync.Mutex
	slot          *api.CueSlot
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

// PillState is a thread-safe render snapshot for the Floating Pill UI.
type PillState struct {
	Slot     *api.CueSlot
	Shortcut string
	Progress float32 // 1.0 = full time remaining, 0.0 = expired
	Hovered  bool
	PulseSeq int
	Closed   bool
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
		onKeepAlive: onKeepAlive,
	}
}

// Update replaces the active Cue slot in place and resets the countdown.
func (c *Controller) Update(slot api.CueSlot, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	cp := slot
	cp.Actions = append([]api.CueActionItem(nil), slot.Actions...)
	if now.IsZero() {
		now = time.Now()
	}
	rem := time.UnixMilli(slot.ExpiresAtMs).Sub(now)
	if rem < 0 {
		rem = 0
	}
	total := c.total
	if rem > total {
		total = rem
	}
	c.slot = &cp
	c.total = total
	c.remaining = rem
	c.lastTick = now
	c.deadline = now.Add(maxVisibleCueLifetime)
	c.keepAliveFor = ""
	c.pulseSeq++
}

// SetHovered pauses the local countdown on pointer enter (requesting one
// bounded keepalive per slot from unicd) and resumes on pointer leave.
func (c *Controller) SetHovered(hovered bool, now time.Time) {
	c.mu.Lock()
	if c.closed || c.hovered == hovered {
		c.mu.Unlock()
		return
	}
	if !c.hovered && !c.lastTick.IsZero() && !now.IsZero() {
		if dt := now.Sub(c.lastTick); dt > 0 {
			c.remaining -= dt
			if c.remaining < 0 {
				c.remaining = 0
			}
		}
	}
	c.hovered = hovered
	c.lastTick = now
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

// Tick advances the countdown when not hovered and reports whether the Cue
// has expired or been closed. While hovered, it periodically renews the
// bounded keepalive with unicd (capped at 30s by unicd).
func (c *Controller) Tick(now time.Time) bool {
	expired, _ := c.advance(now)
	return expired
}

func (c *Controller) advance(now time.Time) (expired, changed bool) {
	c.mu.Lock()
	if c.closed || c.slot == nil || !now.Before(c.deadline) {
		c.mu.Unlock()
		return true, false
	}
	remaining := c.remaining
	var renewID string
	var fn func(string)
	if c.hovered {
		if c.onKeepAlive != nil && !now.IsZero() {
			interval := c.total / 2
			if interval < 500*time.Millisecond {
				interval = 500 * time.Millisecond
			}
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
	expired, changed = c.remaining <= 0, c.remaining != remaining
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
	c.mu.Unlock()
}

// Snapshot returns a copy of the current render state.
func (c *Controller) Snapshot() PillState {
	c.mu.Lock()
	defer c.mu.Unlock()
	var slotCopy *api.CueSlot
	if c.slot != nil {
		cp := *c.slot
		cp.Actions = append([]api.CueActionItem(nil), c.slot.Actions...)
		slotCopy = &cp
	}
	var progress float32
	if c.total > 0 && c.remaining > 0 {
		progress = float32(c.remaining) / float32(c.total)
		if progress > 1 {
			progress = 1
		}
	}
	return PillState{
		Slot:     slotCopy,
		Shortcut: c.shortcut,
		Progress: progress,
		Hovered:  c.hovered,
		PulseSeq: c.pulseSeq,
		Closed:   c.closed,
	}
}
