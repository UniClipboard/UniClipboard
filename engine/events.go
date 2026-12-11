package engine

import (
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// eventPublication owns the revision and subscriber registry under Engine.mu.
// Snapshot creation and subscription registration share that lock with publish.
type eventPublication struct {
	revision    uint64
	subscribers map[*Subscription]struct{}
}

// commitLocked records an observable change. e.mu must be held.
func (e *Engine) commitLocked(kinds ...EventKind) {
	e.commitObjsLocked(nil, kinds...)
}

func (e *Engine) commitObjsLocked(objs []ObjectRef, kinds ...EventKind) {
	e.events.publish(e.instance, objs, kinds)
}

// publish advances the revision and emits one event per kind without waiting.
func (p *eventPublication) publish(instance InstanceID, objs []ObjectRef, kinds []EventKind) {
	for _, k := range kinds {
		p.revision++
		ev := Event{InstanceID: instance, Revision: p.revision, AtMs: time.Now().UnixMilli(), Kind: k,
			Objects: append([]ObjectRef(nil), objs...)}
		for s := range p.subscribers {
			s.deliver(ev)
		}
	}
}

func (p *eventPublication) register(s *Subscription) {
	if p.subscribers == nil {
		p.subscribers = make(map[*Subscription]struct{})
	}
	p.subscribers[s] = struct{}{}
}

func (p *eventPublication) unregister(s *Subscription) {
	delete(p.subscribers, s)
}

func (p *eventPublication) detachAll() []*Subscription {
	subs := make([]*Subscription, 0, len(p.subscribers))
	for s := range p.subscribers {
		subs = append(subs, s)
	}
	p.subscribers = nil
	return subs
}

func (e *Engine) submissionChangedLocked(id RequestID) {
	if validExternalSubmissionID(id) {
		e.commitObjsLocked([]ObjectRef{{Type: "submission", ID: string(id)}}, EventSubmissions)
	}
}

func (e *Engine) commit(kinds ...EventKind) {
	e.mu.Lock()
	e.commitLocked(kinds...)
	e.mu.Unlock()
}

// Subscription delivers events after an initial snapshot. Close it when done.
type Subscription struct {
	unsubscribe func(*Subscription)
	snapshot    State

	mu     sync.Mutex
	ch     chan Event
	closed bool
	resync bool
	notify chan struct{}
	busy   atomic.Bool
}

// SubscribeEvents registers for events and returns, atomically with that, the
// state they continue from: Next only returns changes after Snapshot, so
// nothing falls between a query and a subscription. ctx only bounds this call.
func (e *Engine) SubscribeEvents(ctx context.Context) (*Subscription, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.events.subscribers) >= e.res.MaxSubscriptions {
		return nil, newErr(CodeResourceExhausted, "too many subscriptions")
	}
	st, err := e.stateLocked()
	if err != nil {
		return nil, err
	}
	s := &Subscription{unsubscribe: e.unsubscribe, snapshot: st, ch: make(chan Event, e.res.EventBuffer), notify: make(chan struct{}, 1)}
	e.events.register(s)
	return s, nil
}

// Snapshot is the state this subscription continues from.
func (s *Subscription) Snapshot() State { return s.snapshot.clone() }

func (s *Subscription) wake() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// deliver queues ev, or, if the consumer fell too far behind, drops its backlog
// and marks it for resynchronization. It never blocks.
func (s *Subscription) deliver(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.resync {
		return
	}
	select {
	case s.ch <- ev:
	default:
		for len(s.ch) > 0 {
			<-s.ch
		}
		s.resync = true
	}
	s.wake()
}

// Next returns the next event. When the consumer fell behind it returns one
// resync_required error and the subscription ends: subscribe again and use the
// new Snapshot. After Close it returns io.EOF. One Next at a time.
func (s *Subscription) Next(ctx context.Context) (Event, error) {
	if ctx == nil {
		return Event{}, newErr(CodeInvalidArgument, "nil context")
	}
	if !s.busy.CompareAndSwap(false, true) {
		return Event{}, newErr(CodeInUse, "another Next is waiting on this subscription")
	}
	defer s.busy.Store(false)
	for {
		s.mu.Lock()
		switch {
		case s.closed:
			s.mu.Unlock()
			return Event{}, io.EOF
		case s.resync:
			s.resync, s.closed = false, true
			s.mu.Unlock()
			s.unsubscribe(s)
			return Event{}, newErr(CodeResyncRequired, "events were lost; subscribe again")
		}
		select {
		case ev := <-s.ch:
			s.mu.Unlock()
			ev.Objects = slices.Clone(ev.Objects)
			return ev, nil
		default:
		}
		s.mu.Unlock()
		select {
		case <-s.notify:
		case <-ctx.Done():
			return Event{}, ctxErr(ctx.Err())
		}
	}
}

// Close ends the subscription and wakes a waiting Next. It is idempotent.
func (s *Subscription) Close() error {
	s.finish()
	s.unsubscribe(s)
	return nil
}

func (s *Subscription) finish() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.wake()
}

func (e *Engine) unsubscribe(s *Subscription) {
	e.mu.Lock()
	e.events.unregister(s)
	e.mu.Unlock()
}
