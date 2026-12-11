package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// lifecycleState owns call admission, the current run and send lifetimes, and
// completion of teardown. Engine.mu orders state changes and their events.
// ctl serializes startup and runtime transitions that must release Engine.mu.
type lifecycleState struct {
	use  sync.WaitGroup
	opWG sync.WaitGroup
	ctl  chan struct{}

	life    Lifecycle
	runtime RuntimeState
	closing bool
	stopReq bool
	netGen  uint64
	netUp   bool

	startCancel context.CancelFunc
	startDone   chan struct{}
	runCtx      context.Context
	runCancel   context.CancelFunc
	runDone     chan struct{}
	sendCtx     context.Context
	sendCancel  context.CancelFunc

	// The peer authority reads this without taking Engine.mu while holding
	// its own lock. Zero means inactive or v1 fallback.
	runtimeGeneration atomic.Uint64

	stopped      chan struct{}
	closedCh     chan struct{} // publishes closeFailure when finalization finishes
	closeFailure string
}

func newLifecycleState() lifecycleState {
	return lifecycleState{
		ctl: make(chan struct{}, 1), life: LifecycleCreated, runtime: RuntimeActive,
		stopped: make(chan struct{}), closedCh: make(chan struct{}),
	}
}

func (l *lifecycleState) admit() (func(), *Error) {
	if l.closing {
		return nil, errClosed
	}
	l.use.Add(1)
	return l.use.Done, nil
}

func (l *lifecycleState) beginStart(ctx context.Context) (context.Context, *Error) {
	if l.life != LifecycleCreated {
		return nil, newErr(CodeInvalidState, "the engine was already started")
	}
	start, cancel := context.WithCancel(ctx)
	l.life, l.startCancel, l.startDone = LifecycleStarting, cancel, make(chan struct{})
	return start, nil
}

func (l *lifecycleState) finishStart() *Error {
	if l.stopReq {
		return newErr(CodeCancelled, "the engine was stopped while starting")
	}
	l.life = LifecycleRunning
	return nil
}

func (l *lifecycleState) requestStop() Lifecycle {
	switch l.life {
	case LifecycleCreated:
		l.markStopped()
	case LifecycleStarting, LifecycleRunning:
		l.life = LifecycleStopping
	default:
		return ""
	}
	l.stopReq = true
	return l.life
}

func (l *lifecycleState) markStopped() {
	l.life = LifecycleStopped
}

func (l *lifecycleState) markClosed() {
	l.life = LifecycleClosed
}

func (l *lifecycleState) setRuntime(state RuntimeState) bool {
	if l.runtime == state {
		return false
	}
	l.runtime = state
	return true
}

func (l *lifecycleState) networkChanged() {
	l.netGen++
}

func (l *lifecycleState) beginClose() bool {
	if l.closing {
		return false
	}
	l.closing = true
	return true
}

func (l *lifecycleState) completeClose(failure string) {
	l.closeFailure = failure
	close(l.closedCh)
}

func (l *lifecycleState) waitClose(ctx context.Context) error {
	select {
	case <-l.closedCh:
		if l.closeFailure != "" {
			return newErr(CodeUnavailable, l.closeFailure)
		}
		return nil
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
}

func (l *lifecycleState) startRun(generation uint64, syncEnabled bool) (context.Context, chan struct{}) {
	l.runCtx, l.runCancel = context.WithCancel(context.Background())
	l.runDone = make(chan struct{})
	l.resetSendContext(syncEnabled)
	l.runtimeGeneration.Store(generation)
	l.netUp = true
	return l.runCtx, l.runDone
}

func (l *lifecycleState) stopRun() (context.CancelFunc, <-chan struct{}) {
	cancel := l.runCancel
	l.runCancel = nil
	l.runtimeGeneration.Store(0)
	l.netUp = false
	return cancel, l.runDone
}

func (l *lifecycleState) resetSendContext(syncEnabled bool) {
	if l.sendCancel != nil {
		l.sendCancel()
	}
	if l.runCtx == nil {
		return
	}
	l.sendCtx, l.sendCancel = context.WithCancel(l.runCtx)
	if !syncEnabled {
		l.sendCancel()
	}
}

// Start brings the engine up. Success means the local services are running,
// not that any other device is reachable.
func (e *Engine) Start(ctx context.Context) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if e.migrationMode {
		return newErr(CodeInvalidState, "an offline migration session cannot start")
	}
	select {
	case e.lifecycle.ctl <- struct{}{}:
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}

	e.mu.Lock()
	sctx, failure := e.lifecycle.beginStart(ctx)
	if failure != nil {
		e.mu.Unlock()
		<-e.lifecycle.ctl
		return failure
	}
	startDone, scancel := e.lifecycle.startDone, e.lifecycle.startCancel
	e.commitLocked(EventLifecycle)
	active := e.lifecycle.runtime == RuntimeActive
	e.mu.Unlock()
	defer scancel()

	var err error
	if active {
		err = e.startRun(sctx)
	}
	if err == nil {
		e.mu.Lock()
		if failure := e.lifecycle.finishStart(); failure != nil {
			err = failure
		} else {
			e.commitLocked(EventLifecycle)
			e.hist.armSweep(e.sweepTick)
		}
		e.mu.Unlock()
	}
	close(startDone) // teardown may now proceed
	<-e.lifecycle.ctl
	if err != nil {
		e.beginStop()
		e.logf(slog.LevelWarn, "start failed", "code", string(asError(err).Code))
		// Recovery continues in the background when ctx ran out or the start was
		// cancelled by Stop; otherwise wait (bounded) so the caller sees stopped.
		if asError(err).Code != CodeCancelled && asError(err).Code != CodeTimeout {
			waitCtx, c := context.WithTimeout(ctx, 10*time.Second)
			defer c()
			select {
			case <-e.lifecycle.stopped:
			case <-waitCtx.Done():
			}
		}
		return asError(err)
	}
	e.reconcileLAN(false)
	e.notifyObservers(plugin.EventAppStarted, "")
	e.logf(slog.LevelInfo, "engine started")
	return nil
}

