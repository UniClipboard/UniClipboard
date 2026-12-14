package delivery

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/relayclient"
)

func TestSharedPublicationFailureClassifiesRecipient(t *testing.T) {
	pending := &relayclient.Error{Status: http.StatusServiceUnavailable, Code: "unavailable"}
	for _, tc := range []struct {
		reason string
		err    error
		want   fault.Code
	}{
		{reason: "forbidden", want: fault.PermissionDenied},
		{reason: "payload_too_large", want: fault.LimitExceeded},
		{reason: "mailbox_full", err: pending, want: fault.ResourceExhausted},
		{reason: "already_exists", want: fault.Conflict},
		{reason: "expired", want: fault.ResourceExpired},
		{reason: "excluded", want: fault.Cancelled},
		{want: fault.Unavailable},
		{err: pending, want: fault.Unavailable},
	} {
		if got := fault.As(sharedPublicationFailure(tc.reason, tc.err)).Code; got != tc.want {
			t.Errorf("reject reason %q with publication error %v = %s, want %s", tc.reason, tc.err, got, tc.want)
		}
	}
}

// Holding the session lock models the side of the original lock cycle that
// was held by peer authentication. Enqueue and worker cleanup must not need it.
func TestPeerSendQueueDoesNotTakeSessionLock(t *testing.T) {
	rt := lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState]()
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
