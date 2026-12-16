package engine

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

func TestSubmissionRetainsNoTargetsWithoutContent(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, withTestProcessors(
		newPipelineProcessor("count", []string{plugin.EventCaptured}, func(context.Context, plugin.ProcessContext) error {
			calls.Add(1)
			return nil
		}),
	))
	start(t, n)
	h := importText(t, n.e, "input")
	req := api.CommitRequest{RequestID: "retained-no-targets", LeaseID: h.LeaseID}
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncNoTargets)
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	if retry, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(retry, first) {
		t.Fatalf("retry changed its result: %v", err)
	}
	eventually(t, "release after no-target replay", func() bool { return stored(n.e) == 0 })
	if calls.Load() != 1 {
		t.Fatal("no-target retry reran processing")
	}
	req.LeaseID = "different"
	if _, err := n.e.CommitContent(bg, req); code(err) != api.CodeConflict {
		t.Fatal(err)
	}
}

func TestSubmissionCallerCancellationAndCapacity(t *testing.T) {
	entered, proceed := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	n := newContentNode(t, composeOptions(
		func(o *Options) { o.Resources.MaxSubmissions = 1 },
		withTestProcessors(newPipelineProcessor("wait", []string{plugin.EventCaptured}, func(ctx context.Context, _ plugin.ProcessContext) error {
			if calls.Add(1) == 1 {
				close(entered)
				select {
				case <-proceed:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		})),
	))
	start(t, n)
	h := importText(t, n.e, "input")
	req := api.CommitRequest{RequestID: "cancel-wait", LeaseID: h.LeaseID}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { _, err := n.e.CommitContent(ctx, req); done <- err }()
	<-entered
	cancel()
	if err := <-done; code(err) != api.CodeCancelled {
		t.Fatal(err)
	}
	other := req
	other.RequestID = "next"
	if _, err := n.e.CommitContent(bg, other); code(err) != api.CodeResourceExhausted {
		t.Fatalf("processing entry evicted: %v", err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	close(proceed)
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncNoTargets)
	if got := calls.Load(); got != 1 {
		t.Fatalf("processor ran %d times, want 1", got)
	}
	// The result is published before the worker releases its content reference.
	eventually(t, "submission content to be released", func() bool { return stored(n.e) == 0 })
	// A terminal entry can be evicted; an invalid request cannot evict it.
	if _, err := n.e.CommitContent(bg, other); code(err) != api.CodeResourceExpired {
		t.Fatal(err)
	}
	if retry, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(retry, first) {
		t.Fatal(err)
	}
	h2 := importText(t, n.e, "next")
	other.LeaseID = h2.LeaseID
	next, err := n.e.CommitContent(bg, other)
	requireDisposition(t, next, err, api.SyncNoTargets)
	_ = n.e.ReleaseContent(bg, h2.LeaseID)
	if _, err := n.e.CommitContent(bg, req); code(err) != api.CodeResourceExpired {
		t.Fatalf("old terminal entry was not evicted: %v", err)
	}
}

func TestObservationAdmitsNewEpochDuringProcessing(t *testing.T) {
	entered, proceed := make(chan struct{}), make(chan struct{})
	n := newContentNode(t, composeOptions(withHost, withTestProcessors(
		newPipelineProcessor("wait", []string{plugin.EventCaptured}, func(ctx context.Context, _ plugin.ProcessContext) error {
			close(entered)
			select {
			case <-proceed:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}),
	)))
	start(t, n)
	host := newHost(t, n.e)
	host.must(api.ObserveBaseline, "baseline")
	h := importText(t, n.e, "old work")
	old := api.Observation{Epoch: host.epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID}
	done := make(chan error, 1)
	go func() { _, err := n.e.ObserveClipboard(bg, old); done <- err }()
	<-entered
	// This must finish before the processor is released.
	if r, err := n.e.ObserveClipboard(bg, api.Observation{Epoch: "new-epoch", Sequence: 1, Mode: api.ObserveBaseline}); err != nil || r.Disposition != api.DispBaseline {
		t.Fatalf("new baseline blocked or rejected: %v %v", r, err)
	}
	close(proceed)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	if r, err := n.e.ObserveClipboard(bg, api.Observation{Epoch: "new-epoch", Sequence: 2, Mode: api.ObserveChange}); err != nil || r.Disposition != api.DispUnchanged {
		t.Fatalf("old result overwrote new baseline: %v %v", r, err)
	}
}

func TestObservationFailureRetryOutlivesSubmissionCache(t *testing.T) {
	entered := make(chan struct{})
	var calls atomic.Int32
	n := newContentNode(t, composeOptions(withHost, withTestProcessors(
		newPipelineProcessor("cancel", []string{plugin.EventCaptured}, func(ctx context.Context, _ plugin.ProcessContext) error {
			calls.Add(1)
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}),
	)))
	start(t, n)
	host := newHost(t, n.e)
	host.must(api.ObserveBaseline, "")
	h := importText(t, n.e, "input")
	o := api.Observation{Epoch: host.epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID}
	done := make(chan error, 1)
	go func() { _, err := n.e.ObserveClipboard(bg, o); done <- err }()
	<-entered
	// Stop cancellation is cached even after the waiting caller departs.
	if err := n.e.Stop(bg); err != nil {
		t.Fatal(err)
	}
	if err := <-done; code(err) != api.CodeCancelled {
		t.Fatal(err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	n.e.rt.Lock()
	n.e.ops.PruneResults(time.Now().Add(2 * n.e.pol.Resources.SubmissionTTL))
	n.e.rt.Unlock()
	if _, err := n.e.ObserveClipboard(bg, o); code(err) != api.CodeCancelled {
		t.Fatalf("last observation lost its result: %v", err)
	}
	if calls.Load() != 1 || stored(n.e) != 0 {
		t.Fatal("failed observation repeated or leaked")
	}
}

func TestSubmissionResultSurvivesOperationEviction(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	l := newLegacy(t, n)
	h := importText(t, n.e, "once")
	req := api.CommitRequest{RequestID: "independent", LeaseID: h.LeaseID}
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncQueued)
	id := first.OperationID
	waitSend(t, n.e, id)
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	n.e.rt.Lock()
	n.e.ops.Drop(id) // simulate operation TTL/capacity eviction
	n.e.rt.Unlock()
	if _, err := n.e.GetOperation(bg, id); code(err) != api.CodeNotFound {
		t.Fatalf("evicted operation: %v", err)
	}
	if retry, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(retry, first) {
		t.Fatalf("operation eviction lost submission result: %+v %v", retry, err)
	}
	eventually(t, "the clip arrives once", func() bool { return l.count() >= 1 })
	time.Sleep(100 * time.Millisecond) // a wrongly dispatched retry would show up by now
	if l.count() != 1 {
		t.Fatalf("retry dispatched twice: count=%d", l.count())
	}
}

func TestObservationReversionWhileDifferentInputPending(t *testing.T) {
	entered1, proceed1 := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	n := newContentNode(t, composeOptions(withHost, withTestProcessors(
		newPipelineProcessor("wait", []string{plugin.EventCaptured}, func(ctx context.Context, _ plugin.ProcessContext) error {
			if calls.Add(1) == 1 {
				close(entered1)
				select {
				case <-proceed1:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}),
	)))
	start(t, n)
	host := newHost(t, n.e)
	host.must(api.ObserveBaseline, "original")
	h := importText(t, n.e, "different")
	first := api.Observation{Epoch: host.epoch, Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID}
	done1 := make(chan error, 1)
	go func() { _, err := n.e.ObserveClipboard(bg, first); done1 <- err }()
	<-entered1
	original := importText(t, n.e, "original")
	type obsOut struct {
		res api.ObservationResult
		err error
	}
	done2 := make(chan obsOut, 1)
	go func() {
		r, err := n.e.ObserveClipboard(bg, api.Observation{Epoch: host.epoch, Sequence: 3, Mode: api.ObserveChange, LeaseID: original.LeaseID})
		done2 <- obsOut{res: r, err: err}
	}()
	// Wait until sequence 3 has been admitted while sequence 2 is still blocked in processing.
	eventually(t, "sequence 3 admitted", func() bool {
		n.e.rt.Lock()
		_, seq := n.e.clip.CheckpointLocked()
		n.e.rt.Unlock()
		return seq == 3
	})
	close(proceed1)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	out2 := <-done2
	if out2.err != nil || out2.res.Disposition != api.DispNoTargets {
		t.Fatalf("reversion suppressed: %+v %v", out2.res, out2.err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	_ = n.e.ReleaseContent(bg, original.LeaseID)
	host.seq = 3
	if calls.Load() != 2 || host.must(api.ObserveChange, "original") != api.DispUnchanged {
		t.Fatal("reversion processing/baseline mismatch")
	}
}

func TestCommitContentSeparatesCommitFromSync(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, withTestProcessors(
		newPipelineProcessor("count", []string{plugin.EventCaptured}, func(context.Context, plugin.ProcessContext) error {
			calls.Add(1)
			return nil
		}),
	))
	start(t, n)
	h := importText(t, n.e, "input")
	req := api.CommitRequest{RequestID: "commit-1", LeaseID: h.LeaseID}
	r, err := n.e.CommitContent(bg, req)
	if err != nil {
		t.Fatalf("a commit without targets must not fail: %v", err)
	}
	if r.Phase != api.SubmissionCommitted || r.SyncDisposition != api.SyncNoTargets || r.ItemID == "" || r.OperationID != "" || r.Error != nil {
		t.Fatalf("unexpected result %+v", r)
	}
	// A retained commit remains available after lease release.
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	if retry, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(retry, r) {
		t.Fatalf("replay: %+v, %v", retry, err)
	}
	got, err := n.e.GetSubmission(bg, "commit-1")
	if err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("GetSubmission = %+v, %v", got, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("processors ran %d times", calls.Load())
	}
	if _, err := n.e.GetSubmission(bg, "missing"); code(err) != api.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := n.e.GetSubmission(bg, "obs:x"); code(err) != api.CodeInvalidArgument {
		t.Fatal(err)
	}
}

func TestCommitContentSyncDisabledAndReservedFields(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	h := importText(t, n.e, "input")
	r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "commit-off", LeaseID: h.LeaseID})
	if err != nil || r.Phase != api.SubmissionCommitted || r.SyncDisposition != api.SyncDisabled {
		t.Fatalf("%+v, %v", r, err)
	}
	if retry, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "commit-off", LeaseID: h.LeaseID}); err != nil || !reflect.DeepEqual(retry, r) {
		t.Fatalf("disabled replay: %+v, %v", retry, err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "g", LeaseID: h.LeaseID, WritebackGuard: &api.WritebackGuard{Epoch: "e"}}); code(err) != api.CodeUnsupported {
		t.Fatal(err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "b", LeaseID: h.LeaseID, BackendIDs: []api.PluginID{}}); code(err) != api.CodeInvalidArgument {
		t.Fatal(err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "recv:1", LeaseID: h.LeaseID}); code(err) != api.CodeInvalidArgument {
		t.Fatal(err)
	}
}

func TestCommitContentNormalizesSelections(t *testing.T) {
	var processed atomic.Int32
	back := &fakeBackend{id: "test.a", pol: allTypes, targets: []string{"peer"}, syncEnd: true}
	n := multiNodeWith(t, withTestProcessors(newPipelineProcessor("count", []string{plugin.EventCaptured}, func(context.Context, plugin.ProcessContext) error {
		processed.Add(1)
		return nil
	})), back)
	const other = "test.b"
	if err := n.e.StartExternalPlugin(bg, chanInstanceID(other), allTypes, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	addCh(t, n, other)
	h := importText(t, n.e, "normalized")
	req := api.CommitRequest{RequestID: "ordered", LeaseID: h.LeaseID, BackendIDs: []api.PluginID{other, back.id}}
	first, err := n.e.CommitContent(bg, req)
	if err != nil || first.Phase != api.SubmissionCommitted || first.SyncDisposition != api.SyncQueued || first.OperationID == "" || first.HistoryID == "" ||
		len(first.BackendResults) != 2 || resultOf(first, other).Disposition != api.BackendQueued || resultOf(first, back.id).Disposition != api.BackendQueued {
		t.Fatalf("initial commit: %+v, %v", first, err)
	}
	if req.BackendIDs[0] != other || req.BackendIDs[1] != back.id {
		t.Fatal("commit reordered caller-owned backend IDs")
	}
	if op := waitSend(t, n.e, first.OperationID); op.Outcome != api.OutcomeSuccess || len(op.Targets) != 2 {
		t.Fatalf("delivery: %+v", op)
	}
	if err := n.e.StopExternalPlugin(bg, other, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	req.BackendIDs[0], req.BackendIDs[1] = back.id, other
	fresh := req
	fresh.RequestID = "after-stop"
	if _, err := n.e.CommitContent(bg, fresh); code(err) != api.CodeInvalidArgument {
		t.Fatalf("new request with stopped backend: %v", err)
	}
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	if replay, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(replay, first) {
		t.Fatalf("reversed replay: %+v, %v", replay, err)
	}
	req.BackendIDs = []api.PluginID{other}
	if _, err := n.e.CommitContent(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("changed selection: %v", err)
	}
	page, err := n.e.ListHistory(bg, api.ListHistoryRequest{Limit: 2})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != first.HistoryID || page.Items[0].Origin.Kind != api.OriginKindExplicit {
		t.Fatalf("expected one explicit history entry: %d, %v", len(page.Items), err)
	}
	if processed.Load() != 1 || back.calls.Load() != 1 {
		t.Fatalf("processed %d times, dispatched %d times", processed.Load(), back.calls.Load())
	}
	writeReceiveE2EReceipt(t, "commit-normalization.json", map[string]any{
		"history_rows": len(page.Items), "processor_calls": processed.Load(), "backend_calls": back.calls.Load(), "disposition": first.SyncDisposition,
	})
}

func TestSubmissionOperationSurvivesResultEviction(t *testing.T) {
	back := &fakeBackend{id: "test.capacity", pol: allTypes, targets: []string{"peer"}}
	n := multiNodeWith(t, func(o *Options) {
		o.Resources.MaxOperations = 1
		o.Resources.MaxSubmissions = 1
	}, back)
	h := importText(t, n.e, "first")
	req := api.CommitRequest{RequestID: "active", LeaseID: h.LeaseID, BackendIDs: []api.PluginID{back.id}}
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncQueued)
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	// Evict the completed result while its operation still occupies the only slot.
	next := req
	next.RequestID = "full"
	next.LeaseID = importText(t, n.e, "second").LeaseID
	full, err := n.e.CommitContent(bg, next)
	if err != nil || full.Phase != api.SubmissionCommitted || full.HistoryID == "" || full.OperationID != "" ||
		full.SyncDisposition != api.SyncFailed || full.SyncError == nil || full.SyncError.Code != api.CodeResourceExhausted {
		t.Fatalf("operation capacity: %+v, %v", full, err)
	}
	if _, err := n.e.GetSubmission(bg, req.RequestID); code(err) != api.CodeNotFound {
		t.Fatalf("evicted submission: %v", err)
	}
	replay, err := n.e.CommitContent(bg, req)
	requireDisposition(t, replay, err, api.SyncQueued)
	if replay.OperationID != first.OperationID || back.calls.Load() != 2 {
		t.Fatalf("operation changed or dispatched again: %d backend calls", back.calls.Load())
	}
	back.finish(api.TargetSent)
	if op := waitSend(t, n.e, first.OperationID); op.Outcome != api.OutcomeSuccess {
		t.Fatalf("original operation: %+v", op)
	}
	if retry, err := n.e.CommitContent(bg, next); err != nil || !reflect.DeepEqual(retry, full) || back.calls.Load() != 2 {
		t.Fatalf("retry after slot release: %+v, %v", retry, err)
	}
}

func TestCommitContentDeviceSelectionAndHistoryResend(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, withTestProcessors(newPipelineProcessor("count", []string{plugin.EventCaptured}, func(context.Context, plugin.ProcessContext) error {
		calls.Add(1)
		return nil
	})))
	start(t, n)
	a, b := newLegacy(t, n), newLegacy(t, n)
	high, low := selfID(a.e), selfID(b.e)
	if high < low {
		high, low = low, high
	}
	h := importText(t, n.e, "selected devices")
	pending, err := n.e.registerVerifiedDevice(remoteKey(t, 17), "Pending")
	if err != nil || pending.Trust != api.DeviceTrustPending {
		t.Fatalf("pending device: %v", err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "pending", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{low, api.DeviceID(pending.ID)}}); code(err) != api.CodeInvalidArgument || calls.Load() != 0 || historyTotal(t, n.e) != 0 {
		t.Fatalf("pending target reached processing: %v, calls=%d", err, calls.Load())
	}
	if _, err := n.e.GetSubmission(bg, "pending"); code(err) != api.CodeNotFound {
		t.Fatalf("retained invalid selection: %v", err)
	}

	for _, req := range []api.CommitRequest{
		{RequestID: "local-device", LocalOnly: true, DeviceIDs: []api.DeviceID{low}},
		{RequestID: "local-backend", LocalOnly: true, BackendIDs: []api.PluginID{api.BackendTailcat}},
		{RequestID: "duplicate-device", DeviceIDs: []api.DeviceID{high, low, high}},
	} {
		req.LeaseID = h.LeaseID
		if _, err := n.e.CommitContent(bg, req); code(err) != api.CodeInvalidArgument {
			t.Fatalf("%s: %v", req.RequestID, err)
		}
	}
	req := api.CommitRequest{RequestID: "devices", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{high, low}}
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncQueued)
	if first.HistoryID == "" || req.DeviceIDs[0] != high || req.DeviceIDs[1] != low {
		t.Fatal("missing history or modified caller-owned device IDs")
	}
	if op := waitSend(t, n.e, first.OperationID); op.Outcome != api.OutcomeSuccess || len(op.Targets) != 2 {
		t.Fatalf("device delivery: %+v", op)
	}
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatal(err)
	}
	req.DeviceIDs = []api.DeviceID{low, high}
	if replay, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(replay, first) {
		t.Fatalf("reversed device replay: %+v, %v", replay, err)
	}
	req.DeviceIDs = []api.DeviceID{low}
	if _, err := n.e.CommitContent(bg, req); code(err) != api.CodeConflict {
		t.Fatalf("changed device selection: %v", err)
	}
	resent, err := n.e.SendHistory(bg, api.SendHistoryRequest{RequestID: "resend", HistoryID: first.HistoryID, DeviceIDs: req.DeviceIDs})
	requireDisposition(t, resent, err, api.SyncQueued)
	if op := waitSend(t, n.e, resent.OperationID); resent.OperationID == first.OperationID || resent.HistoryID != first.HistoryID ||
		op.Outcome != api.OutcomeSuccess || len(op.Targets) != 1 || op.Targets[0].TargetID != string(low) {
		t.Fatal("resend did not deliver the existing record to the selected peer")
	}
	page, err := n.e.ListHistory(bg, api.ListHistoryRequest{Limit: 2})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != first.HistoryID || calls.Load() != 1 {
		t.Fatalf("history rows %d, processor calls %d, error %v", len(page.Items), calls.Load(), err)
	}
	device, err := n.e.GetDevice(bg, string(low))
	if err != nil {
		t.Fatal(err)
	}
	if err := n.e.UnpairDevice(bg, api.UnpairDeviceRequest{ID: device.ID, ExpectedRevision: device.Revision}); err != nil {
		t.Fatal(err)
	}
	_, err = n.e.SendHistory(bg, api.SendHistoryRequest{RequestID: "revoked", HistoryID: first.HistoryID, DeviceIDs: []api.DeviceID{low}})
	if code(err) != api.CodeInvalidArgument {
		t.Fatalf("revoked selection: %v", err)
	}
	if _, err = n.e.GetSubmission(bg, "revoked"); code(err) != api.CodeNotFound {
		t.Fatal("retained unpaired target")
	}
	writeReceiveE2EReceipt(t, "selected-devices.json", map[string]any{"targets": 2, "resent_targets": 1, "revoked_rejected": true, "history_rows": len(page.Items)})

}

// A transient failure must not turn into a second allocation on the offer path.
// SQLite FAIL preserves the counter increment before aborting the first write.
func TestCatchupSequenceFailureE2E(t *testing.T) {
	n := newContentNode(t, withHost)
	start(t, n)
	peer := newLegacy(t, n)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(n.dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`CREATE TABLE allocation_attempts(n INTEGER);
	INSERT INTO allocation_attempts VALUES(0);
	CREATE TRIGGER fail_first_sequence BEFORE INSERT ON meta WHEN NEW.k='sync.send_sequence' BEGIN
		UPDATE allocation_attempts SET n=n+1;
		SELECT RAISE(FAIL,'sequence write failed') WHERE (SELECT n FROM allocation_attempts)=1;
	END;`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantAttempts, wantCandidates int) {
		t.Helper()
		var attempts, candidates int
		if err := db.QueryRow("SELECT n,(SELECT count(*) FROM reconnect_candidate) FROM allocation_attempts").Scan(&attempts, &candidates); err != nil {
			t.Fatal(err)
		}
		if attempts != wantAttempts || candidates != wantCandidates {
			t.Fatalf("allocation attempts=%d candidates=%d", attempts, candidates)
		}
	}
	observe := func(seq uint64, body string) (api.ObservationResult, error) {
		h := importText(t, n.e, body)
		defer func() { _ = n.e.ReleaseContent(bg, h.LeaseID) }()
		return n.e.ObserveClipboard(bg, api.Observation{Epoch: "fixture", Sequence: seq, Mode: api.ObserveChange, LeaseID: h.LeaseID})
	}
	if _, err := n.e.ObserveClipboard(bg, api.Observation{Epoch: "fixture", Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
		t.Fatal(err)
	}
	first, err := observe(2, "first")
	check(1, 0)
	if code(err) != api.CodeUnavailable || first.HistoryID == "" || first.OperationID != "" {
		t.Fatalf("failed observation: %v, history=%t, operation=%t", err, first.HistoryID != "", first.OperationID != "")
	}
	if _, err = n.e.GetItem(bg, first.HistoryID); err != nil {
		t.Fatal(err)
	}
	ops, err := n.e.ListOperations(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if op.Kind == api.OperationSend {
			t.Fatal("failed sequence created a send")
		}
	}
	next, err := observe(3, "second")
	if err != nil || next.Disposition != api.DispSubmitted || next.OperationID == "" {
		t.Fatalf("recovery: %s %v", next.Disposition, err)
	}
	if waitSend(t, n.e, next.OperationID).Outcome != api.OutcomeSuccess || peer.count() != 1 || historyTotal(t, n.e) != 2 {
		t.Fatal("unexpected delivery or history count")
	}
	check(2, 1)
	writeReceiveE2EReceipt(t, "catchup-sequence.json", map[string]any{"attempts": 2, "history": 2, "deliveries": 1, "candidates": 1})
}
