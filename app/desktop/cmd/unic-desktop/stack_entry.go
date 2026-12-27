package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
	stackwindow "github.com/uniclipboard/unic/app/desktop/internal/stackui/window"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// runStackEntry handles `unic-desktop --stack` (and `--quick-panel --stack`):
// asks the resident Helper to toggle an empty Floating Stack session if running,
// or opens a standalone fallback overlay window if no Helper is active.
func runStackEntry() error {
	dir, socket, err := resolveRunningCueService()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	var snap stack.Snapshot
	callErr := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "stack-toggle", nil, &snap)
	cancel()
	if callErr == nil {
		return nil
	}
	cfgPath := filepath.Join(dir, "config.toml")
	settings, err := config.Open(cfgPath, func(string, ...any) {})
	if err != nil {
		return err
	}
	host.SetRoleProcessName(desktopprocess.Stack)
	return runStackRoleWithPaths(dir, socket, settings)
}

func runStackRole(settings *config.Manager) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	return runStackRoleWithPaths(dir, socket, settings)
}

func runStackRoleWithPaths(dir, socket string, settings *config.Manager) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Seed initial state from Helper if active.
	var initial stack.Snapshot
	probeCtx, probeCancel := context.WithTimeout(ctx, time.Second)
	err := desktopprocess.Call(probeCtx, dir, desktopprocess.Helper, "stack-status", nil, &initial)
	probeCancel()
	hasHelper := err == nil
	if !hasHelper {
		initial = stack.Snapshot{
			Active:   true,
			Mode:     stack.ModeEmptyCollect,
			Capacity: stack.DefaultCapacity,
		}
	} else if !initial.Active {
		return nil
	}

	var fallback *clipboardintegration.PanelClipboard
	var fallbackMu sync.Mutex
	var lastMark string
	if runtime.GOOS == "linux" && hasHelper && host.UseDaemonClipboard {
		fallback = clipboardintegration.NewPanelClipboard(dir, newWindowBoard())
		defer fallback.Close()
	}
	signals := make(chan stackwindow.Signal, 16)
	var registration resourcereport.Registration
	defer registration.Close()
	refreshAudit := func() {
		_ = settings.Reload()
		registration.Set(ctx, api.NewClient(socket), "stack", settings.Current().Audit.Enabled)
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Stack, func(call context.Context, command string, raw json.RawMessage) (any, error) {
		switch command {
		case "apply-entry", "match-entry":
			var value string
			if fallback == nil || json.Unmarshal(raw, &value) != nil || value == "" {
				return nil, errors.New("invalid clipboard request")
			}
			fallbackMu.Lock()
			defer fallbackMu.Unlock()
			if command == "match-entry" {
				if value != lastMark {
					return false, nil
				}
				lastMark = ""
				return fallback.Matches(value), nil
			}
			apply, stop := context.WithTimeout(call, 5*time.Second)
			defer stop()
			var applying bool
			if desktopprocess.Call(apply, dir, desktopprocess.Helper, "stack-applying", value, &applying) != nil || !applying {
				return nil, errors.New("stale stack entry")
			}
			lastMark = ""
			mark, err := fallback.ApplyLocalOnly(apply, api.NewClient(socket), value, false)
			if err != nil {
				return nil, errors.New("stack copy failed")
			}
			lastMark = mark
			return mark, nil
		case "audit-refresh":
			refreshAudit()
			return nil, nil

		case "sync":
			var snap stack.Snapshot
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &snap); err != nil {
					return nil, err
				}
			}
			select {
			case signals <- stackwindow.Signal{Snapshot: snap}:
			default:
			}
			return nil, nil
		case "close", "quit":
			var snap stack.Snapshot
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &snap)
			}
			select {
			case signals <- stackwindow.Signal{Snapshot: snap, Close: true}:
			default:
			}
			return nil, nil
		default:
			return nil, errors.New("unknown stack command")
		}
	})
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	refreshAudit()

	callHelper := func(cmd string) {
		go func() {
			cctx, ccancel := context.WithTimeout(ctx, 2*time.Second)
			defer ccancel()
			_ = desktopprocess.Call(cctx, dir, desktopprocess.Helper, cmd, nil, nil)
		}()
	}

	if hasHelper {
		go watchStackHelper(ctx, cancel, dir, signals)
	}

	cfg := settings.Current().Desktop
	return stackwindow.RunWindow(ctx, cfg.Language, cfg.ColorMode, initial, signals, stackui.Callbacks{
		OnPrev:  func() { callHelper("stack-prev") },
		OnNext:  func() { callHelper("stack-next") },
		OnPaste: func() { callHelper("stack-paste") },
		OnSkip:  func() { callHelper("stack-skip") },
		OnExit:  func() { callHelper("stack-exit") },
	})
}

func watchStackHelper(ctx context.Context, cancel context.CancelFunc, dir string, signals chan<- stackwindow.Signal) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(ctx, 500*time.Millisecond)
			var st stack.Snapshot
			perr := desktopprocess.Call(pctx, dir, desktopprocess.Helper, "stack-status", nil, &st)
			pcancel()
			if perr != nil || !st.Active {
				select {
				case signals <- stackwindow.Signal{Snapshot: st, Close: true}:
				default:
				}
				cancel()
				return
			}
		}
	}
}
