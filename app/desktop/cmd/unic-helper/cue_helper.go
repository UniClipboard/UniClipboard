package main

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
	"github.com/uniclipboard/unic/plugin"
)

// cueCoordinator subscribes to unicd /v1/events for cue.updated / cue.cleared,
// spawns or refreshes unic-desktop --role cue on demand, and manages the
// ephemeral Cue shortcut strictly while a Cue is visible.
type cueCoordinator struct {
	r *trayRuntime

	mu            sync.Mutex
	activeCueID   string
	registeredKey string
	fallbackTimer *time.Timer
	stopped       bool
}

func (c *cueCoordinator) run(ctx context.Context) {
	defer c.unregisterShortcut()
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.r.client.SubscribeEvents(ctx, func(kind, info string) {
			switch kind {
			case "cue.updated":
				c.onCueUpdated(info)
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

func (c *cueCoordinator) onCueUpdated(cueID string) {
	cfg := c.r.settings.Current().Desktop.Cue
	if !cfg.EnabledOrDefault() {
		return
	}

	// Spawn or refresh unic-desktop --role cue immediately without waiting on
	// global shortcut registration (which may hit a slow/unavailable portal on Wayland).
	go func() {
		ctx, cancel := context.WithTimeout(c.r.ctx, 10*time.Second)
		defer cancel()
		if err := desktopprocess.Call(ctx, c.r.dir, desktopprocess.Cue, "refresh", nil, nil); err == nil {
			return
		}
		_, err := desktopprocess.LaunchEnv(ctx, c.r.dir, c.r.socket, desktopprocess.Cue, guiEnvironment(c.r.dir))
		if errors.Is(err, desktopprocess.ErrStaleBuild) {
			if retired, rerr := desktopprocess.RetireStale(ctx, c.r.dir, desktopprocess.Cue); rerr == nil && retired {
				_, _ = desktopprocess.LaunchEnv(ctx, c.r.dir, c.r.socket, desktopprocess.Cue, guiEnvironment(c.r.dir))
			}
		}
	}()

	// Register ephemeral shortcut asynchronously strictly while Cue is active.
	go c.registerShortcut(cueID, cfg.Shortcut, time.Duration(cfg.DurationOrDefault())*time.Millisecond+35*time.Second)
}

func (c *cueCoordinator) onCueCleared(cueID string) {
	c.mu.Lock()
	match := cueID == "" || c.activeCueID == "" || c.activeCueID == cueID
	c.mu.Unlock()
	if !match {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = desktopprocess.Call(ctx, c.r.dir, desktopprocess.Cue, "clear", nil, nil)
	}()
	go c.unregisterShortcut()
}

func (c *cueCoordinator) registerShortcut(cueID, shortcut string, maxHold time.Duration) {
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

	if prevKey != "" && nativeAdapters {
		mygo.RunOnMain(func() { mygo.GlobalShortcut.Unregister(prevKey) })
	}
	if shortcut == "" || !nativeAdapters {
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

func (c *cueCoordinator) unregisterShortcut() {
	c.mu.Lock()
	key := c.registeredKey
	c.registeredKey = ""
	c.activeCueID = ""
	if c.fallbackTimer != nil {
		c.fallbackTimer.Stop()
		c.fallbackTimer = nil
	}
	c.mu.Unlock()

	if key != "" && nativeAdapters {
		mygo.RunOnMain(func() { mygo.GlobalShortcut.Unregister(key) })
	}
}

func (c *cueCoordinator) stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.unregisterShortcut()
}

func (c *cueCoordinator) handleShortcutPress(cueID string) {
	// Immediately release the ephemeral shortcut so Space is never held longer than needed.
	c.unregisterShortcut()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var b [12]byte
		_, _ = rand.Read(b[:])
		res, err := c.r.client.TriggerCue(ctx, cueID, "helper-cue-"+hex.EncodeToString(b[:]))
		if err != nil || !res.Triggered {
			return
		}
		if res.Result != nil && res.Result.Effect != nil && res.Result.Effect.Kind == plugin.ActionEffectOpen {
			_ = openHelperEffect(res.Result.Effect.Target, res.Result.Effect.Value)
		}
	}()
}

func openHelperEffect(target, value string) error {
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