// startRun opens the run context and lets the backends bring the network up.
func (e *Engine) startRun(ctx context.Context) error {
	e.mu.Lock()
	prev := e.lifecycle.runDone
	e.mu.Unlock()
	if prev != nil {
		select {
		case <-prev:
		case <-ctx.Done():
			return ctxErr(ctx.Err())
		}
	}
	e.mu.Lock()
	if e.lifecycle.stopReq || e.lifecycle.runtime != RuntimeActive {
		e.mu.Unlock()
		return newErr(CodeInvalidState, "the engine cannot run now")
	}
	var generation uint64
	var generationErr error
	if slices.ContainsFunc(e.pluginRegistry.peerBackends, func(b *peerProcBackend) bool { return b.supportsRuntimeGeneration }) {
		generation, generationErr = advancePeerRuntimeGeneration(ctx, e.st)
	}
	runCtx, done := e.lifecycle.startRun(generation, e.settings.value.Sync.Enabled)
	e.mu.Unlock()
	if generationErr != nil {
		e.logf(slog.LevelWarn, "peer runtime generation unavailable")
	}
	e.enrich.start(runCtx)
	close(done) // the backends own their goroutines; the run context only bounds engine work
	e.reconcileLAN(false)
	e.syncPeerStates()
	e.relay.reconcile()
	return nil
}

// advancePeerRuntimeGeneration runs under the exclusive data-directory lock
// and Engine.mu. A generation is used only after the new value is stored.
func advancePeerRuntimeGeneration(ctx context.Context, st *store.Store) (uint64, error) {
	const key = "identity.runtime_generation"
	raw, err := st.Meta(key)
	if err != nil {
		return 0, err
	}
	generation := uint64(1)
	if raw != nil {
		if len(raw) != 8 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation = binary.BigEndian.Uint64(raw)
		if generation == 0 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation++
		if generation == 0 {
			return 0, errors.New("runtime generation exhausted")
		}
	}
	if err := st.SetMetaDurable(ctx, key, binary.BigEndian.AppendUint64(nil, generation)); err != nil {
		return 0, err
	}
	return generation, nil
}

// stopRun stops the session layer and waits for it.
func (e *Engine) stopRun(ctx context.Context) error {
	e.mu.Lock()
	cancel, done := e.lifecycle.stopRun()
	e.clipboard.clearEchoReceipts()
	for _, b := range e.pluginRegistry.peerBackends {
		if b.lan != nil {
			b.lan.stop(false)
		}
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		e.drainCommits()
	}
	if e.relay != nil {
		e.relay.stop()
	}
	if e.enrich != nil {
		e.enrich.stop()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctxErr(ctx.Err())
		}
	}
	return nil
}

// drainCommits waits for publications that passed their final checks.
func (e *Engine) drainCommits() {
	e.commitGate.Lock()
	e.commitGate.Unlock() //nolint:gocritic,staticcheck // acquiring the write lock is the publication barrier
}

// beginStop commits to stopping. Teardown then runs to completion whatever the
// callers do.
func (e *Engine) beginStop() {
	defer e.emitCancelledApply(context.Background())
	e.mu.Lock()
	defer e.mu.Unlock()
	switch e.lifecycle.requestStop() {
	case LifecycleStopped:
		e.commitLocked(EventLifecycle)
		close(e.lifecycle.stopped)
	case LifecycleStopping:
		e.killTicketLocked()
		e.commitLocked(EventLifecycle)
		go e.teardown()
	}
}

