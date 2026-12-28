// Package cue coordinates the ephemeral Cue window and its native shortcut.
package cue

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"sync/atomic"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Preferences is the part of the desktop configuration used by a Cue.
type Preferences struct {
	config.DesktopCue
	Language, ColorMode string
}

// Surface lives on the native thread for one visible session. Present
// succeeds only after the first frame has been drawn and submitted.
type Surface interface {
	DefaultLanguage() string
	Present(model.PillState, string) bool
	Close()
}

// Input callbacks run on the native thread. A press belongs to the frame
// on which it started, even if a replacement occupies the same bounds.
type Input struct {
	Hover    func(bool)
	Activate func(cueID, actionKey string)
	Dismiss  func()
	Lost     func()
}

const pendingSendTTL = 15 * time.Second

type binding struct {
	cueID   string
	key     string
	expires time.Time
}

// Shortcuts is the resident event thread and its native registration table.
type Shortcuts interface {
	Post(func())
	Register(string, func()) error
	Unregister(string)
}

// Coordinator uses the Helper's event stream. The worker reads authoritative
// service state. Only the native thread can change the surface or register keys.
type Coordinator struct {
	execute func(*api.ActionOutput) error
	keys    Shortcuts
	client  *api.Client
	config  func() Preferences
	open    func(Input) Surface
	wake    chan struct{}

	mu                sync.Mutex
	revision          uint64
	cancelRead        context.CancelFunc
	desired           binding
	stopped           bool
	shortcutsDisabled bool
	suppressed        map[string]bool
	pendingSend       *model.SendNotice
	pendingSendAt     time.Time
	status            model.Status
	eventID           string
	received          time.Time
	active            transfer
	retiring          string

	queued     atomic.Bool
	registered binding       // native thread only
	view       *presentation // native thread only
}

func New(client *api.Client, cfg func() Preferences, keys Shortcuts, open func(Input) Surface, execute func(*api.ActionOutput) error) *Coordinator {
	return &Coordinator{keys: keys, client: client, config: cfg, open: open, execute: execute, wake: make(chan struct{}, 1)}
}

func (c *Coordinator) Status() model.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Wake coalesces updates. Invalidate a queued result before fetching again.
func (c *Coordinator) Wake() {
	c.mu.Lock()
	c.invalidateLocked()
	c.mu.Unlock()
	c.signal()
}

// Supersede an operation poll immediately. A new Cue should not have to
// wait for a stale request's network timeout.
func (c *Coordinator) invalidateLocked() {
	c.revision++
	if c.cancelRead != nil {
		c.cancelRead()
	}
}

func (c *Coordinator) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Coordinator) Observe(ev api.Event) {
	switch ev.Kind {
	case "cue.updated", "cue.cleared":
		received := time.Now()
		c.mu.Lock()
		c.invalidateLocked()
		if ev.Kind == "cue.updated" {
			c.eventID, c.received = "", time.Time{}
			if len(c.suppressed) == 0 && (!c.status.Visible || c.status.CueID != "") && ev.Info != c.status.CueID {
				c.eventID, c.received = ev.Info, received
			}
		} else if c.eventID == ev.Info {
			c.eventID, c.received = "", time.Time{}
		}
		release := c.desired.cueID != "" && (c.desired.cueID == ev.Info || ev.Kind == "cue.updated")
		if release {
			c.desired = binding{}
		}
		c.mu.Unlock()
		c.signal()
		if release {
			c.queueShortcut()
		}
	case "operations":
		// High-frequency progress cannot starve an in-flight read.
		c.signal()
	}
}

// SetSuppressed suppresses Action Cue display and its temporary shortcut while
// a mutually exclusive host surface (such as Quick Panel or Floating Stack) is
// active. Clearing all suppression reasons wakes reconciliation automatically.
func (c *Coordinator) SetSuppressed(reason string, suppressed bool) {
	if reason == "" {
		return
	}
	c.mu.Lock()
	if c.suppressed == nil {
		c.suppressed = map[string]bool{}
	}
	changed := false
	if suppressed {
		if !c.suppressed[reason] {
			c.suppressed[reason] = true
			c.received, c.eventID = time.Time{}, ""
			c.desired = binding{}
			changed = true
		}
	} else if c.suppressed[reason] {
		delete(c.suppressed, reason)
		changed = true
	}
	if changed {
		c.invalidateLocked()
	}
	c.mu.Unlock()
	if !changed {
		return
	}
	if suppressed && c.keys != nil {
		// Serialize teardown before a later resume even for a very short suppression.
		c.keys.Post(c.hide)
	}
	c.signal()
}

