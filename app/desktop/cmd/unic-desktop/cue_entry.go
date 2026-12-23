package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	cuewindow "github.com/uniclipboard/unic/app/desktop/internal/cue/window"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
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
	host.SetRoleProcessName(desktopprocess.Cue)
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
	return cue.Trigger(context.Background(), api.NewClient(socket), "", "", "cue-trigger-", cuehelper.ExecuteActionOutput)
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
	initial := cue.Initial(fetchCtx, c, func(ctx context.Context) *cuemodel.SendNotice { return fetchPendingSendNotice(ctx, dir) })
	cancelFetch()
	if initial.Slot == nil && initial.Receive == nil && initial.Send == nil {
		return nil
	}

	var visible atomic.Value
	visible.Store("")
	signals := make(chan cuewindow.Signal, 8)
	var registration resourcereport.Registration
	defer registration.Close()
	refreshAudit := func() {
		_ = settings.Reload()
		registration.Set(ctx, c, "cue", settings.Current().Audit.Enabled)
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Cue, func(commandCtx context.Context, cmd string, payload json.RawMessage) (any, error) {
		switch cmd {
		case "audit-refresh":
			refreshAudit()
			return nil, nil

		case "refresh", "clear":
			var identity cuemodel.Visibility
			if len(payload) != 0 {
				if err := json.Unmarshal(payload, &identity); err != nil {
					return nil, errors.New("invalid cue command payload")
				}
			}
			if cmd == "clear" && identity.CueID == "" {
				return nil, errors.New("clear requires a cue id")
			}
			rctx, rcancel := context.WithTimeout(commandCtx, 2*time.Second)
			defer rcancel()
			shown := make(chan string, 1)
			select {
			case signals <- cuewindow.Signal{Context: rctx, CueID: identity.CueID, Send: identity.Send, Clear: cmd == "clear", Shown: shown}:
			case <-rctx.Done():
				return nil, rctx.Err()
			}
			if cmd == "clear" {
				return map[string]bool{"ok": true}, nil
			}
			select {
			case id := <-shown:
				return cuemodel.Visibility{CueID: id}, nil
			case <-rctx.Done():
				return nil, rctx.Err()
			}
		case "quit":
			return desktopprocess.ReplyAfter(map[string]bool{"ok": true}, cancel), nil
		case "status":
			return cuemodel.Visibility{CueID: visible.Load().(string)}, nil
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
	refreshAudit()

	var notices sync.WaitGroup
	defer func() {
		cancel()
		notices.Wait()
	}()
	notify := func(command, id string) {
		notices.Go(func() {
			nctx, ncancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer ncancel()
			_ = desktopprocess.Call(nctx, dir, desktopprocess.Helper, command, cuemodel.Visibility{CueID: id}, nil)
		})
	}
	cfg := settings.Current().Desktop
	session := cue.NewSession(ctx, c, cfg.Cue, initial, cuehelper.ExecuteActionOutput)
	var initialID string
	if initial.Slot != nil {
		initialID = initial.Slot.CueID
	}
	return cuewindow.RunWindow(session, cfg.Language, cfg.ColorMode, initialID, signals, func(id string) {
		old := visible.Swap(id).(string)
		if old != "" {
			notify("cue-hidden", old)
		}
		if id != "" {
			notify("cue-visible", id)
		}
	})
}

func fetchPendingSendNotice(ctx context.Context, dir string) *cuemodel.SendNotice {
	probeCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	var notice *cuemodel.SendNotice
	err := desktopprocess.Call(probeCtx, dir, desktopprocess.Helper, "cue-send-status", nil, &notice)
	cancel()
	if err == nil && notice != nil && (notice.OperationID != "" || notice.RequestID != "") {
		return notice
	}
	if opID := os.Getenv("UNIC_CUE_SEND_OP"); opID != "" {
		return &cuemodel.SendNotice{
			OperationID: opID,
			RequestID:   os.Getenv("UNIC_CUE_SEND_REQ"),
		}
	}
	return nil
}
