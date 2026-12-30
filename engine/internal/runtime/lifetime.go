// Package runtime owns call admission, the publication boundary, the current
// run generation, settings revision, and terminal draining.
// The lifetime state machine never performs network I/O.
package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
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
type Lifetime struct {
	mu            sync.Mutex
	phase         api.Lifecycle
	mode          api.RuntimeState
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
	snapshotSlot  chan struct{}
	snapshots     context.Context
	stopSnapshots context.CancelFunc
	failure       string
}

// New constructs a Lifetime that owns its publication mutex and starts at
// settings revision 1, phase Created, mode Active.
func New() *Lifetime {
	snapshots, stopSnapshots := context.WithCancel(context.Background())
	return &Lifetime{
		snapshotSlot:  make(chan struct{}, 1),
		snapshots:     snapshots,
		stopSnapshots: stopSnapshots,
		phase:         api.LifecycleCreated,
		mode:          api.RuntimeActive,
		settingsRev:   1,
		control:       make(chan struct{}, 1),
		stopped:       make(chan struct{}),
		closed:        make(chan struct{}),
	}
}

// Lock acquires Runtime's publication boundary mutex.
func (l *Lifetime) Lock() { l.mu.Lock() }

// Unlock releases Runtime's publication boundary mutex.
func (l *Lifetime) Unlock() { l.mu.Unlock() }

// Mutex exposes the publication mutex only for leaf helpers that serialize
// timers with publication during domain transitions.
func (l *Lifetime) Mutex() *sync.Mutex { return &l.mu }

func (l *Lifetime) Phase() api.Lifecycle   { return l.phase }
func (l *Lifetime) Mode() api.RuntimeState { return l.mode }
func (l *Lifetime) Active() bool {
	return l.phase == api.LifecycleRunning && l.mode == api.RuntimeActive
}
func (l *Lifetime) Stopping() bool {
	return l.phase == api.LifecycleStopping || l.phase == api.LifecycleStopped || l.phase == api.LifecycleClosed
}
func (l *Lifetime) Closing() bool              { return l.closing }
func (l *Lifetime) CanEditPlugins() bool       { return l.phase == api.LifecycleRunning && !l.closing }
func (l *Lifetime) Run() context.Context       { return l.run }
func (l *Lifetime) Transfers() context.Context { return l.transfers }
func (l *Lifetime) NetworkUp() bool            { return l.stopRun != nil }
func (l *Lifetime) Generation() uint64         { return l.generation.Load() }
func (l *Lifetime) Started() <-chan struct{}   { return l.started }
func (l *Lifetime) Stopped() <-chan struct{}   { return l.stopped }

// SettingsRevision returns the current settings revision. Caller holds Lock().
func (l *Lifetime) SettingsRevision() uint64 { return l.settingsRev }

// CheckSettingsRevision validates the caller's expected revision. Caller holds Lock().
func (l *Lifetime) CheckSettingsRevision(expected uint64) *fault.Error {
	if expected != l.settingsRev {
		return fault.New(api.CodeConflict, "the settings changed; read them again")
	}
	return nil
}

// AdvanceSettingsRevision increments and returns the settings revision. Caller holds Lock().
func (l *Lifetime) AdvanceSettingsRevision() uint64 {
	l.settingsRev++
	return l.settingsRev
}

// NetworkGeneration returns the current network change counter. Caller holds Lock().
func (l *Lifetime) NetworkGeneration() uint64 { return l.netGen }

// BumpNetworkGeneration increments the network change counter. Caller holds Lock().
func (l *Lifetime) BumpNetworkGeneration() uint64 {
	l.netGen++
	return l.netGen
}

// NeedRunningLocked checks that the engine is Running and Active. Caller holds Lock().
func (l *Lifetime) NeedRunningLocked() *fault.Error {
	if l.phase != api.LifecycleRunning {
		return fault.New(api.CodeInvalidState, "the engine is not running")
	}
	if l.mode == api.RuntimeSuspended {
		return fault.New(api.CodeSuspended, "the host suspended networking")
	}
	return nil
}

// allowQueryInPhaseLocked is Runtime's sole decision for whether read-only
// queries are admitted in the current lifecycle phase (before Close).
func (l *Lifetime) allowQueryInPhaseLocked() bool {
	return true
}

// Admit validates ctx and lifecycle admission rules under the publication lock.
// The returned release function must be called when the admitted call returns.
func (l *Lifetime) Admit(ctx context.Context, class AdmissionClass) (func(), *fault.Error) {
	if ctx == nil {
		return nil, fault.New(api.CodeInvalidArgument, "nil context")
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
			return nil, fault.New(api.CodeInvalidState, "the engine is not in a state that allows queries")
		}
	case AdmitHistoryMutate, AdmitConfigMutate:
		if l.phase != api.LifecycleCreated && l.phase != api.LifecycleRunning {
			return nil, fault.New(api.CodeInvalidState, "the engine is not in a state that allows this")
		}
	case AdmitHistoryContent:
		if l.phase == api.LifecycleStopping || l.phase == api.LifecycleStarting {
			return nil, fault.New(api.CodeInvalidState, "the engine is not in a state that allows this")
		}
	case AdmitLeaseRelease, AdmitMutation:
		// Admitted until Close seals admission.
	}
	l.calls.Add(1)
	return l.calls.Done, nil
}