// IsSuppressed reports whether any mutual-exclusion suppression reason is active.
func (c *Coordinator) IsSuppressed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.suppressed) > 0
}

// NotifySend records a Quick Panel initiated send so the Cue window displays
// live progress (for large/slow transfers) or a brief completion capsule once
// Quick Panel suppression clears.
func (c *Coordinator) NotifySend(notice model.SendNotice) {
	if notice.OperationID == "" && notice.RequestID == "" {
		return
	}
	c.mu.Lock()
	c.pendingSend = &notice
	c.pendingSendAt = time.Now()
	c.invalidateLocked()
	c.mu.Unlock()
	c.signal()
}

// PendingSend returns a fresh Quick Panel send notice awaiting Cue presentation.
func (c *Coordinator) PendingSend() *model.SendNotice {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pendingSend == nil {
		return nil
	}
	if !c.pendingSendAt.IsZero() && time.Since(c.pendingSendAt) > pendingSendTTL {
		c.pendingSend = nil
		c.pendingSendAt = time.Time{}
		return nil
	}
	cp := *c.pendingSend
	return &cp
}

// Caller holds mu. A stale reconciliation must never consume a newer notice.
func (c *Coordinator) clearPendingSend(opID string) {
	if c.pendingSend != nil && (opID == "" || c.pendingSend.OperationID == opID) {
		c.pendingSend = nil
		c.pendingSendAt = time.Time{}
	}
}

// A transfer is polled only while its progress view is live. The peer
// label is scoped to that operation and cleared with its native resources.
type transfer struct {
	receiveID, peer string
	send            model.SendNotice
}

type update struct {
	prefs   Preferences
	slot    *api.CueSlot
	receive *model.ReceiveSnapshot
	send    *model.SendSnapshot
	notice  *model.SendNotice
	reset   bool
}

// A click or cancel closes its surface before the service replies. A poll
// during this interval must not reopen that same operation.
func (u *update) ignore(id string) {
	if id == "" {
		return
	}
	if u.slot != nil && u.slot.CueID == id {
		u.slot = nil
	}
	if u.receive != nil && u.receive.OperationID == id {
		u.receive = nil
	}
	if u.send != nil && u.send.OperationID == id {
		u.send = nil
	}
}

func (c *Coordinator) Run(ctx context.Context) {
	c.signal()
	var timer *time.Timer
	var tick <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
			timer, tick = nil, nil
		}
		read, cancel := context.WithTimeout(ctx, time.Second)
		c.mu.Lock()
		rev, active, retiring := c.revision, c.active, c.retiring
		c.cancelRead = cancel
		c.mu.Unlock()
		u := c.read(read, active)
		cancel()
		c.mu.Lock()
		c.cancelRead = nil
		c.mu.Unlock()
		u.ignore(retiring)
		if ctx.Err() != nil {
			return
		}
		// Hand off one snapshot at a time. The OS thread never waits for I/O.
		done := make(chan time.Time, 1)
		c.keys.Post(func() {
			if ctx.Err() != nil || !c.accept(rev, u) {
				done <- time.Time{}
				return
			}
			done <- c.apply(ctx, u, rev)
		})
		select {
		case <-ctx.Done():
			return
		case next := <-done:
			if !next.IsZero() {
				timer = time.NewTimer(time.Until(next))
				tick = timer.C
			}
		}
	}
}

func (c *Coordinator) accept(revision uint64, u update) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || c.revision != revision {
		return false
	}
	if !u.prefs.EnabledOrDefault() {
		c.clearPendingSend("")
	} else if u.notice != nil {
		c.clearPendingSend(u.notice.OperationID)
	}
	return true
}

func (c *Coordinator) read(ctx context.Context, active transfer) update {
	u := update{prefs: c.config()}
	if !u.prefs.EnabledOrDefault() {
		u.reset = true
		return u
	}
	if c.IsSuppressed() {
		u.reset = true
		return u
	}
	if notice := c.PendingSend(); notice != nil {
		u.notice = notice
		u.send = c.readSend(ctx, *notice, true)
		return u
	}
	state, err := c.client.Cue(ctx)
	if err == nil && state.Slot != nil && state.Slot.ExpiresAtMs > time.Now().UnixMilli() && len(state.Slot.Actions) > 0 {
		u.slot = state.Slot
	}
	switch {
	case active.send.OperationID != "":
		u.send = c.readSend(ctx, active.send, false)
	case active.receiveID != "":
		op, err := c.client.Operation(ctx, active.receiveID)
		if err == nil {
			u.receive = received(op, active.peer)
		}
	case u.slot == nil:
		ops, err := c.client.Operations(ctx, api.OperationsFilter{Active: true})
		if err != nil {
			return u
		}
		for _, op := range ops {
			if op.Kind == engineapi.OperationReceive && ShouldShowReceiveCue(op.Receive) {
				u.receive = received(op, c.peerName(ctx, op.Receive.PeerID))
				break
			}
		}
	}
	return u
}