func (e *Engine) teardown() {
	e.mu.Lock()
	if e.lifecycle.startCancel != nil {
		e.lifecycle.startCancel()
	}
	startDone := e.lifecycle.startDone
	e.mu.Unlock()
	if startDone != nil {
		<-startDone // Start may be inside the transport
	}
	e.lifecycle.ctl <- struct{}{}
	_ = e.stopRun(context.Background())
	<-e.lifecycle.ctl
	e.lifecycle.opWG.Wait()
	e.mu.Lock()
	e.pairing.stopTimer()
	e.receives.stopExpiry()
	e.hist.stopSweep()
	e.mu.Unlock()
	e.syncPeerStates() // backends drop their sessions; the plugins close with the engine
	e.mu.Lock()
	e.lifecycle.markStopped()
	e.commitLocked(EventLifecycle)
	close(e.lifecycle.stopped)
	e.mu.Unlock()
	e.logf(slog.LevelInfo, "engine stopped")
}

// Stop shuts the network down and waits until nothing is running. Once Stop
// has begun it always runs to completion; if ctx ends first the engine stays
// in stopping and a later call can wait again. The database stays open, so
// queries still work. Stop is idempotent.
func (e *Engine) Stop(ctx context.Context) error {
	if ctx == nil {
		return newErr(CodeInvalidArgument, "nil context")
	}
	e.beginStop()
	select {
	case <-e.lifecycle.stopped:
		return nil
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
}

// Close stops the engine and releases the database, the data directory lock
// and every subscription. Calls made after Close has begun fail with closed.
// Close is idempotent; if ctx ends first, call it again to keep waiting.
// Every completed wait reports the same storage and lock release result.
func (e *Engine) Close(ctx context.Context) error {
	if ctx == nil {
		return newErr(CodeInvalidArgument, "nil context")
	}
	e.mu.Lock()
	first := e.lifecycle.beginClose()
	e.mu.Unlock()
	if first {
		e.beginStop()
		go e.finalize()
	}
	return e.lifecycle.waitClose(ctx)
}

func (e *Engine) finalize() {
	<-e.lifecycle.stopped
	e.notifyObservers(plugin.EventAppShutdown, "") // delivered while observers are drained below
	e.lifecycle.use.Wait()                         // calls may still need the plugin activation lock to finish
	e.pluginRegistry.activation.Lock()
	defer e.pluginRegistry.activation.Unlock()
	e.mu.Lock()
	subs := e.events.detachAll()
	e.lifecycle.markClosed()
	e.receives.clear() // their content goes with dropContent
	e.hist.stopSweep()
	e.mu.Unlock()
	for _, s := range subs {
		s.finish()
	}
	if e.perf != nil {
		e.perf.stop(e)
	}
	e.pluginRegistry.close(context.Background())
	e.dropContent()
	if e.cache != nil {
		_ = e.cache.root.Close()
	}
	_ = os.RemoveAll(e.recvDir())
	storageErr := errors.Join(e.audit.Close(), e.st.Close())
	lockErr := errors.Join(e.pluginRegistry.releaseDirectories(), e.lock.release())
	var failure string
	switch {
	case storageErr != nil && lockErr != nil:
		failure = "cannot confirm engine storage closure and lock release"
	case storageErr != nil:
		failure = "cannot confirm engine storage closure"
	case lockErr != nil:
		failure = "cannot confirm engine lock release"
	default:
		e.logf(slog.LevelInfo, "engine closed")
	}
	e.lifecycle.completeClose(failure)
}

// SetRuntimeState tells the engine whether the host lets it use the network.
// Suspended closes all sessions and fails transfers in flight; active listens
// and reconnects again. It does not grant OS permissions and is unrelated to
// the sync.enabled setting, which keeps connections up.
func (e *Engine) SetRuntimeState(ctx context.Context, state RuntimeState) error {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	if state != RuntimeActive && state != RuntimeSuspended {
		return newErr(CodeInvalidArgument, "unknown runtime state")
	}
	select {
	case e.lifecycle.ctl <- struct{}{}:
		defer func() { <-e.lifecycle.ctl }()
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	}
	e.mu.Lock()
	if !e.lifecycle.setRuntime(state) {
		e.mu.Unlock()
		return nil
	}
	if state == RuntimeSuspended {
		e.killTicketLocked()
		e.clipboard.resetObservation() // content copied while suspended is not sent on resume
		e.deferCatchupApplicationsLocked()
	}
	e.commitLocked(EventRuntime, EventCapabilities)
	running := e.lifecycle.life == LifecycleRunning
	e.mu.Unlock()
	if !running {
		e.syncPeerStates() // Start applies the rest
		return nil
	}
	if state == RuntimeSuspended {
		err := asErrorOrNil(e.stopRun(ctx))
		e.syncPeerStates() // suspended backends must drop their sessions before this returns
		return err
	}
	err := asErrorOrNil(e.startRun(ctx))
	e.syncPeerStates()
	return err
}

func asErrorOrNil(err error) error {
	if err == nil {
		return nil
	}
	return asError(err)
}
