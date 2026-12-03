package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/plugin"
)

func resolveRunningCueService() (dir, socket string, err error) {
	rawDir, err := paths.ResolveDir()
	if err != nil {
		return "", "", err
	}
	st, err := os.Stat(rawDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", errors.New("profile is not initialized and unicd is not running")
	}
	if err != nil {
		return "", "", err
	}
	if !st.IsDir() {
		return "", "", errors.New("invalid profile directory")
	}
	dir = rawDir
	if canon, err := paths.EvalSymlinks(rawDir); err == nil {
		dir = canon
	}
	dir = filepath.Clean(dir)
	socket = os.Getenv("UNIC_SOCK")
	if socket == "" {
		socket = filepath.Join(dir, "unic.sock")
	}
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), time.Second)
	svc, err := api.NewClient(socket).Service(probeCtx)
	cancelProbe()
	if err != nil {
		return "", "", fmt.Errorf("unicd is not running or unavailable: %w", err)
	}
	svcDir := svc.Directory
	if abs, err := filepath.Abs(svcDir); err == nil {
		svcDir = abs
	}
	if canon, err := paths.EvalSymlinks(svcDir); err == nil {
		svcDir = canon
	}
	if filepath.Clean(svcDir) != dir {
		return "", "", errors.New("unicd socket belongs to a different profile")
	}
	if svc.Retiring || svc.Mode == servicelifecycle.ModeCLITemporary {
		return "", "", errors.New("current unicd service is unavailable for Cue")
	}
	return dir, socket, nil
}

// runCueEntry handles `unic-desktop --cue`: refreshes an already-running Cue
// process in place or runs an ephemeral Floating Pill until the active slot
// expires, is dismissed, or is triggered, then exits.
func runCueEntry() error {
	dir, socket, err := resolveRunningCueService()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	callErr := desktopprocess.Call(ctx, dir, desktopprocess.Cue, "refresh", nil, nil)
	cancel()
	if callErr == nil {
		return nil
	}
	cfgPath := filepath.Join(dir, "config.toml")
	settings, err := config.Open(cfgPath, func(string, ...any) {})
	if err != nil {
		return err
	}
	setRoleProcessName(desktopprocess.Cue)
	return runCueRoleWithPaths(dir, socket, settings)
}

// runCueTriggerEntry handles `unic-desktop --cue-trigger`: triggers the active
// Cue primary action via POST /v1/cue/trigger, executes any returned open_url
// intent in the current graphical session, and exits (clean no-op when idle).
func runCueTriggerEntry() error {
	_, socket, err := resolveRunningCueService()
	if err != nil {
		return err
	}
	c := api.NewClient(socket)
	var b [12]byte
	_, _ = rand.Read(b[:])
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.TriggerCue(ctx, api.CueTriggerRequest{
		RequestID: "cue-trigger-" + hex.EncodeToString(b[:]),
	})
	if err != nil {
		return err
	}
	if !res.Triggered {
		return nil
	}
	if res.Result != nil && res.Result.Effect != nil && res.Result.Effect.Kind == plugin.ActionEffectOpen {
		return cue.ExecuteOpenEffect(res.Result.Effect.Target, res.Result.Effect.Value)
	}
	return nil
}

func runCueRole(settings *config.Manager) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	return runCueRoleWithPaths(dir, socket, settings)
}

func runCueRoleWithPaths(dir, socket string, settings *config.Manager) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	c := api.NewClient(socket)
	fetchCtx, cancelFetch := context.WithTimeout(ctx, 2*time.Second)
	st, err := c.Cue(fetchCtx)
	cancelFetch()
	if err != nil || st.Slot == nil {
		return nil
	}

	signals := make(chan cue.Signal, 8)
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Cue, func(_ context.Context, cmd string, _ json.RawMessage) (any, error) {
		switch cmd {
		case "refresh":
			select {
			case signals <- cue.Signal{Refresh: true}:
			default:
			}
			return map[string]bool{"ok": true}, nil
		case "clear", "quit":
			select {
			case signals <- cue.Signal{Clear: true}:
			default:
			}
			return desktopprocess.ReplyAfter(map[string]bool{"ok": true}, cancel), nil
		case "status":
			return map[string]bool{"active": true}, nil
		default:
			return nil, errors.New("unknown cue command")
		}
	})
	if errors.Is(err, desktopprocess.ErrRunning) {
		rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
		_ = desktopprocess.Call(rctx, dir, desktopprocess.Cue, "refresh", nil, nil)
		rcancel()
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()

	return cue.RunWindow(ctx, c, settings.Current().Desktop, *st.Slot, signals)
}
