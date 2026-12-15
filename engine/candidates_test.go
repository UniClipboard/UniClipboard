package engine

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// candidateSetup returns C (na) with an approved, connected introducer B (nb)
// and a separate device A (nc) that C has never met.
func candidateSetup(t *testing.T) (na, nb, nc node, fa, fb, fc *fakePeer, conn, tok string) {
	na, nb, fa, fb = allowedPair(t)
	nc, fc = peerNode(t)
	start(t, na)
	start(t, nc)
	fa.tt, fa.partner = t, fc
	fc.tt = t
	conn = "intro1"
	tok = allowConn(t, fa, fb, conn, true)
	if err := fa.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: conn, SessionToken: tok, Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
		t.Fatal(err)
	}
	return
}

func TestIntroduceMakesCandidatesOnly(t *testing.T) {
	na, nb, nc, fa, _, _, conn, tok := candidateSetup(t)
	idA := nc.e.ident.DeviceID()
	intro := func(c, k string, cs ...rpc.Candidate) error {
		return fa.auth.Introduce(bg, rpc.Introduce{ConnectionID: c, SessionToken: k, Candidates: cs})
	}
	if err := intro(conn, "0000000000000000000000000000000000000000000000000000000000000000"); errCode(err) != "permission_denied" {
		t.Fatalf("bad token: %q", errCode(err))
	}
	if err := intro("nope", tok); errCode(err) != "not_found" {
		t.Fatalf("unknown connection: %q", errCode(err))
	}
	err := intro(conn, tok,
		rpc.Candidate{ID: idA, Name: "A's laptop", Address: "fake://a"},
		rpc.Candidate{ID: na.e.ident.DeviceID(), Name: "me", Address: "x"},    // myself
		rpc.Candidate{ID: nb.e.ident.DeviceID(), Name: "intro", Address: "x"}, // the introducer
		rpc.Candidate{ID: "not-an-id", Name: "bad", Address: "x"})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := na.e.ListCandidates(bg)
	if err != nil || len(cs) != 1 || cs[0].DeviceID != idA || cs[0].BackendID != "test.peer" || len(cs[0].Introducers) != 1 || cs[0].Introducers[0].DeviceID != nb.e.ident.DeviceID() {
		t.Fatalf("candidates: %+v %v", cs, err)
	}
	// Suggestion only: nothing about A is stored as a device.
	if _, err := na.e.st.Device(idA); err == nil {
		t.Fatal("a candidate became a device")
	}
	// The switch turns reception off.
	cur := state(t, na.e).Settings
	cur.Value.Sync.Introductions = false
	if _, err := na.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: cur.Revision, Value: cur.Value}); err != nil {
		t.Fatal(err)
	}
	other := "abcdefghijklmnopqrstuvwxyz"[:26]
	_ = intro(conn, tok, rpc.Candidate{ID: other, Name: "x", Address: "y"})
	if cs, _ = na.e.ListCandidates(bg); len(cs) != 1 {
		t.Fatalf("introduction accepted while off: %+v", cs)
	}
}

func TestPairCandidateRetriesUntilTheDeviceIsThere(t *testing.T) {
	na, nb, nc, fa, _, _, conn, tok := candidateSetup(t)
	idA := nc.e.ident.DeviceID()
	if err := fa.auth.Introduce(bg, rpc.Introduce{ConnectionID: conn, SessionToken: tok, Candidates: []rpc.Candidate{{ID: idA, Name: "A", Address: "fake://a"}}}); err != nil {
		t.Fatal(err)
	}
	// Fail only the first dial. The next attempt can reach A.
	fa.pmu.Lock()
	fa.nextConnectErr = rpc.NewError(rpc.CodeUnavailable)
	fa.pmu.Unlock()
	op, err := na.e.PairCandidate(bg, api.PairCandidateRequest{RequestID: "p1", DeviceID: idA, BackendID: "test.peer"})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, na.e, op, api.PhaseFailed)
	cs, _ := na.e.ListCandidates(bg)
	if len(cs) != 1 || !cs[0].Requested || cs[0].RequestedUntilMs == 0 {
		t.Fatalf("request not kept: %+v", cs)
	}
	// A comes back; the next retry pairs without anybody clicking again.
	na.e.dev.RetryCandidates()
	eventually(t, "retry pairing", func() bool { _, err := na.e.st.Device(idA); return err == nil })
	// A saw C as a new, unapproved device; C trusts nothing yet either.
	eventually(t, "far side recorded", func() bool { _, err := nc.e.st.Device(na.e.ident.DeviceID()); return err == nil })
	d, err := nc.e.st.Device(na.e.ident.DeviceID())
	if err != nil || d.Trust == "trusted" {
		t.Fatalf("far side: %+v %v", d, err)
	}
	eventually(t, "request cleared", func() bool {
		cs, _ := na.e.ListCandidates(bg)
		return len(cs) == 0
	})
	_ = nb
}

