package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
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
	var snap stackhelper.Snapshot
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
	setRoleProcessName(desktopprocess.Stack)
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
	var initial stackhelper.Snapshot
	probeCtx, probeCancel := context.WithTimeout(ctx, time.Second)
	err := desktopprocess.Call(probeCtx, dir, desktopprocess.Helper, "stack-status", nil, &initial)
	probeCancel()
	hasHelper := err == nil
	if !hasHelper {
		initial = stackhelper.Snapshot{
			Active:   true,
			Mode:     stackhelper.ModeEmptyCollect,
			Capacity: stackhelper.DefaultCapacity,
		}
	} else if !initial.Active {
		return nil
	}

	signals := make(chan stackui.Signal, 16)
	var registration resourcereport.Registration
	defer registration.Close()
	refreshAudit := func() {
		_ = settings.Reload()
		registration.Set(ctx, api.NewClient(socket), "stack", settings.Current().Audit.Enabled)
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Stack, func(_ context.Context, command string, raw json.RawMessage) (any, error) {
		switch command {
		case "audit-refresh":
			refreshAudit()
			return nil, nil

		case "sync":
			var snap stackhelper.Snapshot
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &snap); err != nil {
					return nil, err
				}
			}
			select {
			case signals <- stackui.Signal{Snapshot: snap}:
			default:
			}
			return nil, nil
		case "close", "quit":
			var snap stackhelper.Snapshot
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &snap)
			}
			select {
			case signals <- stackui.Signal{Snapshot: snap, Close: true}:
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

	return stackui.RunWindow(ctx, settings.Current().Desktop, initial, signals, stackui.Actions{
		Prev:  func() { callHelper("stack-prev") },
		Next:  func() { callHelper("stack-next") },
		Paste: func() { callHelper("stack-paste") },
		Skip:  func() { callHelper("stack-skip") },
		Exit:  func() { callHelper("stack-exit") },
	})
}

func watchStackHelper(ctx context.Context, cancel context.CancelFunc, dir string, signals chan<- stackui.Signal) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(ctx, 500*time.Millisecond)
			var st stackhelper.Snapshot
			perr := desktopprocess.Call(pctx, dir, desktopprocess.Helper, "stack-status", nil, &st)
			pcancel()
			if perr != nil || !st.Active {
				select {
				case signals <- stackui.Signal{Snapshot: st, Close: true}:
				default:
				}
				cancel()
				return
			}
		}
	}
}

func syncStackOverlay(ctx context.Context, dir, socket string, snap stackhelper.Snapshot) {
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if !snap.Active {
		_ = desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "close", snap, nil)
		return
	}
	err := desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "sync", snap, nil)
	if errors.Is(err, desktopprocess.ErrStaleBuild) {
		if retired, retireErr := desktopprocess.RetireStale(callCtx, dir, desktopprocess.Stack); retireErr == nil && retired {
			err = desktopprocess.ErrUnavailable
		}
	}
	if errors.Is(err, desktopprocess.ErrUnavailable) {
		if _, launchErr := desktopprocess.Launch(callCtx, dir, socket, desktopprocess.Stack); launchErr != nil {
			return
		}
		_ = desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "sync", snap, nil)
	}
}
