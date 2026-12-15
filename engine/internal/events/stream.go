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

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

var (
	errResync = errors.New("event buffer exhausted")
)

// A Change is immutable while queued. Each reader receives its own objects.
type Change struct {
	Revision uint64
	AtMs     int64
	Kind     api.EventKind
	Objects  []api.ObjectRef
}

// Stream owns instance event revisions, subscription capacity, and bounded
// per-reader queues. Publish, Revision and SubscribeWithSnapshot are serialized with the
// state snapshot under Runtime's publication boundary. Readers and cancellations
// never need the publication lock.
type Stream struct {
	maxReaders int
	buffer     int
	revision   uint64
	mu         sync.Mutex
	readers    map[*Reader]struct{}
}

// Configure sets the maximum concurrent subscriptions and per-reader buffer.
func (s *Stream) Configure(maxReaders, buffer int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxReaders = maxReaders
	s.buffer = buffer
}

// Reader is one subscriber's bounded queue.
type Reader struct {
	stream *Stream
	queue  chan Change
	busy   atomic.Bool
	end    error // protected by stream.mu
}

func (s *Stream) Revision() uint64 { return s.revision }

func (s *Stream) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.readers)
}

// SubscribeWithSnapshot captures owned data and registers its reader under
// the caller's publication lock. Sorting and projection can follow unlock.
func SubscribeWithSnapshot[S any](s *Stream, snapshot func() (S, error)) (S, *Reader, error) {
	s.mu.Lock()
	full := s.maxReaders > 0 && len(s.readers) >= s.maxReaders
	s.mu.Unlock()
	if full {
		var zero S
		return zero, nil, fault.New(api.CodeResourceExhausted, "too many subscriptions")
	}
	st, err := snapshot()
	if err != nil {
		return st, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readers == nil {
		s.readers = make(map[*Reader]struct{})
	}
	r := &Reader{stream: s, queue: make(chan Change, s.buffer)}
	s.readers[r] = struct{}{}
	return st, r, nil
}

func (s *Stream) Publish(objects []api.ObjectRef, kinds ...api.EventKind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.readers) == 0 {
		s.revision += uint64(len(kinds))
		return
	}
	owned := slices.Clone(objects)
	for _, kind := range kinds {
		s.revision++
		change := Change{s.revision, time.Now().UnixMilli(), kind, owned}
		for r := range s.readers {
			r.offer(change)
		}
	}
}

// Keep an overflowing reader registered until it is closed or observes
// errResync. It still counts towards the subscription limit.
func (r *Reader) offer(change Change) {
	if r.end != nil {
		return
	}
	select {
	case r.queue <- change:
	default:
		r.finish(errResync)
	}
}

func (r *Reader) finish(reason error) {
	if r.end == nil {
		close(r.queue)
		for range r.queue {
		}
	}
	r.end = reason
}

func (r *Reader) Next(ctx context.Context) (change Change, err error) {
	if ctx == nil {
		return change, fault.New(api.CodeInvalidArgument, "nil context")
	}
	if !r.busy.CompareAndSwap(false, true) {
		return change, fault.New(api.CodeInUse, "another Next is waiting on this subscription")
	}
	defer r.busy.Store(false)
	// Pending events and closure take precedence over an already cancelled wait.
	select {
	case change = <-r.queue:
	default:
		select {
		case change = <-r.queue:
		case <-ctx.Done():
			return change, fault.Context(ctx.Err())
		}
	}
	r.stream.mu.Lock()
	err = r.end
	if errors.Is(err, errResync) {
		r.end = io.EOF
		delete(r.stream.readers, r)
		err = fault.New(api.CodeResyncRequired, "events were lost; subscribe again")
	}
	r.stream.mu.Unlock()
	if err != nil {
		return Change{}, err
	}
	change.Objects = slices.Clone(change.Objects)
	return change, nil
}

func (r *Reader) Close() {
	r.stream.mu.Lock()
	defer r.stream.mu.Unlock()
	r.finish(io.EOF)
	delete(r.stream.readers, r)
}

func (s *Stream) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r := range s.readers {
		r.finish(io.EOF)
	}
	s.readers = nil
}
