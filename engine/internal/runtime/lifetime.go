// Package runtime owns call admission, the publication boundary, the current
// run generation, settings revision, and terminal draining.
// The lifetime state machine never performs network I/O.
package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

const (
	Created   = "created"
	Starting  = "starting"
	Running   = "running"
	Stopping  = "stopping"
	Stopped   = "stopped"
	Closed    = "closed"
	Active    = "active"
	Suspended = "suspended"
)

// AdmissionClass classifies an incoming SDK call for lifecycle gating.
type AdmissionClass uint8

const (
	AdmitMutation       AdmissionClass = iota // general mutations and lifecycle control
	AdmitQuery                                // read-only state, device, history, operation, plugin, audit queries
	AdmitHistoryMutate                        // history mutations (allowed only in Created or Running)
	AdmitConfigMutate                         // settings and host capability updates (allowed only in Created or Running)
	AdmitHistoryContent                       // history content reads (forbidden in Starting or Stopping)
	AdmitLeaseRelease                         // ReleaseContent (always allowed until Close seals admission)
)

// Lifetime owns the Engine's publication mutex, lifecycle phases, admission
// classes, run generation, settings revision, and shutdown drain.
// Control serializes startup, suspension and teardown.
type Lifetime[L, M ~string] struct {
	mu            sync.Mutex
	phase         L
	mode          M
	closing       bool
	settingsRev   uint64
	netGen        uint64
	calls         sync.WaitGroup
	Workers       sync.WaitGroup
	Commits       sync.RWMutex
	control       chan struct{}
	startCancel   context.CancelFunc
	started       chan struct{}
	run           context.Context
	stopRun       context.CancelFunc
	transfers     context.Context
	stopTransfers context.CancelCauseFunc
	generation    atomic.Uint64
	stopped       chan struct{}
	closed        chan struct{}
	failure       string
}

// New constructs a Lifetime that owns its publication mutex and starts at
// settings revision 1, phase Created, mode Active.
func New[L, M ~string]() *Lifetime[L, M] {
	return &Lifetime[L, M]{
		phase:       Created,
		mode:        Active,
		settingsRev: 1,
		control:     make(chan struct{}, 1),
		stopped:     make(chan struct{}),
		closed:      make(chan struct{}),
	}
}

// Lock acquires Runtime's publication boundary mutex.
func (l *Lifetime[L, M]) Lock() { l.mu.Lock() }

// Unlock releases Runtime's publication boundary mutex.
func (l *Lifetime[L, M]) Unlock() { l.mu.Unlock() }

// Mutex exposes the publication mutex only for leaf helpers that serialize
// timers with publication during domain transitions.
func (l *Lifetime[L, M]) Mutex() *sync.Mutex { return &l.mu }

func (l *Lifetime[L, M]) Phase() L     { return l.phase }
func (l *Lifetime[L, M]) Mode() M      { return l.mode }
func (l *Lifetime[L, M]) Active() bool { return l.phase == Running && l.mode == Active }
func (l *Lifetime[L, M]) Stopping() bool {
	return l.phase == Stopping || l.phase == Stopped || l.phase == Closed
}
func (l *Lifetime[L, M]) Closing() bool              { return l.closing }
func (l *Lifetime[L, M]) CanEditPlugins() bool       { return l.phase == Running && !l.closing }
func (l *Lifetime[L, M]) Run() context.Context       { return l.run }
func (l *Lifetime[L, M]) Transfers() context.Context { return l.transfers }
func (l *Lifetime[L, M]) NetworkUp() bool            { return l.stopRun != nil }
func (l *Lifetime[L, M]) Generation() uint64         { return l.generation.Load() }
func (l *Lifetime[L, M]) Started() <-chan struct{}   { return l.started }
func (l *Lifetime[L, M]) Stopped() <-chan struct{}   { return l.stopped }

// SettingsRevision returns the current settings revision. Caller holds Lock().
func (l *Lifetime[L, M]) SettingsRevision() uint64 { return l.settingsRev }

// CheckSettingsRevision validates the caller's expected revision. Caller holds Lock().
func (l *Lifetime[L, M]) CheckSettingsRevision(expected uint64) *fault.Error {
	if expected != l.settingsRev {
		return fault.New(fault.Conflict, "the settings changed; read them again")
	}
	return nil
}

// AdvanceSettingsRevision increments and returns the settings revision. Caller holds Lock().
func (l *Lifetime[L, M]) AdvanceSettingsRevision() uint64 {
	l.settingsRev++
	return l.settingsRev
}

// NetworkGeneration returns the current network change counter. Caller holds Lock().
func (l *Lifetime[L, M]) NetworkGeneration() uint64 { return l.netGen }

// BumpNetworkGeneration increments the network change counter. Caller holds Lock().
func (l *Lifetime[L, M]) BumpNetworkGeneration() uint64 {
	l.netGen++
	return l.netGen
}

// NeedRunningLocked checks that the engine is Running and Active. Caller holds Lock().
func (l *Lifetime[L, M]) NeedRunningLocked() *fault.Error {
	if l.phase != Running {
		return fault.New(fault.InvalidState, "the engine is not running")
	}
	if l.mode == Suspended {
		return fault.New(fault.Suspended, "the host suspended networking")
	}
	return nil
}

