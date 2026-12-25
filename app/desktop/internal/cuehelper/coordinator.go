// Package cuehelper coordinates the ephemeral Cue window and its native shortcut.
package cuehelper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Visibility identifies a Cue across private Desktop role calls.
type Visibility struct {
	CueID string      `json:"cue_id,omitempty"`
	Send  *SendNotice `json:"send,omitempty"`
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

// Coordinator uses the Helper's existing event stream. The service owns the
// active slot and the Cue process confirms window visibility.
type Coordinator struct {
	keys        Shortcuts
	dir, socket string
	client      *api.Client
	config      func() config.DesktopCue
	wake        chan struct{}

	mu                sync.Mutex
	candidate         string
	hidden            bool
	desired           binding
	stopped           bool
	shortcutsDisabled bool
	suppressed        map[string]bool
	pendingSend       *SendNotice
	pendingSendAt     time.Time

	queued     atomic.Bool
	registered binding // Helper event thread only
}

func New(dir, socket string, client *api.Client, cueConfig func() config.DesktopCue, keys Shortcuts) *Coordinator {
	return &Coordinator{keys: keys, dir: dir, socket: socket, client: client, config: cueConfig, wake: make(chan struct{}, 1)}
}

// Wake coalesces events. The worker reconciles against the service instead of
// treating an event payload as authoritative.
func (c *Coordinator) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Coordinator) Observe(ev api.Event) {
	switch ev.Kind {
	case "cue.cleared":
		c.Hidden(ev.Info)
		c.Wake()
	case "cue.updated", "operations":
		c.Wake()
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
			c.desired = binding{}
			changed = true
		}
	} else if c.suppressed[reason] {
		delete(c.suppressed, reason)
		changed = true
	}
	c.mu.Unlock()
	if !changed {
		return
	}
	if suppressed {
		c.queueShortcut()
	}
	c.Wake()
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
func (c *Coordinator) NotifySend(notice SendNotice) {
	if notice.OperationID == "" && notice.RequestID == "" {
		return
	}
	c.mu.Lock()
	cp := notice
	c.pendingSend = &cp
	c.pendingSendAt = time.Now()
	c.mu.Unlock()
	c.Wake()
}

// PendingSend returns a fresh Quick Panel send notice awaiting Cue presentation.
func (c *Coordinator) PendingSend() *SendNotice {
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

func (c *Coordinator) clearPendingSend(opID string) {
	c.mu.Lock()
	if c.pendingSend != nil && (opID == "" || c.pendingSend.OperationID == opID) {
		c.pendingSend = nil
		c.pendingSendAt = time.Time{}
	}
	c.mu.Unlock()
}

// Hidden releases only the shortcut that belongs to the hidden window.
func (c *Coordinator) Hidden(cueID string) {
	if cueID == "" {
		return
	}
	c.mu.Lock()
	if c.candidate == cueID {
		c.hidden = true
		c.desired = binding{}
	}
	c.mu.Unlock()
	c.queueShortcut()
}

func (c *Coordinator) Run(ctx context.Context) {
	var shown string
	var timer *time.Timer
	var expiry <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	c.Wake()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-expiry:
		}
		if timer != nil {
			timer.Stop()
			timer, expiry = nil, nil
		}
		next := c.reconcile(ctx, &shown)
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			expiry = timer.C
		}
	}
}

// reconcile runs on one worker so stale event delivery cannot spawn another
// window or clear a replacement. Each native binding is tied to the matching ID.
func (c *Coordinator) reconcile(ctx context.Context, shown *string) time.Time {
	cfg := c.config()
	if !cfg.EnabledOrDefault() {
		c.clearPendingSend("")
		c.clearWindow(ctx, shown)
		return time.Time{}
	}
	if c.IsSuppressed() {
		c.clearWindow(ctx, shown)
		return time.Time{}
	}
	if notice := c.PendingSend(); notice != nil {
		c.reconcileSend(ctx, shown, *notice)
		return time.Now().Add(2 * time.Second)
	}
	read, cancelRead := context.WithTimeout(ctx, time.Second)
	state, err := c.client.Cue(read)
	cancelRead()
	hasSlot := err == nil && state.Slot != nil && time.Now().Before(time.UnixMilli(state.Slot.ExpiresAtMs))
	if !hasSlot {
		if c.reconcileReceive(ctx, shown) {
			return time.Now().Add(2 * time.Second)
		}
		c.clearWindow(ctx, shown)
		return time.Time{}
	}

	id := state.Slot.CueID
	expires := time.UnixMilli(state.Slot.ExpiresAtMs)
	c.mu.Lock()
	if c.candidate != id {
		c.candidate, c.hidden, c.desired = id, false, binding{}
	}
	c.mu.Unlock()
	c.queueShortcut()

	windowCtx, cancelWindow := context.WithDeadline(ctx, expires)
	defer cancelWindow()
	var visible Visibility
	if *shown == id {
		probe, cancel := context.WithTimeout(windowCtx, time.Second)
		_ = desktopprocess.Call(probe, c.dir, desktopprocess.Cue, "status", nil, &visible)
		cancel()
	} else {
		err := c.show(windowCtx, id, &visible)
		if err == nil && visible.CueID == id {
			*shown = id
		}
	}

	c.mu.Lock()
	if visible.CueID == id && !c.hidden {
		c.desired = binding{cueID: id, key: cfg.Shortcut, expires: expires}
	} else {
		c.desired = binding{}
	}
	c.mu.Unlock()
	c.queueShortcut()
	return expires
}

