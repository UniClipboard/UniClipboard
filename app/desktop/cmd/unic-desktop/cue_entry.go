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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelaunch"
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

// An explicit Cue request shares the resident window when Helper owns this
// profile. Only an absent Helper permits an independent window.
func refreshResidentCue(dir string, send *cuehelper.SendNotice) (bool, error) {
	held, err := desktopprocess.BackgroundRoleOwnsLock(dir)
	if err != nil || !held {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// A role may own the lock before its authenticated endpoint is ready.
	err = servicelaunch.Wait(ctx, func() (bool, error) {
		var err error
		if send != nil {
			err = desktopprocess.Call(ctx, dir, desktopprocess.Helper, "send-cue", send, nil)
		} else {
			err = desktopprocess.Call(ctx, dir, desktopprocess.Helper, "cue-refresh", nil, nil)
		}
		if errors.Is(err, desktopprocess.ErrUnavailable) {
			return false, nil
		}
		return err == nil, err
	})
	return true, err
}

func runCueEntry() error {
	dir, socket, err := resolveRunningCueService()
	if err != nil {
		return err
	}
	if handled, err := refreshResidentCue(dir, nil); handled || err != nil {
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
	if res.Result != nil {
		return cuehelper.ExecuteActionOutput(res.Result)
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
	if handled, err := refreshResidentCue(dir, fetchPendingSendNotice()); handled || err != nil {
		return err
	}
	return runCueRoleWithPaths(dir, socket, settings)
}

func runCueRoleWithPaths(dir, socket string, settings *config.Manager) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	c := api.NewClient(socket)
	fetchCtx, cancelFetch := context.WithTimeout(ctx, 2*time.Second)
	initial := fetchInitialCueState(fetchCtx, c)
	cancelFetch()
	if initial.Slot == nil && initial.Receive == nil && initial.Send == nil {
		return nil
	}

	var visible atomic.Value
	visible.Store("")
	signals := make(chan cue.Signal, 8)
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

		case "handoff":
			ready := make(chan cuehelper.SendNotice, 1)
			select {
			case signals <- cue.Signal{Handoff: ready}:
			case <-commandCtx.Done():
				return nil, commandCtx.Err()
			}
			select {
			case notice := <-ready:
				return notice, nil
			case <-commandCtx.Done():
				return nil, commandCtx.Err()
			}
		case "refresh", "clear":
			var identity cuehelper.Visibility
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
			case signals <- cue.Signal{Context: rctx, CueID: identity.CueID, Send: identity.Send, Clear: cmd == "clear", Shown: shown}:
			case <-rctx.Done():
				return nil, rctx.Err()
			}
			if cmd == "clear" {
				return map[string]bool{"ok": true}, nil
			}
			select {
			case id := <-shown:
				return cuehelper.Visibility{CueID: id}, nil
			case <-rctx.Done():
				return nil, rctx.Err()
			}
		case "quit":
			return desktopprocess.ReplyAfter(map[string]bool{"ok": true}, cancel), nil
		case "status":
			return cuehelper.Visibility{CueID: visible.Load().(string)}, nil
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
	// Close the race between the first probe and acquiring the standalone
	// role. A Helper arriving after this check waits for our lock instead.
	if handled, err := refreshResidentCue(dir, initial.SendNotice); handled || err != nil {
		return err
	}
	refreshAudit()

	return cue.RunWindow(ctx, c, settings.Current().Desktop, initial, signals, func(id string) { visible.Store(id) })
}

func fetchInitialCueState(ctx context.Context, c *api.Client) cue.InitialState {
	var initial cue.InitialState
	if st, err := c.Cue(ctx); err == nil && st.Slot != nil {
		initial.Slot = st.Slot
	}
	if notice := fetchPendingSendNotice(); notice != nil {
		if op, err := c.Operation(ctx, notice.OperationID); err == nil {
			if ss, ok := cuehelper.SendSnapshotFromOperation(op, func(id engineapi.DeviceID) string {
				return resolvePeerDisplayName(ctx, c, id)
			}, *notice); ok {
				initial.Send = &ss
				initial.SendNotice = notice
			}
		} else if notice.OperationID != "" {
			ss := cuehelper.SendSnapshotFromNotice(*notice)
			initial.Send = &ss
			initial.SendNotice = notice
		}
	}
	ops, err := c.Operations(ctx, api.OperationsFilter{Active: true})
	if err != nil {
		return initial
	}
	for _, op := range ops {
		if op.Kind != engineapi.OperationReceive || !cuehelper.ShouldShowReceiveCue(op.Receive) {
			continue
		}
		peerName := resolvePeerDisplayName(ctx, c, op.Receive.PeerID)
		if rs, ok := cuehelper.ReceiveSnapshotFromOperation(op, peerName); ok {
			initial.Receive = &rs
			break
		}
	}
	return initial
}

func fetchPendingSendNotice() *cuehelper.SendNotice {
	if opID := os.Getenv("UNIC_CUE_SEND_OP"); opID != "" {
		return &cuehelper.SendNotice{
			OperationID: opID,
			RequestID:   os.Getenv("UNIC_CUE_SEND_REQ"),
		}
	}
	return nil
}

func resolvePeerDisplayName(ctx context.Context, c *api.Client, id engineapi.DeviceID) string {
	status, err := c.Status(ctx)
	if err != nil {
		return ""
	}
	for _, p := range status.Peers {
		if engineapi.DeviceID(p.ID) != id {
			continue
		}
		if p.Name != "" {
			return p.Name
		}
		if p.UserName != "" {
			return p.UserName
		}
		return p.ReportedName
	}
	return ""
}
