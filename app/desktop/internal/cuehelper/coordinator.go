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

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

// Visibility identifies a Cue across private Desktop role calls.
type Visibility struct {
	CueID string `json:"cue_id"`
}

type binding struct {
	cueID   string
	key     string
	expires time.Time
}

// Coordinator uses the Helper's existing event stream. The service owns the
// active slot and the Cue process confirms window visibility.
type Coordinator struct {
	dir, socket string
	client      *api.Client
	config      func() config.DesktopCue
	wake        chan struct{}

	mu        sync.Mutex
	candidate string
	hidden    bool
	desired   binding
	stopped   bool

	queued     atomic.Bool
	registered binding // mygo main thread only
}

func New(dir, socket string, client *api.Client, cueConfig func() config.DesktopCue) *Coordinator {
	return &Coordinator{dir: dir, socket: socket, client: client, config: cueConfig, wake: make(chan struct{}, 1)}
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
	case "cue.updated":
		c.Wake()
	}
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
		c.clearWindow(ctx, shown)
		return time.Time{}
	}
	read, cancelRead := context.WithTimeout(ctx, time.Second)
	state, err := c.client.Cue(read)
	cancelRead()
	if err != nil || state.Slot == nil {
		c.clearWindow(ctx, shown)
		return time.Time{}
	}

	id := state.Slot.CueID
	expires := time.UnixMilli(state.Slot.ExpiresAtMs)
	if !time.Now().Before(expires) {
		c.clearWindow(ctx, shown)
		return time.Time{}
	}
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

func (c *Coordinator) show(ctx context.Context, cueID string, visible *Visibility) error {
	in := Visibility{CueID: cueID}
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

func (c *Coordinator) currentBinding() binding {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped || !time.Now().Before(c.desired.expires) {
		return binding{}
	}
	return c.desired
}

func (c *Coordinator) queueShortcut() {
	if !c.queued.CompareAndSwap(false, true) {
		return
	}
	go mygo.RunOnMain(func() {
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
		mygo.GlobalShortcut.Unregister(c.registered.key)
		c.registered = binding{}
	}
	if next.key == "" {
		return
	}
	if err := mygo.GlobalShortcut.Register(next.key, func() { c.trigger(next.cueID) }); err != nil {
		return // Pointer and command activation remain available.
	}
	current := c.currentBinding()
	if current.cueID != next.cueID || current.key != next.key {
		mygo.GlobalShortcut.Unregister(next.key)
		return
	}
	c.registered = next
}

// Stop runs on the mygo main thread during Helper shutdown.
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
		if err == nil && resp.Triggered && resp.Result != nil &&
			resp.Result.Effect != nil && resp.Result.Effect.Kind == plugin.ActionEffectOpen {
			_ = cue.ExecuteOpenEffect(resp.Result.Effect.Target, resp.Result.Effect.Value)
		}
	}()
}