func (c *Coordinator) reconcileReceive(ctx context.Context, shown *string) bool {
	readOps, cancelOps := context.WithTimeout(ctx, time.Second)
	ops, err := c.client.Operations(readOps, api.OperationsFilter{Active: true})
	cancelOps()
	if err != nil {
		return false
	}
	hasReceive := false
	for _, op := range ops {
		if op.Kind == engineapi.OperationReceive && ShouldShowReceiveCue(op.Receive) {
			hasReceive = true
			break
		}
	}
	if !hasReceive {
		return false
	}
	// Release any previous Action Cue shortcut while showing receive progress.
	c.mu.Lock()
	c.candidate, c.hidden, c.desired = "", false, binding{}
	c.mu.Unlock()
	c.queueShortcut()
	*shown = ""

	showCtx, cancelShow := context.WithTimeout(ctx, 2*time.Second)
	defer cancelShow()
	var visible Visibility
	_ = c.show(showCtx, "", &visible)
	return true
}

func (c *Coordinator) reconcileSend(ctx context.Context, shown *string, notice SendNotice) {
	c.mu.Lock()
	c.candidate, c.hidden, c.desired = "", false, binding{}
	c.mu.Unlock()
	c.queueShortcut()
	*shown = ""

	showCtx, cancelShow := context.WithTimeout(ctx, 2*time.Second)
	defer cancelShow()
	var visible Visibility
	if err := c.showVisibility(showCtx, Visibility{Send: &notice}, &visible); err == nil {
		c.clearPendingSend(notice.OperationID)
	}
}

func (c *Coordinator) show(ctx context.Context, cueID string, visible *Visibility) error {
	return c.showVisibility(ctx, Visibility{CueID: cueID}, visible)
}

func (c *Coordinator) showVisibility(ctx context.Context, in Visibility, visible *Visibility) error {
	err := desktopprocess.Call(ctx, c.dir, desktopprocess.Cue, "refresh", in, visible)
	if errors.Is(err, desktopprocess.ErrStaleBuild) {
		if retired, retireErr := desktopprocess.RetireStale(ctx, c.dir, desktopprocess.Cue); retireErr != nil {
			return retireErr
		} else if retired {
			err = desktopprocess.ErrUnavailable
		}
	}
	if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return err
	}
	if _, err := desktopprocess.Launch(ctx, c.dir, c.socket, desktopprocess.Cue); err != nil {
		return err
	}
	return desktopprocess.Call(ctx, c.dir, desktopprocess.Cue, "refresh", in, visible)
}

func (c *Coordinator) clearWindow(ctx context.Context, shown *string) {
	c.mu.Lock()
	c.candidate, c.hidden, c.desired = "", false, binding{}
	c.mu.Unlock()
	c.queueShortcut()
	if *shown == "" {
		return
	}
	clear, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = desktopprocess.Call(clear, c.dir, desktopprocess.Cue, "clear", Visibility{CueID: *shown}, nil)
	*shown = ""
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
	c.stopped, c.desired = true, binding{}
	c.mu.Unlock()
	c.applyShortcut()
}

func (c *Coordinator) trigger(cueID string) {
	if c.currentBinding().cueID != cueID {
		return
	}
	c.Hidden(cueID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var nonce [12]byte
		_, _ = rand.Read(nonce[:])
		resp, err := c.client.TriggerCue(ctx, api.CueTriggerRequest{
			CueID: cueID, RequestID: "helper-cue-" + hex.EncodeToString(nonce[:]),
		})
		if err == nil && resp.Triggered && resp.Result != nil {
			_ = ExecuteActionOutput(resp.Result)
		}
	}()
}
