package delivery

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/relayclient"
)

func TestSharedPublicationFailureClassifiesRecipient(t *testing.T) {
	pending := &relayclient.Error{Status: http.StatusServiceUnavailable, Code: "unavailable"}
	for _, tc := range []struct {
		reason string
		err    error
		want   api.Code
	}{
		{reason: "forbidden", want: api.CodePermissionDenied},
		{reason: "payload_too_large", want: api.CodeLimitExceeded},
		{reason: "mailbox_full", err: pending, want: api.CodeResourceExhausted},
		{reason: "already_exists", want: api.CodeConflict},
		{reason: "expired", want: api.CodeResourceExpired},
		{reason: "excluded", want: api.CodeCancelled},
		{want: api.CodeUnavailable},
		{err: pending, want: api.CodeUnavailable},
	} {
		if got := fault.As(sharedPublicationFailure(tc.reason, tc.err)).Code; got != tc.want {
			t.Errorf("reject reason %q with publication error %v = %s, want %s", tc.reason, tc.err, got, tc.want)
		}
	}
}

// Holding the session lock models the side of the original lock cycle that
// was held by peer authentication. Enqueue and worker cleanup must not need it.
func TestPeerSendQueueDoesNotTakeSessionLock(t *testing.T) {
	rt := lifecycle.New()
	rt.BeginStart(t.Context())
	rt.FinishStart(true)
	b := &PeerBackend{scheduler: NewScheduler[relaySharedBatch](rt.AdmitWorkers, &rt.Workers)}
	done := make(chan bool, 1)
	ran := make(chan struct{})
	b.Mu.Lock()
	go func() {
		if !b.scheduler.Enqueue(t.Context(), &Job[relaySharedBatch]{Peer: "peer", Run: func(context.Context) { close(ran) }}) {
			done <- false
			return
		}
		rt.Workers.Wait()
		done <- true
	}()

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	var admitted, completed bool
	select {
	case admitted = <-done:
		completed = true
	case <-timer.C:
	}
	b.Mu.Unlock()
	if !completed {
		t.Fatal("peer send queue did not drain while the session lock was held")
	}
	if !admitted {
		t.Fatal("running engine rejected the peer send")
	}
	select {
	case <-ran:
	default:
		t.Fatal("peer send was not run")
	}

	rt.Lock()
	rt.BeginStop()
	rt.Unlock()
	if b.scheduler.Enqueue(t.Context(), &Job[relaySharedBatch]{Peer: "peer", Run: func(context.Context) {
		t.Error("stopping engine ran a new peer send")
	}}) {
		rt.Workers.Wait()
		t.Fatal("stopping engine admitted a new peer send")
	}
}

type hookErrContext struct {
	context.Context
	onFirstErr func()
	once       sync.Once
}

func (c *hookErrContext) Err() error {
	err := c.Context.Err()
	c.once.Do(c.onFirstErr)
	return err
}

func TestSchedulerEnqueueCancelledWhileWaitingForLockDoesNotReplacePending(t *testing.T) {
	var workers sync.WaitGroup
	s := NewScheduler[struct{}](func(n int) bool {
		workers.Add(n)
		return true
	}, &workers)

	activeStarted := make(chan struct{})
	releaseActive := make(chan struct{})
	activePreempted := make(chan error, 1)
	if !s.Enqueue(t.Context(), &Job[struct{}]{
		Peer: "peer-a",
		Run: func(ctx context.Context) {
			close(activeStarted)
			select {
			case <-releaseActive:
			case <-ctx.Done():
				activePreempted <- context.Cause(ctx)
			}
		},
	}) {
		t.Fatal("active job was not admitted")
	}
	<-activeStarted

	pendingRan := make(chan struct{})
	pendingDropped := make(chan error, 1)
	if !s.Enqueue(t.Context(), &Job[struct{}]{
		Peer: "peer-a",
		Run:  func(context.Context) { close(pendingRan) },
		Drop: func(err error) { pendingDropped <- err },
	}) {
		t.Fatal("pending job was not admitted")
	}

	subCtx, cancelSub := context.WithCancel(t.Context())
	var checkedUnderLock bool
	hookCtx := &hookErrContext{
		Context: subCtx,
		onFirstErr: func() {
			if s.mu.TryLock() {
				s.mu.Unlock()
				return
			}
			checkedUnderLock = true
		},
	}
	cancelledDropped := make(chan error, 1)
	cancelledRan := make(chan struct{}, 1)

	// Hold s.mu so Enqueue must wait on the queue lock while the submission is cancelled.
	s.mu.Lock()
	enqueued := make(chan bool, 1)
	go func() {
		enqueued <- s.Enqueue(t.Context(), &Job[struct{}]{
			Peer:       "peer-a",
			Manual:     true,
			Submission: hookCtx,
			Run:        func(context.Context) { cancelledRan <- struct{}{} },
			Drop:       func(err error) { cancelledDropped <- err },
		})
	}()
	cancelSub()
	s.mu.Unlock()

	if !<-enqueued {
		t.Fatal("cancelled job reported sealed admission")
	}
	if !checkedUnderLock {
		t.Fatal("Enqueue checked submission cancellation without holding the queue lock")
	}
	select {
	case err := <-cancelledDropped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled job dropped with %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled job was not dropped")
	}

	select {
	case err := <-activePreempted:
		t.Fatalf("cancelled manual job preempted active send: %v", err)
	default:
	}
	select {
	case err := <-pendingDropped:
		t.Fatalf("cancelled job replaced and dropped valid pending send: %v", err)
	default:
	}

	close(releaseActive)
	workers.Wait()

	select {
	case <-pendingRan:
	default:
		t.Fatal("valid pending send never ran")
	}
	select {
	case <-cancelledRan:
		t.Fatal("cancelled job ran")
	default:
	}
}
