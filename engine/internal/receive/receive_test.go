package receive

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

func newReceiveTestService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rt := lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState]()
	rt.BeginStart(t.Context())
	rt.FinishStart(true)
	ev := &events.Stream[events.Kind, events.ObjectRef]{}
	ev.Configure(8, 32)
	inst := ids.Instance("test-inst")
	ops := &operations.RequestIndex{
		Instance: inst, MaxResults: 16, ResultTTL: time.Minute,
		MaxOperations: 16, OperationTTL: time.Minute,
	}
	pol := &policy.Store{
		Resources: policy.ResourcePolicy{
			MaxReceived:         16,
			ReceivedTTL:         time.Minute,
			SyncDedupTTL:        time.Minute,
			MaxSyncDedupEntries: 64,
		},
	}
	obs, _ := observability.Open(observability.Config{
		Audit: &observability.AuditOptions{Disabled: true},
	})
	return NewService(ServiceConfig{
		Instance: inst,
		Runtime:  rt,
		Events:   ev,
		Ops:      ops,
		Policy:   pol,
		Store:    st,
		Obs:      obs,
	})
}

func TestLANReceivePostCommitDiscardRejectedAfterSeal(t *testing.T) {
	s := newReceiveTestService(t)
	route := NewRoute()
	var cancelled atomic.Bool
	opID := s.startReceiveRoute(operations.ReceiveOperation{
		BackendID:      delivery.BackendTailcat,
		PeerID:         "peer-1",
		State:          operations.ReceiveReceiving,
		TransportRoute: delivery.RouteLANDirect,
	}, route, func() { cancelled.Store(true) })
	if opID == "" {
		t.Fatal("failed to start LAN receive route")
	}

	// Seal the route under rt.Lock just as lanInbox.publish does atomically with history commit.
	s.rt.Lock()
	route.Seal()
	s.rt.Unlock()

	// A late DiscardReceive arriving before finishReceiveOp must fail with Conflict
	// and never cancel or mark the committed LAN receive as discarded.
	err := s.DiscardReceive(context.Background(), opID)
	if fe := fault.As(err); fe == nil || fe.Code != fault.Conflict {
		t.Fatalf("DiscardReceive after LAN seal = %v, want conflict", err)
	}
	if cancelled.Load() {
		t.Fatal("DiscardReceive invoked LAN cancel callback after commit seal")
	}

	s.finishReceiveOp(opID, operations.ReceiveCommitted, nil)
	s.rt.Lock()
	got := s.lookupReceiveLocked(opID).Snapshot()
	s.rt.Unlock()
	if got.Receive == nil || got.Receive.State != operations.ReceiveCommitted {
		t.Fatalf("final LAN receive op = %+v, want committed", got)
	}
}

func TestLANReceivePreCommitDiscardCancelsBeforeSeal(t *testing.T) {
	s := newReceiveTestService(t)
	route := NewRoute()
	var cancelled atomic.Bool
	opID := s.startReceiveRoute(operations.ReceiveOperation{
		BackendID:      delivery.BackendTailcat,
		PeerID:         "peer-1",
		State:          operations.ReceiveReceiving,
		TransportRoute: delivery.RouteLANDirect,
	}, route, func() { cancelled.Store(true) })

	if err := s.DiscardReceive(context.Background(), opID); err != nil {
		t.Fatalf("DiscardReceive before LAN seal = %v, want nil", err)
	}
	if !cancelled.Load() {
		t.Fatal("DiscardReceive did not invoke LAN cancel callback")
	}
	if !route.Discarded() {
		t.Fatal("LAN route was not marked discarded")
	}
	// Finishing after discard must keep the discarded state.
	s.finishReceiveOp(opID, operations.ReceiveDiscarded, nil)
	s.rt.Lock()
	got := s.lookupReceiveLocked(opID).Snapshot()
	s.rt.Unlock()
	if got.Receive == nil || got.Receive.State != operations.ReceiveDiscarded {
		t.Fatalf("final LAN receive op = %+v, want discarded", got)
	}
}

func TestUnifiedClaimReceiveAtomicOccupancyAndRollback(t *testing.T) {
	s := newReceiveTestService(t)
	req1 := ReceiveRequest{
		Backend:    delivery.BackendTailcat,
		Source:     "peer-a",
		Transfer:   "tx-1",
		View:       "view-1",
		SendSeq:    7,
		SendIntent: wire.SendIntentAutomatic,
		Parts:      []ReceivePart{{MIME: clip.Text, Size: 5}},
	}
	t1 := &receiveTicket{route: NewRoute()}
	if res, _, _ := s.claimReceive(t1, req1); res != receiveAdmitted {
		t.Fatalf("first claimReceive = %v, want admitted", res)
	}

	// Second receive with a distinct wire transfer ID but the SAME peer+SendSeq
	// must be rejected on catch-up occupancy without leaking its wire dedup key.
	req2 := req1
	req2.Transfer = "tx-2"
	t2 := &receiveTicket{route: NewRoute()}
	if res, _, _ := s.claimReceive(t2, req2); res != receiveInFlight {
		t.Fatalf("conflicting sequence claimReceive = %v, want in_flight", res)
	}
	s.rt.Lock()
	_, leaked := s.dedupInflight[store.DedupKey{Source: "peer-a", Transfer: "tx-2", View: "view-1"}]
	s.rt.Unlock()
	if leaked {
		t.Fatal("rejected catchup claim leaked wire dedupInflight occupancy")
	}

	// Releasing t1 atomically frees both wire and catch-up occupancy so req2 now admits.
	t1.claim.release(s)
	t2Retry := &receiveTicket{route: NewRoute()}
	if res, _, _ := s.claimReceive(t2Retry, req2); res != receiveAdmitted {
		t.Fatalf("claimReceive after release = %v, want admitted", res)
	}
	t2Retry.claim.release(s)
}
