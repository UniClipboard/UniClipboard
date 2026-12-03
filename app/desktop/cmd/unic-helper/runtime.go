package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/setupstate"
	"github.com/uniclipboard/unic/app/desktop/internal/trayapi"
	"github.com/uniclipboard/unic/app/desktop/internal/trayconfig"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

type trayRuntime struct {
	ctx                     context.Context
	cancel                  context.CancelFunc
	dir, socket, executable string
	client                  *trayapi.Client
	settings                *trayconfig.Manager
	launcher, background    bool
	mode                    string
	hostReady               chan struct{}
	launcherHandled         atomic.Bool

	opening              sync.Mutex // serializes GUI activation, close and quit
	transition           sync.Mutex // serializes service acquisition, release and shutdown
	wanted               bool
	retiring             bool
	quitRequested        bool
	owned                *lifecycle.Process
	active               servicelifecycle.Instance
	clipboardUnavailable bool
	cue                  *cuehelper.Coordinator
}

type trayStatus struct {
	Ready                bool   `json:"ready"`
	SetupRequired        bool   `json:"setup_required"`
	ClipboardUnavailable bool   `json:"clipboard_unavailable,omitempty"`
	Mode                 string `json:"mode"`
	ServicePID           int    `json:"service_pid"`
}

func (r *trayRuntime) status(ctx context.Context) (trayStatus, error) {
	admission := setupstate.CheckAdmission(r.dir)
	required := errors.Is(admission, setupstate.ErrSetupRequired) || errors.Is(admission, setupstate.ErrMigrationPending)
	if admission != nil && !required {
		return trayStatus{}, admission
	}
	r.transition.Lock()
	defer r.transition.Unlock()
	state := trayStatus{SetupRequired: required, Mode: r.settings.Current().Desktop.Mode}
	if r.retiring || r.active.ID == "" {
		return state, nil
	}
	current, err := r.probeService(ctx)
	if err == nil && current.ID == r.active.ID && current.PID == r.active.PID {
		state.Ready = true
		state.ServicePID = current.PID
		state.ClipboardUnavailable = r.clipboardUnavailable
	}
	return state, nil
}

func (r *trayRuntime) probeService(ctx context.Context) (servicelifecycle.Instance, error) {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	current, err := r.client.Service(probe)
	if err == nil && (current.ID == "" || current.PID <= 0 || current.Directory != r.dir || current.Retiring ||
		(current.Mode != servicelifecycle.ModeDesktop && current.Mode != servicelifecycle.ModeStandalone)) {
		return servicelifecycle.Instance{}, errors.New("unexpected desktop service identity")
	}
	return current, err
}

func (r *trayRuntime) start(ctx context.Context, mode string) error {
	r.transition.Lock()
	defer r.transition.Unlock()
	return r.startLocked(ctx, mode)
}

func (r *trayRuntime) startLocked(ctx context.Context, mode string) error {
	if r.retiring || r.ctx.Err() != nil {
		return desktopprocess.ErrUnavailable
	}
	if mode != "" {
		flow, err := setupstate.Open(r.dir)
		if err != nil {
			return err
		}
		if flow.Required() {
			if err := flow.Complete(ctx, mode == "skip-migration"); err != nil {
				return err
			}
		}
	}
	if err := setupstate.CheckAdmission(r.dir); err != nil {
		return err
	}
	r.wanted = true
	if r.active.ID != "" {
		return nil
	}
	owned, err := lifecycle.AcquireService(ctx, r.dir, r.socket, r.executable, setupstate.CheckAdmission, nil)
	if err != nil {
		return err
	}
	current, err := r.probeService(ctx)
	if err == nil && (owned == nil && current.Mode != servicelifecycle.ModeStandalone ||
		owned != nil && current.Mode != servicelifecycle.ModeDesktop) {
		err = errors.New("desktop service ownership changed during startup")
	}
	if err == nil && nativeAdapters {
		err = r.client.EnableDesktopClipboard(ctx)
		if r.clipboardUnavailable = trayapi.ReasonOf(err) == trayapi.ReasonClipboardUnsupported; r.clipboardUnavailable {
			err = nil
		}
	}
	if err != nil {
		if owned != nil {
			_ = owned.Stop()
		}
		return err
	}
	r.owned, r.active = owned, current
	return nil
}