func TestCandidatePairingAdmissionEndToEnd(t *testing.T) {
	for _, tc := range []struct{ name, abort string }{
		{"replay", ""},
		{"save-request", "INSERT ON candidate_requests"},
		{"restore-ignored", "DELETE ON candidate_ignored"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, c, peer, _, _, conn, tok := candidateSetup(t)
			req := api.PairCandidateRequest{RequestID: "pair-once", DeviceID: string(selfID(c.e)), BackendID: "test.peer"}
			if err := peer.auth.Introduce(bg, rpc.Introduce{
				ConnectionID: conn, SessionToken: tok,
				Candidates: []rpc.Candidate{{ID: req.DeviceID, Name: "A", Address: "fake://a"}},
			}); err != nil {
				t.Fatal(err)
			}
			if tc.abort != "" {
				failCandidateWrite(t, a, req, tc.abort)
			}
			id, err := a.e.PairCandidate(bg, req)
			if err != nil {
				t.Fatal(err)
			}
			op := waitOp(t, a.e, id, api.PhaseSucceeded)
			if op.Pairing == nil || !op.Pairing.AwaitingLocalApproval {
				t.Fatal("candidate pairing bypassed local approval")
			}
			if rows, err := a.e.ListCandidates(bg); err != nil || len(rows) != 0 {
				t.Fatal("paired device remained a candidate")
			}
			if again, err := a.e.PairCandidate(bg, req); err != nil || again != id {
				t.Fatalf("completed candidate replay failed: %v", err)
			}
			req.BackendID = api.BackendTailcat
			if _, err := a.e.PairCandidate(bg, req); code(err) != api.CodeConflict {
				t.Fatalf("changed backend should conflict: %v", err)
			}
			writeReceiveE2EReceipt(t, "candidate-"+tc.name+".json", map[string]any{
				"replayed": true, "awaiting_approval": op.Pairing.AwaitingLocalApproval, "changed_request": api.CodeConflict,
			})
		})
	}
}

func rejectCandidateWrite(t *testing.T, a node, abort string, check func()) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(a.dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TRIGGER reject_pair BEFORE " + abort + " BEGIN SELECT RAISE(ABORT, 'synthetic write failure'); END"); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := db.Exec("DROP TRIGGER reject_pair"); err != nil {
		t.Fatal(err)
	}
}

func failCandidateWrite(t *testing.T, a node, req api.PairCandidateRequest, abort string) {
	t.Helper()
	if err := a.e.IgnoreCandidate(bg, req.DeviceID, true); err != nil {
		t.Fatal(err)
	}
	rejectCandidateWrite(t, a, abort, func() {
		if id, err := a.e.PairCandidate(bg, req); id != "" || code(err) != api.CodeInternal {
			t.Fatalf("failed write published a pairing: %v", err)
		}
	})
	cs, err := a.e.ListCandidates(bg)
	if err != nil || len(cs) != 1 || !cs[0].Ignored || cs[0].Requested {
		t.Error("failed write changed the ignored or requested state")
	}
	ops, err := a.e.ListOperations(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if op.RequestID == req.RequestID {
			t.Fatal("failed write consumed the request ID")
		}
	}
}

func TestPairCandidateConflictDoesNotPersistRetryRequest(t *testing.T) {
	na, _, nc, fa, _, _, conn, tok := candidateSetup(t)
	idA := nc.e.ident.DeviceID()
	if err := fa.auth.Introduce(bg, rpc.Introduce{
		ConnectionID: conn,
		SessionToken: tok,
		Candidates:   []rpc.Candidate{{ID: idA, Name: "A", Address: "fake://a"}},
	}); err != nil {
		t.Fatal(err)
	}
	// Occupy RequestID "dup-req" with an unrelated operation first.
	h := importText(t, na.e, "occupy-request-id")
	if _, err := na.e.CommitContent(bg, api.CommitRequest{RequestID: "dup-req", LeaseID: h.LeaseID, LocalOnly: true}); err != nil {
		t.Fatal(err)
	}
	_ = na.e.ReleaseContent(bg, h.LeaseID)

	// Reusing "dup-req" for PairCandidate must fail with conflict and leave no retry request behind.
	if _, err := na.e.PairCandidate(bg, api.PairCandidateRequest{
		RequestID: "dup-req",
		DeviceID:  idA,
		BackendID: "test.peer",
	}); code(err) != api.CodeConflict {
		t.Fatalf("PairCandidate with conflicting RequestID = %v, want conflict", err)
	}
	cs, err := na.e.ListCandidates(bg)
	if err != nil || len(cs) != 1 {
		t.Fatalf("ListCandidates = %+v, %v", cs, err)
	}
	if cs[0].Requested || cs[0].RequestedUntilMs != 0 {
		t.Fatalf("conflicting PairCandidate persisted retry request: %+v", cs[0])
	}

	// Triggering candidate retries must not dial the peer or create a pending device on nc.
	na.e.dev.RetryCandidates()
	na.e.rt.Workers.Wait()
	if _, err := nc.e.st.Device(na.e.ident.DeviceID()); err == nil {
		t.Fatal("conflicting PairCandidate triggered background pairing on peer")
	}
}

