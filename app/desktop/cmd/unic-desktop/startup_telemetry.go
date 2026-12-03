package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const desktopStartupEnv = "UNIC_DESKTOP_STARTUP_TOKEN"

type desktopStartupRequest struct {
	Elapsed time.Duration `json:"elapsed_ns"`
}

type desktopStartupActivation struct {
	Action string `json:"action"`
	Token  string `json:"token"`
}

type desktopStartupActivationReply struct {
	Claimed bool `json:"claimed"`
	Ready   bool `json:"ready"`
}

type desktopRuntimeStartup struct {
	Mode  runtimeStartMode `json:"mode"`
	Token string           `json:"token"`
	Kind  string           `json:"kind"`
}

type desktopStartupUpdate struct {
	Token  string `json:"token"`
	Stage  string `json:"stage,omitempty"`
	Result string `json:"result,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

type desktopStartup struct {
	token       string
	attempt     *observability.StartupAttempt
	done        chan struct{}
	serviceSeen atomic.Bool
}

func desktopStartupEnabled(settings *config.Manager) bool {
	if settings == nil {
		return false
	}
	current := settings.Current()
	return current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
}

func desktopStartupKind(flow *setupflow.Flow) string {
	if flow.MigrationPending() || flow.Required() && flow.State().Source != "" {
		return "migration"
	}
	if flow.Required() {
		return "setup"
	}
	return "normal"
}

func desktopStartupPermission(dir string) func() bool {
	path := filepath.Join(dir, "config.toml")
	return func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		current, err := config.Parse(data)
		return err == nil && current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
	}
}

func recordTrayLaunchFailure(dir string, flow *setupflow.Flow, elapsed time.Duration, err error) {
	attempt := observability.BeginStartup(dir, "desktop", releaseinfo.Version, elapsed, desktopStartupPermission(dir))
	if attempt == nil {
		return
	}
	attempt.Phase("tray")
	attempt.Kind(desktopStartupKind(flow))
	attempt.Finish(err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	attempt.Wait(ctx)
}

func (r *trayRuntime) beginDesktopStartup(elapsed time.Duration) *desktopStartup {
	if elapsed <= 0 || elapsed > time.Minute || !desktopStartupEnabled(r.settings) {
		return nil
	}
	r.startupMu.Lock()
	defer r.startupMu.Unlock()
	if r.startup != nil {
		return nil
	}
	attempt := observability.BeginStartup(r.dir, "desktop", releaseinfo.Version, elapsed, desktopStartupPermission(r.dir))
	if attempt == nil {
		return nil
	}
	attempt.Phase("tray")
	r.startup = &desktopStartup{token: rand.Text(), attempt: attempt, done: make(chan struct{})}
	return r.startup
}

func (s *desktopStartup) serviceReady(reused bool) {
	if s == nil || !s.serviceSeen.CompareAndSwap(false, true) {
		return
	}
	if reused {
		s.attempt.Service("reused")
	} else {
		s.attempt.Service("cold")
	}
}

func (r *trayRuntime) currentDesktopStartup(token string) *desktopStartup {
	r.startupMu.Lock()
	defer r.startupMu.Unlock()
	if r.startup != nil && r.startup.token == token {
		return r.startup
	}
	return nil
}

func (r *trayRuntime) endDesktopStartup(startup *desktopStartup, finish func()) {
	r.startupMu.Lock()
	defer r.startupMu.Unlock()
	if r.startup != startup {
		return
	}
	finish()
	close(startup.done)
	r.startup = nil
}

func (r *trayRuntime) desktopStartupUpdate(raw json.RawMessage) {
	var update desktopStartupUpdate
	if json.Unmarshal(raw, &update) != nil {
		return
	}
	startup := r.currentDesktopStartup(update.Token)
	if startup == nil {
		return
	}
	if update.Kind == "setup" || update.Kind == "migration" {
		startup.attempt.Kind(update.Kind)
	}
	if update.Stage == "history" {
		startup.attempt.Phase("history")
	}
	switch update.Result {
	case "ready":
		r.endDesktopStartup(startup, func() { startup.attempt.Finish(nil) })
	case "timeout":
		r.endDesktopStartup(startup, func() { startup.attempt.Finish(context.DeadlineExceeded) })
	case "failed":
		r.endDesktopStartup(startup, func() { startup.attempt.Finish(errors.New("desktop startup failed")) })
	}
}

func (r *trayRuntime) watchDesktopStartup(startup *desktopStartup, exited <-chan struct{}) {
	select {
	case <-startup.done:
	case <-r.ctx.Done():
	case <-exited:
		r.endDesktopStartup(startup, startup.attempt.Interrupt)
	}
}

type desktopStartupClient struct {
	token   string
	updates chan desktopStartupUpdate
}

func startDesktopStartupClient(ctx context.Context, dir, kind string) *desktopStartupClient {
	token := os.Getenv(desktopStartupEnv)
	_ = os.Unsetenv(desktopStartupEnv)
	if token == "" {
		return nil
	}
	s := &desktopStartupClient{token: token, updates: make(chan desktopStartupUpdate, 3)}
	if kind != "normal" {
		s.updates <- desktopStartupUpdate{Token: token, Kind: kind}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case update := <-s.updates:
				callCtx, cancel := context.WithTimeout(ctx, time.Second)
				_ = desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "startup-update", update, nil)
				cancel()
				if update.Result != "" {
					return
				}
			}
		}
	}()
	return s
}

func (s *desktopStartupClient) send(stage, result string) {
	if s == nil {
		return
	}
	select {
	case s.updates <- desktopStartupUpdate{Token: s.token, Stage: stage, Result: result}:
	default:
	}
}

func (s *desktopStartupClient) failed(err error) {
	result := "failed"
	if errors.Is(err, context.DeadlineExceeded) {
		result = "timeout"
	}
	if !errors.Is(err, context.Canceled) {
		s.send("", result)
	}
}
