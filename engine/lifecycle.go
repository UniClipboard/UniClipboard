package engine

import (
	"context"
	"sync"
	"sync/atomic"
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

func (l *lifecycleState) beginClose() bool {
	if l.closing {
		return false
	}
	l.closing = true
	return true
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
