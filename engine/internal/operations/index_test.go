package operations

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

type stubRec struct {
	req       api.RequestID
	updatedMs int64
	terminal  bool
	published bool
	val       string
}

func (r *stubRec) Retention() (api.RequestID, int64, bool) { return r.req, r.updatedMs, r.terminal }
func (r *stubRec) Published() bool                         { return r.published }
func (r *stubRec) Snapshot() Operation                     { return Operation{ID: api.OperationID(r.val)} }

func TestIndexProtectsActiveOperationsAndSeparatesClocks(t *testing.T) {
	inst := ids.Instance("inst1")
	idx := &Index{
		Instance:      inst,
		MaxResults:    2,
		MaxOperations: 2,
		ResultTTL:     time.Minute,
		OperationTTL:  5 * time.Minute,
	}

	// Empty list must be non-nil.
	if got := idx.List(time.Now()); got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty list, got %#v", got)
	}

	now := time.Now()
	id1 := idx.NextID()
	id2 := idx.NextID()
	id3 := idx.NextID()
	r1 := &stubRec{req: "req-1", updatedMs: now.UnixMilli(), terminal: false, published: true, val: "active-1"}
	r2 := &stubRec{req: "req-2", updatedMs: now.UnixMilli(), terminal: false, published: true, val: "active-2"}
	if !idx.Reserve(id1, r1) || !idx.Reserve(id2, r2) {
		t.Fatal("failed to reserve active slots")
	}
	// Active operations cannot be evicted.
	if idx.Reserve(id3, &stubRec{req: "req-3", published: true}) {
		t.Fatal("active operation was evicted")
	}

	// Mark r1 terminal and verify it yields to id3.
	r1.terminal = true
	if !idx.Reserve(id3, &stubRec{req: "req-3", updatedMs: now.UnixMilli(), published: true, val: "active-3"}) {
		t.Fatal("terminal operation was not evicted")
	}
	if _, err := idx.Get(id1, now); err == nil || err.Code != api.CodeNotFound {
		t.Fatalf("evicted op expected not_found, got %v", err)
	}

	// Foreign instance ID returns resource_expired.
	if _, err := idx.Get("other-1", now); err == nil || err.Code != api.CodeResourceExpired {
		t.Fatalf("foreign op expected resource_expired, got %v", err)
	}

	// Request collision check and separate result vs operation clocks.
	kA := Key{Kind: "send", Digest: sha256.Sum256([]byte("A"))}
	kB := Key{Kind: "send", Digest: sha256.Sum256([]byte("B"))}
	res, err := idx.AdmitResult("req-a", kA)
	if err != nil || res == nil {
		t.Fatalf("AdmitResult: %v", err)
	}
	res.Stage = "committed"
	idx.CompleteResult("req-a", id2, now)
	if _, _, err := idx.Match("req-a", kB, now); err == nil || err.Code != api.CodeConflict {
		t.Fatalf("expected conflict on mismatched digest, got %v", err)
	}
	// After ResultTTL elapses, result expires while operation link survives.
	afterResultTTL := now.Add(2 * time.Minute)
	gotRes, gotOp, err := idx.Match("req-a", kA, afterResultTTL)
	if err != nil || gotRes != nil || gotOp != id2 {
		t.Fatalf("expected operation link to outlive result TTL: res=%v op=%q err=%v", gotRes, gotOp, err)
	}
}
