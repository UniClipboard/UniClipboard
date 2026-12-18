package observability

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

const (
	startupSlowAfter = 30 * time.Second
	startupMaxAge    = 24 * time.Hour
)

// StartupAttempt is a foreground launch. Its methods capture transitions in
// memory. A worker owns the bounded journal and consults the host's telemetry
// preference before storing any measurement.
type StartupAttempt struct {
	mu         sync.Mutex
	started    time.Time
	stageStart time.Time
	current    startupMeasurement
	slow       *startupMeasurement
	wake       chan struct{}
	done       chan struct{}
}

type startupStage struct {
	Phase      string `json:"phase"`
	DurationMS int64  `json:"duration_ms"`
}

type startupMeasurement struct {
	Product    string         `json:"product"`
	Version    string         `json:"version"`
	Kind       string         `json:"kind"`
	Service    string         `json:"service"`
	Phase      string         `json:"phase"`
	Result     string         `json:"result"`
	Code       string         `json:"code,omitempty"`
	DurationMS int64          `json:"duration_ms"`
	Stages     []startupStage `json:"stages,omitempty"`
}

// BeginStartup starts one attempt for the product. Elapsed accounts for work
// measured by the native or launcher entry point before this Go call.
func BeginStartup(dir, product, version string, elapsed time.Duration, enabled func() bool) *StartupAttempt {
	phase := "tray"
	if product == "mobile" {
		phase = "native"
	}
	if dir == "" || enabled == nil || (product != "desktop" && product != "mobile") || elapsed < 0 || elapsed >= startupMaxAge {
		return nil
	}
	version = safeVersion(version)
	started := time.Now().Add(-elapsed)
	a := &StartupAttempt{
		started: started, stageStart: started, wake: make(chan struct{}, 1), done: make(chan struct{}),
		current: startupMeasurement{Product: product, Version: version, Kind: "normal", Service: "unknown", Phase: phase, Result: "running"},
	}
	go func() {
		defer close(a.done)
		a.journal(dir, product, enabled)
	}()
	return a
}

func startupPhases(product string) []string {
	if product == "desktop" {
		return []string{"tray", "service", "window", "history"}
	}
	return []string{"native", "engine", "history"}
}

func (a *StartupAttempt) Phase(phase string) {
	a.update(func(now time.Time) {
		phases := startupPhases(a.current.Product)
		if !slices.Contains(phases, phase) || phase == a.current.Phase || slices.ContainsFunc(a.current.Stages, func(stage startupStage) bool { return stage.Phase == phase }) {
			return
		}
		a.closeStage(now)
		a.current.Phase = phase
		a.stageStart = now
	})
}

func startupKind(kind string) bool {
	return kind == "normal" || kind == "setup" || kind == "migration" || kind == "restore" || kind == "resume"
}

func (a *StartupAttempt) Kind(kind string) {
	if startupKind(kind) {
		a.update(func(time.Time) { a.current.Kind = kind })
	}
}

func (a *StartupAttempt) Service(service string) {
	if service == "cold" || service == "reused" {
		a.update(func(time.Time) {
			if a.current.Product == "desktop" {
				a.current.Service = service
			}
		})
	}
}

func (a *StartupAttempt) Finish(err error) {
	a.update(func(now time.Time) {
		a.closeStage(now)
		a.current.Result, a.current.Code = startupOutcome(err)
		var engineErr *engine.Error
		if errors.As(err, &engineErr) && engineErr != nil {
			switch engineErr.Code {
			case engineapi.CodeTimeout, engineapi.CodePermissionDenied, engineapi.CodeNotFound:
				a.current.Result, a.current.Code = "failed", string(engineErr.Code)
			case engineapi.CodeCancelled:
				a.current.Result, a.current.Code = "cancelled", "cancelled"
			}
		}
		a.current.DurationMS = now.Sub(a.started).Milliseconds()
	})
}

// Interrupt ends a launch whose foreground window exited before readiness.
func (a *StartupAttempt) Interrupt() {
	a.update(func(time.Time) {
		a.current.Result, a.current.Stages = "interrupted", nil
	})
}

// Discard drops a launch request that only brought an existing window forward.
func (a *StartupAttempt) Discard() {
	a.update(func(time.Time) { a.current.Result = "discarded" })
}

// Wait gives a short-lived launcher a bounded chance to finish writing a
// terminal failure before it exits. The normal foreground launch never waits.
func (a *StartupAttempt) Wait(ctx context.Context) {
	if a == nil {
		return
	}
	select {
	case <-a.done:
	case <-ctx.Done():
	}
}

func (a *StartupAttempt) closeStage(now time.Time) {
	a.current.Stages = append(a.current.Stages, startupStage{a.current.Phase, now.Sub(a.stageStart).Milliseconds()})
}

func (a *StartupAttempt) markSlow(now time.Time) {
	if a.slow == nil && now.Sub(a.started) >= startupSlowAfter {
		slow := a.current
		slow.Result = "slow"
		slow.DurationMS = startupSlowAfter.Milliseconds()
		slow.Stages = nil
		a.slow = &slow
	}
}

func (a *StartupAttempt) update(f func(time.Time)) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current.Result != "running" {
		return
	}
	now := time.Now()
	a.markSlow(now)
	f(now)
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func validStartup(m startupMeasurement, product string) bool {
	if m.Product != product || safeVersion(m.Version) != m.Version || m.Version == "" || !startupKind(m.Kind) ||
		m.DurationMS < 0 || m.DurationMS > startupMaxAge.Milliseconds() {
		return false
	}
	if m.Service != "unknown" && (product != "desktop" || (m.Service != "cold" && m.Service != "reused")) {
		return false
	}
	phases := startupPhases(product)
	if !slices.Contains(phases, m.Phase) || len(m.Stages) > len(phases) {
		return false
	}
	var seen uint8
	for _, stage := range m.Stages {
		i := slices.Index(phases, stage.Phase)
		if i < 0 || seen&(1<<i) != 0 || stage.DurationMS < 0 || stage.DurationMS > startupMaxAge.Milliseconds() {
			return false
		}
		seen |= 1 << i
	}
	switch m.Result {
	case "running", "interrupted", "succeeded", "slow":
		return m.Code == ""
	case "cancelled":
		return m.Code == "cancelled"
	case "failed":
		switch m.Code {
		case "timeout", "permission_denied", "not_found", "unavailable", "directory_in_use", "process_exited":
			return true
		}
	}
	return false
}
