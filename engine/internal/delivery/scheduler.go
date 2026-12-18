// Package delivery owns per-destination scheduling and settlement.
package delivery

import (
	"context"
	"errors"
	"slices"
	"sync"
)

var ErrSuperseded = errors.New("peer send superseded by an explicit send")

// Job runs exactly once or reports why it was dropped. A member of a shared
// upload must reach its batch even if cancellation wins before its first byte.
type Job[B any] struct {
	Peer            string
	shortText       bool
	Manual, Catchup bool
	Sequence        uint64
	Submission      context.Context
	Run             func(context.Context)
	Drop            func(error)
	Shared          *B

	lifetime context.Context
	unwatch  func() bool
}

type queue[B any] struct {
	active, pending *Job[B]
	cancel          context.CancelCauseFunc
}

type lane struct {
	peer      string
	shortText bool
}

func (j *Job[B]) lane() lane { return lane{j.Peer, j.shortText} }

// Scheduler holds one active and at most one pending send per peer lane.
// Independent LAN alone reserves a second lane for small text. Its lock
// is independent of session state. Admission never takes the session lock.
type Scheduler[B any] struct {
	mu      sync.Mutex
	peers   map[lane]*queue[B]
	admit   func(int) bool
	workers *sync.WaitGroup
}

func NewScheduler[B any](admit func(int) bool, workers *sync.WaitGroup) *Scheduler[B] {
	return &Scheduler[B]{admit: admit, workers: workers, peers: make(map[lane]*queue[B])}
}

func (j *Job[B]) err() error {
	if j.Submission == nil {
		return nil
	}
	return j.Submission.Err()
}

// StartTogether admits only idle peers. Never hold a peer while waiting for a
// busy member of another group. Reserve one additional worker for the upload.
func (s *Scheduler[B]) StartTogether(ctx context.Context, jobs []*Job[B], batch func(int) *B) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready := slices.DeleteFunc(jobs, func(j *Job[B]) bool { return s.peers[j.lane()] != nil || j.err() != nil })
	n := len(ready)
	if n < 2 || !s.admit(n+1) {
		return
	}
	shared := batch(n)
	for _, j := range ready {
		j.Shared = shared
		s.start(ctx, j)
	}
}

func (s *Scheduler[B]) start(ctx context.Context, j *Job[B]) {
	active, cancel := context.WithCancelCause(ctx)
	q := &queue[B]{active: j, cancel: cancel}
	s.peers[j.lane()] = q
	go s.run(active, q)
}

// Enqueue returns false only when the runtime has sealed worker admission.
// A catch-up never replaces a pending send. An explicit send preempts an
// automatic body, but still waits for it to release the transport.
func (s *Scheduler[B]) Enqueue(ctx context.Context, j *Job[B]) bool {
	s.mu.Lock()
	if err := j.err(); err != nil {
		s.mu.Unlock()
		j.Drop(err)
		return true
	}
	q := s.peers[j.lane()]
	if q == nil {
		admitted := s.admit(1)
		if admitted {
			s.start(ctx, j)
		}
		s.mu.Unlock()
		return admitted
	}
	old := q.pending
	keep := old != nil && old.err() == nil && (j.Catchup || !j.Manual && old.Manual)
	if keep || j.Catchup && q.active.Sequence == j.Sequence {
		s.mu.Unlock()
		j.Drop(ErrSuperseded)
		return true
	}
	j.lifetime = ctx
	q.pending = j
	s.watch(q, j)
	preempt, cancel := j.Manual && !q.active.Manual, q.cancel
	s.mu.Unlock()
	if preempt {
		cancel(ErrSuperseded)
	}
	if old != nil {
		s.detach(old)
		if err := old.err(); err != nil {
			old.Drop(err)
		} else {
			old.Drop(ErrSuperseded)
		}
	}
	return true
}

func (s *Scheduler[B]) run(ctx context.Context, q *queue[B]) {
	defer s.workers.Done()
	for {
		q.active.Run(ctx)
		q.cancel(nil)
		s.mu.Lock()
		next := q.pending
		if next == nil {
			delete(s.peers, q.active.lane())
			s.mu.Unlock()
			return
		}
		s.detach(next)
		ctx, q.cancel = context.WithCancelCause(next.lifetime)
		q.active, q.pending = next, nil
		s.mu.Unlock()
	}
}

// A pending cancellation can outlive the active worker. Account for its
// callback before publishing the pending job and release it exactly once.
func (s *Scheduler[B]) watch(q *queue[B], j *Job[B]) {
	if j.Submission == nil {
		return
	}
	s.workers.Add(1)
	j.unwatch = context.AfterFunc(j.Submission, func() {
		defer s.workers.Done()
		s.mu.Lock()
		waiting := q.pending == j
		if waiting {
			q.pending = nil
		}
		s.mu.Unlock()
		if waiting {
			j.Drop(j.Submission.Err())
		}
	})
}

func (s *Scheduler[B]) detach(j *Job[B]) {
	if j.unwatch != nil && j.unwatch() {
		s.workers.Done()
	}
}