func (r *trayRuntime) openGUI(ctx context.Context, action string) error {
	r.opening.Lock()
	defer r.opening.Unlock()
	if r.retiring || r.ctx.Err() != nil {
		return desktopprocess.ErrUnavailable
	}
	info, err := desktopprocess.LaunchEnv(ctx, r.dir, r.socket, desktopprocess.GUI, guiEnvironment(r.dir))
	if errors.Is(err, desktopprocess.ErrStaleBuild) {
		if retired, retireErr := desktopprocess.RetireStale(ctx, r.dir, desktopprocess.GUI); retireErr == nil && retired {
			info, err = desktopprocess.LaunchEnv(ctx, r.dir, r.socket, desktopprocess.GUI, guiEnvironment(r.dir))
		}
	}
	if err != nil {
		return err
	}
	allowForeground(info.PID)
	return desktopprocess.Call(ctx, r.dir, desktopprocess.GUI, "activate", action, nil)
}

var guiEnvironment = func(string) []string { return os.Environ() }

func (r *trayRuntime) handle(ctx context.Context, command string, raw json.RawMessage) (any, error) {
	select {
	case <-r.hostReady:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	switch command {
	case "status":
		return r.status(ctx)
	case "startup", "background":
		defer r.launcherHandled.Store(true)
		flow, err := setupstate.Open(r.dir)
		if err != nil {
			return nil, err
		}
		if flow.Required() {
			return nil, r.openGUI(ctx, "")
		}
		if command == "background" {
			return nil, r.start(ctx, "")
		}
		// The GUI can show startup while the tray acquires the service.
		go r.runAsync(r.startNormally)
		return nil, r.openGUI(ctx, "")
	case "start-runtime":
		var mode string
		if err := json.Unmarshal(raw, &mode); err != nil {
			var req struct {
				Mode string `json:"mode"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, errors.New("invalid Desktop startup request")
			}
			mode = req.Mode
		}
		if mode != "" && mode != "finish-setup" && mode != "skip-migration" {
			return nil, errors.New("invalid Desktop startup mode")
		}
		return nil, r.start(ctx, mode)
	case "open-gui":
		var action string
		if err := json.Unmarshal(raw, &action); err != nil {
			return nil, errors.New("invalid GUI activation request")
		}
		return nil, r.openGUI(ctx, action)
	case "gui-closed":
		return r.guiClosed(ctx)
	case "quit":
		r.requestQuit()
		return desktopprocess.ReplyAfter(nil, r.cancel), nil
	default:
		return nil, errors.New("unknown tray command")
	}
}

func (r *trayRuntime) startNormally(ctx context.Context) error { return r.start(ctx, "") }

func (r *trayRuntime) guiClosed(ctx context.Context) (any, error) {
	r.opening.Lock()
	defer r.opening.Unlock()
	cfg, _ := r.settings.Reload()
	if cfg.Desktop.Mode != "lightweight" {
		return nil, nil
	}
	retired, err := r.detachWithoutGUI(ctx)
	if err != nil || !retired {
		return nil, err
	}
	return desktopprocess.ReplyAfter(nil, r.cancel), nil
}

// The caller holds opening across the GUI probe and the service handoff.
func (r *trayRuntime) detachWithoutGUI(ctx context.Context) (bool, error) {
	if _, err := desktopprocess.Probe(ctx, r.dir, desktopprocess.GUI); err == nil {
		return false, nil
	} else if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return false, err
	}
	r.transition.Lock()
	defer r.transition.Unlock()
	if r.retiring {
		return false, desktopprocess.ErrUnavailable
	}
	if r.active.ID != "" && nativeAdapters && runtime.GOOS == "darwin" {
		_, _ = r.client.EnableDesktopNotifications(ctx)
	}
	if err := r.owned.Detach(ctx); err != nil {
		return false, err
	}
	r.owned = nil
	r.retiring = true
	return true, nil
}

func (r *trayRuntime) requestQuit() {
	r.opening.Lock()
	defer r.opening.Unlock()
	r.transition.Lock()
	defer r.transition.Unlock()
	r.retiring, r.quitRequested = true, true
}

func (r *trayRuntime) entered() {
	close(r.hostReady)
	r.cue = cuehelper.New(cuehelper.Options{
		Dir:            r.dir,
		Socket:         r.socket,
		Client:         r.client,
		Env:            guiEnvironment,
		NativeShortcut: nativeAdapters,
		Config: func() cuehelper.Config {
			cfg := r.settings.Current().Desktop.Cue
			return cuehelper.Config{
				Enabled:    cfg.EnabledOrDefault(),
				DurationMs: cfg.DurationOrDefault(),
				Shortcut:   cfg.Shortcut,
			}
		},
	})
	go r.cue.Run(r.ctx)
	go r.supervise()
	if !r.launcher {
		go r.runAsync(func(ctx context.Context) error {
			if r.background && r.mode == "lightweight" && setupstate.CheckAdmission(r.dir) == nil {
				if err := r.start(ctx, ""); err != nil {
					return err
				}
				r.opening.Lock()
				defer r.opening.Unlock()
				retired, err := r.detachWithoutGUI(ctx)
				if retired {
					r.cancel()
				}
				return err
			}
			command := "startup"
			if r.background {
				command = "background"
			}
			_, err := r.handle(ctx, command, nil)
			return err
		})
	}
}

func (r *trayRuntime) runAsync(work func(context.Context) error) {
	ctx, cancel := context.WithTimeout(r.ctx, 45*time.Second)
	defer cancel()
	if err := work(ctx); err != nil && ctx.Err() == nil {
		_, _ = os.Stderr.WriteString("unic-helper: desktop operation failed\n")
	}
}

func (r *trayRuntime) supervise() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.transition.Lock()
			if r.wanted && !r.retiring {
				r.checkService()
			}
			r.transition.Unlock()
		}
	}
}

func (r *trayRuntime) checkService() {
	if r.owned != nil {
		select {
		case <-r.owned.Done():
			r.owned = nil
		default:
			return
		}
	} else if r.active.ID != "" {
		current, err := r.probeService(r.ctx)
		if err == nil && current.ID == r.active.ID && current.Mode == servicelifecycle.ModeStandalone {
			return
		}
	}
	r.active = servicelifecycle.Instance{}
	ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
	defer cancel()
	_ = r.startLocked(ctx, "")
}

func (r *trayRuntime) close() {
	if r.cue != nil {
		r.cue.Stop()
	}
	r.cancel()
	r.opening.Lock()
	r.transition.Lock()
	retiring, quitRequested := r.retiring, r.quitRequested
	r.retiring = true
	owned := r.owned
	r.transition.Unlock()
	r.opening.Unlock()
	if retiring || owned != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		roles := []desktopprocess.Role{desktopprocess.GUI, desktopprocess.QuickPanel, desktopprocess.Cue}
		if quitRequested {
			roles = append(roles, desktopprocess.Update)
		}
		for _, role := range roles {
			if err := desktopprocess.Call(ctx, r.dir, role, "quit", nil, nil); err != nil {
				continue
			}
			_ = servicelaunch.Wait(ctx, func() (bool, error) {
				_, err := desktopprocess.Probe(ctx, r.dir, role)
				if errors.Is(err, desktopprocess.ErrUnavailable) {
					return true, nil
				}
				return false, err
			})
		}
		cancel()
	}
	if owned != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := owned.StopOnExit(ctx); err != nil {
			_, _ = os.Stderr.WriteString("unic-helper: desktop service cleanup failed\n")
		}
	}
}
