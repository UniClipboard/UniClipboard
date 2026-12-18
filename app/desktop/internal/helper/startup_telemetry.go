package helper

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

type desktopStartup struct {
	token       string
	attempt     *observability.StartupAttempt
	done        chan struct{}
	serviceSeen atomic.Bool
}

func (r *trayRuntime) beginDesktopStartup(elapsed time.Duration) *desktopStartup {
	if elapsed <= 0 || elapsed > time.Minute || !host.StartupEnabled(r.settings) {
		return nil
	}
	r.startupMu.Lock()
	defer r.startupMu.Unlock()
	if r.startup != nil {
		return nil
	}
	attempt := observability.BeginStartup(r.dir, "desktop", releaseinfo.Version, elapsed, host.StartupPermission(r.dir))
	if attempt == nil {
		return nil
	}
	attempt.Phase("tray")
	r.startup = &desktopStartup{token: rand.Text(), attempt: attempt, done: make(chan struct{})}
	return r.startup
}

func (s *desktopStartup) reusedService() {
	if s == nil || s.serviceSeen.Load() {
		return
	}
	s.attempt.Phase("service")
	s.serviceReady(true)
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
	var update host.StartupUpdate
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