// AdmitWorkers accounts for background workers started while Running.
func (l *Lifetime) AdmitWorkers(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.phase != api.LifecycleRunning {
		return false
	}
	l.Workers.Add(n)
	return true
}

func (l *Lifetime) Acquire(ctx context.Context) error {
	select {
	case l.control <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *Lifetime) Release() { <-l.control }

func (l *Lifetime) BeginStart(ctx context.Context) context.Context {
	if l.phase != api.LifecycleCreated {
		return nil
	}
	ctx, l.startCancel = context.WithCancel(ctx)
	l.phase = api.LifecycleStarting
	l.started = make(chan struct{})
	return ctx
}

// FinishStart completes startup. A concurrent stop owns the transition once it
// has cancelled startup.
func (l *Lifetime) FinishStart(success bool) bool {
	l.startCancel()
	l.startCancel = nil
	close(l.started)
	if l.phase != api.LifecycleStarting || !success {
		return false
	}
	l.phase = api.LifecycleRunning
	return true
}

// CheckMutationLocked guards local state changes that must serialize with Stop.
// The caller holds the publication lock through the change.
func (l *Lifetime) CheckMutationLocked() *fault.Error {
	if l.closing {
		return fault.EngineClosed
	}
	if l.Stopping() {
		return fault.New(api.CodeInvalidState, "the engine is stopping or stopped")
	}
	return nil
}

func (l *Lifetime) SetMode(mode api.RuntimeState) bool {
	if l.mode == mode {
		return false
	}
	l.mode = mode
	return true
}

// Activate publishes one generation for the lifetime of the new run.
func (l *Lifetime) Activate(generation uint64, enabled bool) context.Context {
	l.run, l.stopRun = context.WithCancel(context.Background())
	l.generation.Store(generation)
	l.ResetTransfers(enabled)
	return l.run
}

// ErrSyncDisabled survives re-enabling sync before a worker has unwound.
var ErrSyncDisabled = errors.New("sync disabled")

// ResetTransfers invalidates every previously captured transfer context.
func (l *Lifetime) ResetTransfers(enabled bool) {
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
func (l *Lifetime) Retire() context.CancelFunc {
	cancel := l.stopRun
	l.stopRun = nil
	l.generation.Store(0)
	return cancel
}

func (l *Lifetime) BeginStop() bool {
	switch l.phase {
	case api.LifecycleCreated:
		l.FinishStop()
	case api.LifecycleStarting, api.LifecycleRunning:
		l.phase = api.LifecycleStopping
		if l.startCancel != nil {
			l.startCancel()
		}
	default:
		return false
	}
	return true
}

func (l *Lifetime) FinishStop() {
	l.phase = api.LifecycleStopped
	close(l.stopped)
}

// BeginClose elects one finalizer. Waiting callers share its result.
func (l *Lifetime) BeginClose() bool {
	// A snapshot can be executing SQL while holding the publication mutex.
	// Interrupt it before trying to acquire that same mutex.
	l.stopSnapshots()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return false
	}
	l.closing = true
	return true
}

// AdmitSnapshot makes a second snapshot cancellable while the first owns
// the publication lock for SQL. Never wait for the slot with that lock held.
func (l *Lifetime) AdmitSnapshot(ctx context.Context) (context.Context, func(), *fault.Error) {
	if ctx == nil {
		return nil, nil, fault.New(api.CodeInvalidArgument, "nil context")
	}
	if l.snapshots.Err() != nil {
		return nil, nil, fault.EngineClosed
	}
	select {
	case <-ctx.Done():
		return nil, nil, fault.Context(ctx.Err())
	case <-l.snapshots.Done():
		return nil, nil, fault.EngineClosed
	case l.snapshotSlot <- struct{}{}:
	}
	release, err := l.Admit(ctx, AdmitQuery)
	if err != nil {
		<-l.snapshotSlot
		return nil, nil, err
	}
	snapshot := l.snapshots
	var cancel context.CancelFunc
	if ctx.Done() != nil {
		snapshot, cancel = DeriveContext(ctx, l.snapshots)
	}
	return snapshot, func() {
		if cancel != nil {
			cancel()
		}
		release()
		<-l.snapshotSlot
	}, nil
}

func (l *Lifetime) DrainCalls() { l.calls.Wait() }
func (l *Lifetime) MarkClosed() { l.phase = api.LifecycleClosed }

func (l *Lifetime) FinishClose(storage, lock error) {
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

func (l *Lifetime) WaitClosed(ctx context.Context) (string, error) {
	select {
	case <-l.closed:
		return l.failure, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// DrainCommits waits for publishers that passed their last authority check
// before the retired run was cancelled.
func (l *Lifetime) DrainCommits() {
	l.Commits.Lock()
	l.Commits.Unlock() //nolint:gocritic,staticcheck // A writer lock is the barrier that drains admitted readers.
}