func received(op engine.Operation, peer string) *model.ReceiveSnapshot {
	r, ok := ReceiveSnapshotFromOperation(op, peer)
	if !ok {
		return nil
	}
	return &r
}

func (c *Coordinator) readSend(ctx context.Context, n model.SendNotice, fresh bool) *model.SendSnapshot {
	if n.OperationID == "" {
		submission, err := c.client.Submission(ctx, n.RequestID)
		if err != nil || submission.OperationID == "" {
			return nil
		}
		n.OperationID = string(submission.OperationID)
	}
	op, err := c.client.Operation(ctx, n.OperationID)
	if err != nil {
		if !fresh {
			return nil
		}
		s := SendSnapshotFromNotice(n)
		return &s
	}
	var resolve func(engineapi.DeviceID) string
	if fresh && n.TargetName == "" {
		resolve = func(id engineapi.DeviceID) string { return c.peerName(ctx, id) }
	}
	s, ok := SendSnapshotFromOperation(op, resolve, n)
	if !ok {
		return nil
	}
	return &s
}

func (c *Coordinator) peerName(ctx context.Context, id engineapi.DeviceID) string {
	st, err := c.client.Status(ctx)
	if err == nil {
		for _, p := range st.Peers {
			if engineapi.DeviceID(p.ID) == id {
				return cmp.Or(p.Name, p.UserName, p.ReportedName)
			}
		}
	}
	return ""
}

// SetGlobalShortcutsDisabled disables dynamic global shortcut registration for
// Action Cue (for example under the Wayland GlobalShortcuts portal, where
// temporary shortcut churn would reopen system authorization dialogs). Pointer
// and command triggers remain available.
func (c *Coordinator) SetGlobalShortcutsDisabled(disabled bool) {
	c.mu.Lock()
	changed := c.shortcutsDisabled != disabled
	c.shortcutsDisabled = disabled
	c.mu.Unlock()
	if changed {
		c.queueShortcut()
	}
}

func (c *Coordinator) currentBinding() binding {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || c.shortcutsDisabled || len(c.suppressed) > 0 || !time.Now().Before(c.desired.expires) {
		return binding{}
	}
	return c.desired
}

func (c *Coordinator) queueShortcut() {
	if c.keys == nil || !c.queued.CompareAndSwap(false, true) {
		return
	}
	c.keys.Post(func() {
		c.queued.Store(false)
		c.applyShortcut()
	})
}

func (c *Coordinator) applyShortcut() {
	next := c.currentBinding()
	if c.registered.cueID == next.cueID && c.registered.key == next.key {
		return
	}
	if c.registered.key != "" {
		c.keys.Unregister(c.registered.key)
		c.registered = binding{}
	}
	if next.key == "" {
		return
	}
	if err := c.keys.Register(next.key, func() { c.trigger(next.cueID) }); err != nil {
		return // Pointer and command activation remain available.
	}
	current := c.currentBinding()
	if current.cueID != next.cueID || current.key != next.key {
		c.keys.Unregister(next.key)
		return
	}
	c.registered = next
}

// Stop runs on the Helper event thread during shutdown.
func (c *Coordinator) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.hide()
}

func (c *Coordinator) trigger(cueID string) {
	if c.currentBinding().cueID == cueID && c.view != nil {
		c.view.activate(cueID, "")
	}
}

func (c *Coordinator) invoke(ctx context.Context, id, key string) {
	_ = Trigger(ctx, c.client, id, key, "helper-cue-", c.execute)
}

// Trigger consumes the service slot once before asking the host to execute the
// result. Pointer, shortcut and command activations retain their request prefixes.
func Trigger(ctx context.Context, client *api.Client, cueID, actionKey, prefix string, execute func(*api.ActionOutput) error) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var nonce [12]byte
	_, _ = rand.Read(nonce[:])
	resp, err := client.TriggerCue(ctx, api.CueTriggerRequest{
		CueID: cueID, ActionKey: actionKey, RequestID: prefix + hex.EncodeToString(nonce[:]),
	})
	if err != nil || !resp.Triggered || resp.Result == nil {
		return err
	}
	return execute(resp.Result)
}
