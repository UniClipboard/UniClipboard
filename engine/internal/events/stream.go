// Package events owns the ordered, bounded stream following a state snapshot.
package events

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

var (
	ErrBusy                 = errors.New("concurrent subscription read")
	ErrResync               = errors.New("event buffer exhausted")
	ErrTooManySubscriptions = errors.New("too many subscriptions")
)

// A Change is immutable while queued. Each reader receives its own objects.
type Change[K, O any] struct {
	Revision uint64
	AtMs     int64
	Kind     K
	Objects  []O
}

// Stream owns instance event revisions, subscription capacity, and bounded
// per-reader queues. Publish, Revision and Subscribe are serialized with the
// state snapshot under Runtime's publication boundary. Readers and cancellations
// never need the publication lock.
type Stream[K, O any] struct {
	maxReaders int
	buffer     int
	revision   uint64
	mu         sync.Mutex
	readers    map[*Reader[K, O]]struct{}
}

// Configure sets the maximum concurrent subscriptions and per-reader buffer.
func (s *Stream[K, O]) Configure(maxReaders, buffer int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxReaders = maxReaders
	s.buffer = buffer
}

// Reader is one subscriber's bounded queue.
type Reader[K, O any] struct {
	stream *Stream[K, O]
	queue  chan Change[K, O]
	busy   atomic.Bool
	end    error // protected by stream.mu
}

func (s *Stream[K, O]) Revision() uint64 { return s.revision }

func (s *Stream[K, O]) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.readers)
}

// Subscribe registers a new reader with the given buffer capacity.
func (s *Stream[K, O]) Subscribe(buffer int) *Reader[K, O] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readers == nil {
		s.readers = make(map[*Reader[K, O]]struct{})
	}
	r := &Reader[K, O]{stream: s, queue: make(chan Change[K, O], buffer)}
	s.readers[r] = struct{}{}
	return r
}

// Subscription delivers events after an initial snapshot captured atomically
// with registration under Runtime's publication boundary.
type Subscription[S, K, O any] struct {
	snapshot S
	clone    func(S) S
	reader   *Reader[K, O]
}

// SubscribeWithSnapshot enforces the subscription cap, captures the caller's
// consistent state snapshot under the publication lock already held by the
// caller, and registers the reader atomically at that snapshot revision.
func SubscribeWithSnapshot[S, K, O any](s *Stream[K, O], snapshot func() (S, error), clone func(S) S) (*Subscription[S, K, O], error) {
	s.mu.Lock()
	full := s.maxReaders > 0 && len(s.readers) >= s.maxReaders
	buf := s.buffer
	s.mu.Unlock()
	if full {
		return nil, fault.New(fault.ResourceExhausted, "too many subscriptions")
	}
	st, err := snapshot()
	if err != nil {
		return nil, err
	}
	return &Subscription[S, K, O]{snapshot: st, clone: clone, reader: s.Subscribe(buf)}, nil
}

// Snapshot returns a copy of the state this subscription continues from.
func (s *Subscription[S, K, O]) Snapshot() S {
	if s.clone != nil {
		return s.clone(s.snapshot)
	}
	return s.snapshot
}

// Next returns the next event change. On overflow it returns one ResyncRequired
// fault and terminates; after Close it returns io.EOF.
func (s *Subscription[S, K, O]) Next(ctx context.Context) (Change[K, O], error) {
	if ctx == nil {
		return Change[K, O]{}, fault.New(fault.InvalidArgument, "nil context")
	}
	change, err := s.reader.Next(ctx)
	switch {
	case err == nil:
		return change, nil
	case errors.Is(err, io.EOF):
		return Change[K, O]{}, io.EOF
	case errors.Is(err, ErrBusy):
		return Change[K, O]{}, fault.New(fault.InUse, "another Next is waiting on this subscription")
	case errors.Is(err, ErrResync):
		return Change[K, O]{}, fault.New(fault.ResyncRequired, "events were lost; subscribe again")
	default:
		return Change[K, O]{}, fault.Context(err)
	}
}

// Close ends the subscription and wakes any waiting Next. It is idempotent.
func (s *Subscription[S, K, O]) Close() error {
	s.reader.Close()
	return nil
}

func (s *Stream[K, O]) Publish(objects []O, kinds ...K) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.readers) == 0 {
		s.revision += uint64(len(kinds))
		return
	}
	owned := slices.Clone(objects)
	for _, kind := range kinds {
		s.revision++
		change := Change[K, O]{s.revision, time.Now().UnixMilli(), kind, owned}
		for r := range s.readers {
			r.offer(change)
		}
	}
}

// Keep an overflowing reader registered until it is closed or observes
// ErrResync. It still counts towards the subscription limit.
func (r *Reader[K, O]) offer(change Change[K, O]) {
	if r.end != nil {
		return
	}
	select {
	case r.queue <- change:
	default:
		r.finish(ErrResync)
	}
}

func (r *Reader[K, O]) finish(reason error) {
	if r.end == nil {
		close(r.queue)
		for range r.queue {
		}
	}
	r.end = reason
}

func (r *Reader[K, O]) Next(ctx context.Context) (change Change[K, O], err error) {
	if !r.busy.CompareAndSwap(false, true) {
		return change, ErrBusy
	}
	defer r.busy.Store(false)
	// Pending events and closure take precedence over an already cancelled wait.
	select {
	case change = <-r.queue:
	default:
		select {
		case change = <-r.queue:
		case <-ctx.Done():
			return change, ctx.Err()
		}
	}
	r.stream.mu.Lock()
	err = r.end
	if errors.Is(err, ErrResync) {
		r.end = io.EOF
		delete(r.stream.readers, r)
	}
	r.stream.mu.Unlock()
	if err != nil {
		return Change[K, O]{}, err
	}
	change.Objects = slices.Clone(change.Objects)
	return change, nil
}

func (r *Reader[K, O]) Close() {
	r.stream.mu.Lock()
	defer r.stream.mu.Unlock()
	r.finish(io.EOF)
	delete(r.stream.readers, r)
}

func (s *Stream[K, O]) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r := range s.readers {
		r.finish(io.EOF)
	}
	s.readers = nil
}
