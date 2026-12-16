//go:build desktop_e2e

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// Only the canonical E2E build can replace native event loops. Role IPC,
// processes, service ownership, adapter protocol and persistence stay real.
func init() {
	if os.Getenv("UNIC_DESKTOP_E2E_PROCESS_FIXTURE") == "1" {
		runRole = runProcessFixture
		capturePublicTarget = func() panelActivation { return panelActivation{Error: "target"} }
		if d, err := time.ParseDuration(os.Getenv("UNIC_DESKTOP_E2E_PANEL_IDLE_TIMEOUT")); err == nil && d > 0 {
			panelIdleTimeout = d
		}
	}
	if d, err := time.ParseDuration(os.Getenv("UNIC_DESKTOP_E2E_RESOURCE_INTERVAL")); err == nil && d > 0 {
		resourceReportInterval = d
	}
}
func runProcessFixture(role desktopprocess.Role, settings *config.Manager) error {
	ctx, cancel := roleContext()
	defer cancel()
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	if role == desktopprocess.Helper {
		r, err := newTrayRuntime(ctx, cancel, settings)
		if err != nil {
			return err
		}
		close(r.nativeReady)
		owner, err := desktopprocess.Acquire(ctx, dir, role, r.handler)
		if errors.Is(err, desktopprocess.ErrRunning) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = owner.Close() }()
		defer r.close()
		reporter := startRoleResourceReporter(ctx, "tray", socket, settings, "background")
		defer reporter.Close()
		settings.OnChange = func(previous, current config.Config, err error) {
			if err == nil {
				reporter.ApplySettings(current)
				if previous.Audit.Enabled != current.Audit.Enabled {
					go notifyAuditChange(ctx, r.dir)
				}
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		r.mu.Lock()
		r.state.Shortcut = shortcutStatus{Requested: settings.Current().Desktop.QuickPanelShortcutForPlatform()}
		r.mu.Unlock()
		flow, err := setupflow.Open(dir)
		if err != nil {
			return err
		}
		go r.watchPanelCopies()
		go func() {
			client := api.NewClient(socket)
			for ctx.Err() == nil {
				_ = client.Events(ctx, r.observePanelCopy)
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}()
		if !flow.Required() {
			if err = r.start(ctx, startNormally); err != nil {
				return err
			}
		}
		go r.supervise()
		<-ctx.Done()
		return nil
	}
	if role == desktopprocess.Cue || role == desktopprocess.Stack {
		var registration resourcereport.Registration
		defer registration.Close()
		refreshAudit := func() {
			_ = settings.Reload()
			registration.Set(ctx, api.NewClient(socket), string(role), settings.Current().Audit.Enabled)
		}
		handler := func(_ context.Context, command string, _ json.RawMessage) (any, error) {
			switch command {
			case "audit-refresh":
				refreshAudit()
				return nil, nil

			case "status":
				return roleStatus{Ready: true, Visible: true}, nil
			case "burn-cpu":
				deadline := time.Now().Add(300 * time.Millisecond)
				var count uint64
				for time.Now().Before(deadline) {
					count = count*1664525 + 1013904223
				}
				return count, nil
			case "quit":
				return desktopprocess.ReplyAfter(nil, cancel), nil
			default:
				return nil, errors.New("unknown fixture on-demand command")
			}
		}
		owner, err := desktopprocess.Acquire(ctx, dir, role, handler)
		if errors.Is(err, desktopprocess.ErrRunning) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = owner.Close() }()
		refreshAudit()
		<-ctx.Done()
		return nil
	}
	if role != desktopprocess.GUI && role != desktopprocess.QuickPanel {
		return errors.New("unknown desktop role")
	}
	var mu sync.Mutex
	visible := role == desktopprocess.GUI
	initialState := "background"
	if visible {
		initialState = "foreground"
	}
	roleName := string(role)
	if role == desktopprocess.QuickPanel {
		roleName = "quick_panel"
	}
	reporter := startRoleResourceReporter(ctx, roleName, socket, settings, initialState)
	settings.OnChange = func(_, current config.Config, err error) {
		if err == nil {
			reporter.ApplySettings(current)
		}
	}
	go func() { _ = settings.Watch(ctx) }()
	userClosed := false
	var panelBoard *clipboardintegration.PanelClipboard
	var panelWrites atomic.Int64
	if role == desktopprocess.QuickPanel {
		panelBoard = clipboardintegration.NewPanelClipboard(dir, &countingFixtureBoard{base: newDesktopBoard(), writes: &panelWrites})
		defer panelBoard.Close()
	}
	idle := panelIdleLifetime{
		dispatch: func(fn func()) {
			mu.Lock()
			defer mu.Unlock()
			fn()
		},
		canRetire: func() bool { return !visible && !panelBoard.RetainsClipboard() },
	}
	if panelBoard != nil {
		panelBoard.SetOwnershipChanged(func() { go idle.dispatch(idle.expire) })
	}
	touch := func() {
		if role == desktopprocess.QuickPanel {
			idle.touch()
		}
	}
	handler := func(ctx context.Context, command string, raw json.RawMessage) (any, error) {
		if role == desktopprocess.QuickPanel {
			switch command {
			case "quit":
				return desktopprocess.ReplyAfter(nil, cancel), nil
			case "panel-write-count":
				return panelWrites.Load(), nil
			case "panel-apply":
				mu.Lock()
				defer mu.Unlock()
				if idle.retiring {
					return nil, desktopprocess.ErrRetiring
				}
				var req clipboardRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
				if req.InterruptComplete {
					panelBoard.BeforeComplete = func() error { return errors.New("fixture interrupted completion") }
					defer func() { panelBoard.BeforeComplete = nil }()
				}
				mark, err := panelBoard.Apply(ctx, api.NewClient(socket), req.ID, req.Plain)
				failure := ""
				if err != nil {
					if errors.Is(err, clipboardintegration.ErrUncertain) {
						failure = "uncertain"
					} else {
						failure = quickpanel.FailureCode(err)
					}
				}
				return clipboardReply{Mark: mark, Failure: failure}, nil
			case "panel-open-main":
				var action string
				_ = json.Unmarshal(raw, &action)
				return nil, openMainFromPanel(ctx, dir, socket, action)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if idle.retiring {
			return nil, desktopprocess.ErrRetiring
		}
		flow, err := setupflow.Open(dir)
		if err != nil {
			return nil, err
		}
		switch command {
		case "status":
			status := roleStatus{Ready: !flow.Required(), SetupRequired: flow.Required(), Visible: visible}
			if role == desktopprocess.QuickPanel {
				status.PanelPID = os.Getpid()
			}
			return status, nil
		case "prewarm":
			touch()
			return nil, nil
		case "activate":
			touch()
			var act panelActivation
			_ = json.Unmarshal(raw, &act)
			if role == desktopprocess.QuickPanel && visible && act.Action == panelActionToggle {
				visible = false
				reporter.SetAppState("background")
				return nil, nil
			}
			visible = true
			reporter.SetAppState("foreground")
			return nil, nil
		case "focus", "favorites":
			touch()
			return nil, nil
		case "close":
			visible = false
			touch()
			reporter.SetAppState("background")
			if role == desktopprocess.GUI {
				userClosed = true
				return desktopprocess.ReplyAfter(nil, cancel), nil
			}
			return nil, nil
		case "quit":
			if role == desktopprocess.GUI {
				if _, err := os.Stat(filepath.Join(dir, "fixture-reject-gui-quit")); err == nil {
					return nil, errors.New("fixture rejected GUI quit")
				}
			}
			return desktopprocess.ReplyAfter(nil, cancel), nil
		case "complete-setup":
			return nil, desktopprocess.Call(ctx, dir, desktopprocess.Helper, "start-runtime", finishSetup, nil)
		default:
			return nil, errors.New("unknown fixture role command")
		}
	}
	owner, err := desktopprocess.Acquire(ctx, dir, role, handler)
	if errors.Is(err, desktopprocess.ErrRunning) {
		reporter.Close()
		return nil
	}
	if err != nil {
		reporter.Close()
		return err
	}
	mu.Lock()
	idle.retire = func() {
		go func() {
			owner.Drain()
			cancel()
		}()
	}
	touch()
	mu.Unlock()
	defer func() {
		reporter.Close()
		_ = owner.Close()
		mu.Lock()
		idle.stop()
		closed := userClosed
		mu.Unlock()
		if closed {
			notifyGUIClosed(dir)
		}
	}()
	<-ctx.Done()
	return nil
}

type clipboardReply struct {
	Mark    string `json:"mark"`
	Failure string `json:"failure"`
}

type clipboardRequest struct {
	ID                string `json:"id"`
	Plain             bool   `json:"plain"`
	Mark              string `json:"mark"`
	InterruptComplete bool   `json:"interrupt_complete,omitempty"`
}

type countingFixtureBoard struct {
	base   clipboardintegration.Board
	writes *atomic.Int64
}

func (b *countingFixtureBoard) Read() (clip.Snapshot, error) { return b.base.Read() }
func (b *countingFixtureBoard) Write(s clip.Snapshot) error {
	b.writes.Add(1)
	return b.base.Write(s)
}
