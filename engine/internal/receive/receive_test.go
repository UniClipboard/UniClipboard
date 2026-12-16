package receive

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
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
	rt := lifecycle.New()
	rt.BeginStart(t.Context())
	rt.FinishStart(true)
	ev := &events.Stream{}
	ev.Configure(8, 32)
	inst := ids.Instance("test-inst")
	ops := &operations.Index{
		Instance: inst, MaxResults: 16, ResultTTL: time.Minute,
		MaxOperations: 16, OperationTTL: time.Minute,
	}
	pol := &policy.Store{
		Settings: policy.Settings{Sync: api.SyncSettings{Enabled: true}},
		Resources: api.ResourcePolicy{
			MaxReceived:         16,
			ReceivedTTL:         time.Minute,
			SyncDedupTTL:        time.Minute,
			MaxSyncDedupEntries: 64,
		},
	}
	cs := content.NewStore(inst, t.TempDir(), nil, nil, 0, 0)
	obs, _ := observability.Open(observability.Config{
		Audit: &api.AuditOptions{Disabled: true},
	})
	return NewService(ServiceConfig{
		Instance: inst,
		Runtime:  rt,
		Events:   ev,
		Ops:      ops,
		Policy:   pol,
		Content:  cs,
		Store:    st,
		Obs:      obs,
	})
}

func TestLANReceivePostCommitDiscardRejectedAfterSeal(t *testing.T) {
	s := newReceiveTestService(t)
	route := NewRoute()
	var cancelled atomic.Bool
	opID := s.startReceiveRoute(api.ReceiveOperation{
		BackendID:      api.BackendTailcat,
		PeerID:         "peer-1",
		State:          api.ReceiveReceiving,
		TransportRoute: api.RouteLANDirect,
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
	if fe := fault.As(err); fe == nil || fe.Code != api.CodeConflict {
		t.Fatalf("DiscardReceive after LAN seal = %v, want conflict", err)
	}
	if cancelled.Load() {
		t.Fatal("DiscardReceive invoked LAN cancel callback after commit seal")
	}

	s.finishReceiveOp(opID, api.ReceiveCommitted, nil)
	s.rt.Lock()
	got := s.lookupReceiveLocked(opID).Snapshot()
	s.rt.Unlock()
	if got.Receive == nil || got.Receive.State != api.ReceiveCommitted {
		t.Fatalf("final LAN receive op = %+v, want committed", got)
	}
}

func TestLANReceivePreCommitDiscardCancelsBeforeSeal(t *testing.T) {
	s := newReceiveTestService(t)
	route := NewRoute()
	var cancelled atomic.Bool
	opID := s.startReceiveRoute(api.ReceiveOperation{
		BackendID:      api.BackendTailcat,
		PeerID:         "peer-1",
		State:          api.ReceiveReceiving,
		TransportRoute: api.RouteLANDirect,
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
	s.finishReceiveOp(opID, api.ReceiveDiscarded, nil)
	s.rt.Lock()
	got := s.lookupReceiveLocked(opID).Snapshot()
	s.rt.Unlock()
	if got.Receive == nil || got.Receive.State != api.ReceiveDiscarded {
		t.Fatalf("final LAN receive op = %+v, want discarded", got)
	}
}

func TestUnifiedClaimReceiveAtomicOccupancyAndRollback(t *testing.T) {
	s := newReceiveTestService(t)
	req1 := ReceiveRequest{
		Backend:    api.BackendTailcat,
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

func TestRelayPathEvidenceKeepsKnownP2PPathOnly(t *testing.T) {
	var p2pEv, relayEv RelayPathEvidence
	p2pEv.RecordTransportPath("unknown")
	p2pEv.RecordTransportPath("derp")
	p2pEv.RecordTransportPath("unknown")
	p2pEv.Record(1024, 5*time.Millisecond)
	relayEv.Record(512, 3*time.Millisecond)

	p2pOut := p2pEv.AuditPath()
	if p2pOut == nil || p2pOut.TransportPath != "derp" {
		t.Fatalf("p2p auditPath = %+v, want transport_path=derp", p2pOut)
	}
	relayOut := relayEv.AuditPath()
	if relayOut == nil || relayOut.TransportPath != "" {
		t.Fatalf("relay auditPath = %+v, want empty transport_path", relayOut)
	}
}

func TestAdmitReceiveRejectsMalformedRequests(t *testing.T) {
	s := newReceiveTestService(t)
	base := func(name string) ReceiveRequest {
		return ReceiveRequest{
			Backend:  api.BackendTailcat,
			Source:   "peer-1",
			Origin:   "peer-1",
			Transfer: "t-" + name,
			View:     "h",
			Total:    3,
			Parts:    []ReceivePart{{MIME: clip.Text, Size: 3}},
		}
	}
	cases := map[string]func(*ReceiveRequest){
		"origin differs from authenticated sender": func(r *ReceiveRequest) { r.Origin = "someone-else" },
		"empty transfer id":                        func(r *ReceiveRequest) { r.Transfer = "" },
		"empty view hash":                          func(r *ReceiveRequest) { r.View = "" },
		"nothing to receive":                       func(r *ReceiveRequest) { r.Total = 0 },
	}
	for name, mut := range cases {
		req := base(name)
		mut(&req)
		if _, ok := s.AdmitReceive(req); ok {
			t.Fatalf("%s: was admitted", name)
		}
	}
	if stored, _ := s.cs.Usage(); stored != 0 {
		t.Fatalf("a refused clip reserved %d bytes", stored)
	}
}

func TestExpiredApplyReceiptDoesNotRearmTimer(t *testing.T) {
	rc := &Receipt{Expires: time.Now().Add(-time.Second)}
	inbox := NewInbox[*Receipt](func() {}, func(item *Receipt) bool {
		return item == rc
	})
	defer inbox.Clear()

	inbox.Install(-1, rc)
	if inbox.timer != nil {
		t.Fatal("the expired pinned receipt scheduled an immediate expiry callback again")
	}
}

// A competing transfer must stay excluded when either route finishes first.
// A rejected route must not release another transfer's sequence.
func TestHedgeHoldsSequenceUntilBothRoutesFinish(t *testing.T) {
	s := newReceiveTestService(t)
	req := ReceiveRequest{Backend: api.BackendTailcat, Source: "peer-a", Transfer: "shared", HedgeView: "view", SendSeq: 7, SendIntent: wire.SendIntentAutomatic, Parts: []ReceivePart{{MIME: clip.Text, Size: 5}}}
	claim := func(id string, route uint8, want receiveResult) *receiveTicket {
		t.Helper()
		req.Transfer, req.HedgeRoute = id, route
		ticket := &receiveTicket{route: NewRoute()}
		if got, _, _ := s.claimReceive(ticket, req); got != want {
			t.Fatalf("route %d: got %v, want %v", route, got, want)
		}
		return ticket
	}
	for _, first := range []uint8{hedgeReceiveP2P, hedgeReceiveRelay} {
		a := claim("shared", first, receiveAdmitted)
		b := claim("shared", first^hedgeReceiveP2P^hedgeReceiveRelay, receiveAdmitted)
		claim("other", first, receiveInFlight)
		a.claim.release(s)
		claim("other", first, receiveInFlight)
		b.claim.release(s)
		claim("other", first, receiveAdmitted).claim.release(s)
	}
}
