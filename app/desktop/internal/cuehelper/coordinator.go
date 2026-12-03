// Package cuehelper coordinates ephemeral Cue window lifecycle and shortcuts
// from the desktop helper role (both single-binary unic-desktop --role helper
// and split unic-helper).
package cuehelper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/trayapi"
	"github.com/uniclipboard/unic/plugin"
)

// Config holds the live Cue settings queried on each cue.updated event.
type Config struct {
	Enabled    bool
	DurationMs int
	Shortcut   string
}

// Options configure a Coordinator.
type Options struct {
	Dir            string
	Socket         string
	Client         *trayapi.Client
	Config         func() Config
	Env            func(dir string) []string
	NativeShortcut bool
}

// Coordinator subscribes to unicd /v1/events for cue.updated / cue.cleared,
// spawns or refreshes unic-desktop --role cue on demand, and manages the
// ephemeral Cue shortcut strictly while a Cue is visible.
type Coordinator struct {
	opts Options

	mu            sync.Mutex
	activeCueID   string
	registeredKey string
	fallbackTimer *time.Timer
	stopped       bool
}

// New constructs a Coordinator.
func New(opts Options) *Coordinator {
	if opts.Client == nil && opts.Socket != "" {
		opts.Client = trayapi.NewClient(opts.Socket)
	}
	if opts.Env == nil {
		opts.Env = func(string) []string { return os.Environ() }
	}
	return &Coordinator{opts: opts}
}

// Run subscribes to unicd events until ctx is canceled.
func (c *Coordinator) Run(ctx context.Context) {
	defer c.unregisterShortcut()
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.opts.Client.SubscribeEvents(ctx, func(kind, info string) {
			switch kind {
			case "cue.updated":
				c.onCueUpdated(ctx, info)
			case "cue.cleared":
				c.onCueCleared(info)
			}
		})
		if ctx.Err() != nil {
			return
		}
		_ = err
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (c *Coordinator) onCueUpdated(parentCtx context.Context, cueID string) {
	cfg := c.opts.Config()
	if !cfg.Enabled {
		return
	}
	durationMs := cfg.DurationMs
	if durationMs <= 0 {
		durationMs = 5000
	}

	// Spawn or refresh unic-desktop --role cue immediately without waiting on
	// global shortcut registration (which may hit a slow/unavailable portal on Wayland).
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		defer cancel()
		if err := desktopprocess.Call(ctx, c.opts.Dir, desktopprocess.Cue, "refresh", nil, nil); err == nil {
			return
		}
		_, err := desktopprocess.LaunchEnv(ctx, c.opts.Dir, c.opts.Socket, desktopprocess.Cue, c.opts.Env(c.opts.Dir))
		if errors.Is(err, desktopprocess.ErrStaleBuild) {
			if retired, rerr := desktopprocess.RetireStale(ctx, c.opts.Dir, desktopprocess.Cue); rerr == nil && retired {
				_, _ = desktopprocess.LaunchEnv(ctx, c.opts.Dir, c.opts.Socket, desktopprocess.Cue, c.opts.Env(c.opts.Dir))
			}
		}
	}()

	// Register ephemeral shortcut asynchronously strictly while Cue is active.
	go c.registerShortcut(cueID, cfg.Shortcut, time.Duration(durationMs)*time.Millisecond+35*time.Second)
}

func (c *Coordinator) onCueCleared(cueID string) {
	c.mu.Lock()
	match := cueID == "" || c.activeCueID == "" || c.activeCueID == cueID
	c.mu.Unlock()
	if !match {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = desktopprocess.Call(ctx, c.opts.Dir, desktopprocess.Cue, "clear", nil, nil)
	}()
	go c.unregisterShortcut()
}

func (c *Coordinator) registerShortcut(cueID, shortcut string, maxHold time.Duration) {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	prevKey := c.registeredKey
	if c.fallbackTimer != nil {
		c.fallbackTimer.Stop()
		c.fallbackTimer = nil
	}
	c.activeCueID = cueID
	c.registeredKey = ""
	c.mu.Unlock()

	if prevKey != "" && c.opts.NativeShortcut {
		mygo.RunOnMain(func() { mygo.GlobalShortcut.Unregister(prevKey) })
	}
	if shortcut == "" || !c.opts.NativeShortcut {
		return
	}

	mygo.RunOnMain(func() {
		err := mygo.GlobalShortcut.Register(shortcut, func() {
			c.handleShortcutPress(cueID)
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "unic-helper: ephemeral cue shortcut %q unavailable, continuing with pointer/command trigger: %v\n", shortcut, err)
			return
		}
		c.mu.Lock()
		if c.stopped || c.activeCueID != cueID {
			c.mu.Unlock()
			mygo.GlobalShortcut.Unregister(shortcut)
			return
		}
		c.registeredKey = shortcut
		c.fallbackTimer = time.AfterFunc(maxHold, func() {
			c.unregisterShortcut()
		})
		c.mu.Unlock()
	})
}

func (c *Coordinator) unregisterShortcut() {
	c.mu.Lock()
	key := c.registeredKey
	c.registeredKey = ""
	c.activeCueID = ""
	if c.fallbackTimer != nil {
		c.fallbackTimer.Stop()
		c.fallbackTimer = nil
	}
	c.mu.Unlock()

	if key != "" && c.opts.NativeShortcut {
		mygo.RunOnMain(func() { mygo.GlobalShortcut.Unregister(key) })
	}
}

// Stop releases any active ephemeral shortcut and prevents further registrations.
func (c *Coordinator) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.unregisterShortcut()
}

func (c *Coordinator) handleShortcutPress(cueID string) {
	// Immediately release the ephemeral shortcut so Space is never held longer than needed.
	c.unregisterShortcut()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var b [12]byte
		_, _ = rand.Read(b[:])
		res, err := c.opts.Client.TriggerCue(ctx, cueID, "helper-cue-"+hex.EncodeToString(b[:]))
		if err != nil || !res.Triggered {
			return
		}
		if res.Result != nil && res.Result.Effect != nil && res.Result.Effect.Kind == plugin.ActionEffectOpen {
			_ = openEffect(res.Result.Effect.Target, res.Result.Effect.Value)
		}
	}()
}

func openEffect(target, value string) error {
	switch target {
	case plugin.OpenEffectTargetURI:
		if err := plugin.ValidateOpenURI(value); err != nil {
			return err
		}
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", value)
		case "windows":
			cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", value)
		default:
			cmd = exec.Command("xdg-open", value)
		}
		return cmd.Start()
	case plugin.OpenEffectTargetFile:
		if err := plugin.ValidateOpenFilePath(value); err != nil {
			return err
		}
		value = filepath.Clean(value)
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", value)
		case "windows":
			cmd = exec.Command("rundll32", "shell32.dll,ShellExec_RunDLL", value)
		default:
			cmd = exec.Command("xdg-open", value)
		}
		return cmd.Start()
	case plugin.OpenEffectTargetReveal:
		if err := plugin.ValidateRevealPath(value); err != nil {
			return err
		}
		value = filepath.Clean(value)
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", "-R", value)
		case "windows":
			cmd = exec.Command("explorer.exe", "/select,"+value)
		default:
			dir := value
			if err := plugin.ValidateOpenFilePath(value); err == nil {
				dir = filepath.Dir(value)
			}
			cmd = exec.Command("xdg-open", dir)
		}
		return cmd.Start()
	default:
		return errors.New("unknown open effect target")
	}
}