// allowQueryInPhaseLocked is Runtime's sole decision for whether read-only
// queries are admitted in the current lifecycle phase (before Close).
func (l *Lifetime[L, M]) allowQueryInPhaseLocked() bool {
	return true
}

// Admit validates ctx and lifecycle admission rules under the publication lock.
// The returned release function must be called when the admitted call returns.
func (l *Lifetime[L, M]) Admit(ctx context.Context, class AdmissionClass) (func(), *fault.Error) {
	if ctx == nil {
		return nil, fault.New(fault.InvalidArgument, "nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return nil, fault.EngineClosed
	}
	switch class {
	case AdmitQuery:
		if !l.allowQueryInPhaseLocked() {
			return nil, fault.New(fault.InvalidState, "the engine is not in a state that allows queries")
		}
	case AdmitHistoryMutate, AdmitConfigMutate:
		if l.phase != Created && l.phase != Running {
			return nil, fault.New(fault.InvalidState, "the engine is not in a state that allows this")
		}
	case AdmitHistoryContent:
		if l.phase == Stopping || l.phase == Starting {
			return nil, fault.New(fault.InvalidState, "the engine is not in a state that allows this")
		}
	case AdmitLeaseRelease, AdmitMutation:
		// Admitted until Close seals admission.
	}
	l.calls.Add(1)
	return l.calls.Done, nil
}

// AdmitWorkers accounts for background workers started while Running.
func (l *Lifetime[L, M]) AdmitWorkers(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.phase != Running {
		return false
	}
	l.Workers.Add(n)
	return true
}

func (l *Lifetime[L, M]) Acquire(ctx context.Context) error {
	select {
	case l.control <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *Lifetime[L, M]) Release() { <-l.control }

func (l *Lifetime[L, M]) BeginStart(ctx context.Context) context.Context {
	if l.phase != Created {
		return nil
	}
	ctx, l.startCancel = context.WithCancel(ctx)
	l.phase = Starting
	l.started = make(chan struct{})
	return ctx
}

// FinishStart completes startup. A concurrent stop owns the transition once it
// has cancelled startup.
func (l *Lifetime[L, M]) FinishStart(success bool) bool {
	l.startCancel()
	l.startCancel = nil
	close(l.started)
	if l.phase != Starting || !success {
		return false
	}
	l.phase = Running
	return true
}

func (l *Lifetime[L, M]) SetMode(mode M) bool {
	if l.mode == mode {
		return false
	}
	l.mode = mode
	return true
}

// Activate publishes one generation for the lifetime of the new run.
func (l *Lifetime[L, M]) Activate(generation uint64, enabled bool) context.Context {
	l.run, l.stopRun = context.WithCancel(context.Background())
	l.generation.Store(generation)
	l.ResetTransfers(enabled)
	return l.run
}

// ErrSyncDisabled survives re-enabling sync before a worker has unwound.
var ErrSyncDisabled = errors.New("sync disabled")

// ResetTransfers invalidates every previously captured transfer context.
func (l *Lifetime[L, M]) ResetTransfers(enabled bool) {
	if l.run == nil {
		return
	}
	if l.stopTransfers != nil {
		l.stopTransfers(ErrSyncDisabled)
	}
	l.transfers, l.stopTransfers = context.WithCancelCause(l.run)
	if !enabled {
		l.stopTransfers(ErrSyncDisabled)
	}
}

// Retire makes the inactive state visible before cancellation can wake work.
// The cancelled context remains available until the next activation.
func (l *Lifetime[L, M]) Retire() context.CancelFunc {
	cancel := l.stopRun
	l.stopRun = nil
	l.generation.Store(0)
	return cancel
}

func (l *Lifetime[L, M]) BeginStop() bool {
	switch l.phase {
	case Created:
		l.FinishStop()
	case Starting, Running:
		l.phase = Stopping
		if l.startCancel != nil {
			l.startCancel()
		}
	default:
		return false
	}
	return true
}

func (l *Lifetime[L, M]) FinishStop() {
	l.phase = Stopped
	close(l.stopped)
}

// BeginClose elects one finalizer. Waiting callers share its result.
func (l *Lifetime[L, M]) BeginClose() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	l.closing = true
	return true
}

func (l *Lifetime[L, M]) DrainCalls() { l.calls.Wait() }
func (l *Lifetime[L, M]) MarkClosed() { l.phase = Closed }

func (l *Lifetime[L, M]) FinishClose(storage, lock error) {
	switch {
	case storage != nil && lock != nil:
		l.failure = "cannot confirm engine storage closure and lock release"
	case storage != nil:
		l.failure = "cannot confirm engine storage closure"
	case lock != nil:
		l.failure = "cannot confirm engine lock release"
	}
	close(l.closed)
}

func (l *Lifetime[L, M]) WaitClosed(ctx context.Context) (string, error) {
	select {
	case <-l.closed:
		return l.failure, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// DrainCommits waits for publishers that passed their last authority check
// before the retired run was cancelled.
func (l *Lifetime[L, M]) DrainCommits() {
	l.Commits.Lock()
	l.Commits.Unlock() //nolint:gocritic,staticcheck // A writer lock is the barrier that drains admitted readers.
}