func TestCandidateRetryIsIndependentOfHistorySweepCadence(t *testing.T) {
	origHistorySweep := history.SweepEvery
	origCandidateRetry := devices.CandidateRetryEvery
	t.Cleanup(func() {
		history.SweepEvery = origHistorySweep
		devices.CandidateRetryEvery = origCandidateRetry
	})
	history.SweepEvery = 5 * time.Minute
	devices.CandidateRetryEvery = 25 * time.Millisecond

	na, _, nc, fa, _, _, conn, tok := candidateSetup(t)
	idA := nc.e.ident.DeviceID()
	if err := fa.auth.Introduce(bg, rpc.Introduce{
		ConnectionID: conn,
		SessionToken: tok,
		Candidates:   []rpc.Candidate{{ID: idA, Name: "A", Address: "fake://a"}},
	}); err != nil {
		t.Fatal(err)
	}
	fa.pmu.Lock()
	fa.nextConnectErr = rpc.NewError(rpc.CodeUnavailable)
	fa.pmu.Unlock()
	op, err := na.e.PairCandidate(bg, api.PairCandidateRequest{RequestID: "indep-retry", DeviceID: idA, BackendID: "test.peer"})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, na.e, op, api.PhaseFailed)

	// The first dial consumed the outage. Only the Devices timer can start
	// another dial, even if it ticks before waitOp has observed the failure.
	eventually(t, "scheduled candidate retry independent of history sweep", func() bool {
		_, err := na.e.st.Device(idA)
		return err == nil
	})
}

func TestCandidateIgnoreAndIntroducerRemoval(t *testing.T) {
	na, nb, nc, fa, _, _, conn, tok := candidateSetup(t)
	idA := nc.e.ident.DeviceID()
	if err := fa.auth.Introduce(bg, rpc.Introduce{ConnectionID: conn, SessionToken: tok, Candidates: []rpc.Candidate{{ID: idA, Name: "A", Address: "fake://a"}}}); err != nil {
		t.Fatal(err)
	}
	// A failed hide must leave the existing retry intact. A successful
	// hide cancels it, and restoring visibility must not restart pairing.
	fa.pmu.Lock()
	fa.nextConnectErr = rpc.NewError(rpc.CodeUnavailable)
	fa.pmu.Unlock()
	op, err := na.e.PairCandidate(bg, api.PairCandidateRequest{RequestID: "ignore-pending", DeviceID: idA, BackendID: "test.peer"})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, na.e, op, api.PhaseFailed)
	checkChoice := func(ignored, requested bool) {
		t.Helper()
		cs, err := na.e.ListCandidates(bg)
		if err != nil || len(cs) != 1 || cs[0].Ignored != ignored || cs[0].Requested != requested {
			t.Fatalf("expected one candidate with ignored=%v requested=%v: %v", ignored, requested, err)
		}
	}
	checkChoice(false, true)
	rejectCandidateWrite(t, na, "DELETE ON candidate_requests", func() {
		if err := na.e.IgnoreCandidate(bg, idA, true); code(err) != api.CodeInternal {
			t.Errorf("failed hide must return internal, got %v", err)
		}
	})
	checkChoice(false, true)
	if err := na.e.IgnoreCandidate(bg, idA, true); err != nil {
		t.Fatal(err)
	}
	checkChoice(true, false)
	if err := na.e.IgnoreCandidate(bg, idA, false); err != nil {
		t.Fatal(err)
	}
	checkChoice(false, false)
	// Removing the introducer drops what only it vouched for, but nothing it
	// already led to.
	d, _ := na.e.st.Device(nb.e.ident.DeviceID())
	if err := na.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision}); err != nil {
		t.Fatal(err)
	}
	if cs, _ := na.e.ListCandidates(bg); len(cs) != 0 {
		t.Fatalf("candidate outlived its introducer: %+v", cs)
	}
	if _, err := na.e.PairCandidate(bg, api.PairCandidateRequest{RequestID: "p", DeviceID: idA, BackendID: "test.peer"}); errCode2(err) != api.CodeNotFound {
		t.Fatalf("pairing a dropped candidate: %v", err)
	}
	writeReceiveE2EReceipt(t, "candidate-ignore.json", map[string]any{
		"failed_hide_preserved_request": true, "successful_hide_cancelled_retry": true, "restore_started_retry": false,
	})
}

func errCode2(err error) api.Code {
	return code(err)
}
