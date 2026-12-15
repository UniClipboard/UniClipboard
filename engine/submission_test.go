package engine

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

func TestSubmissionRetainsFailuresWithoutContent(t *testing.T) {
	var calls atomic.Int32
	n := newContentNode(t, withTestProcessors(
		newPipelineProcessor("count", []string{plugin.EventCaptured}, func(context.Context, plugin.ProcessContext) error {
			calls.Add(1)
			return nil
		}),
	))
	start(t, n)
	h := importText(t, n.e, "input")
	req := api.SubmitRequest{RequestID: "retained-failure", LeaseID: h.LeaseID, Origin: api.OriginExplicit}
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeNoTargets {
		t.Fatal(err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeNoTargets {
		t.Fatalf("retry changed its result: %v", err)
	}
	if calls.Load() != 1 || stored(n.e) != 0 {
		t.Fatal("failure retry reran processing or cache retained content")
	}
	req.LeaseID = "different"
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeConflict {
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
	req := api.SubmitRequest{RequestID: "cancel-wait", LeaseID: h.LeaseID, Origin: api.OriginExplicit}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { _, err := n.e.SubmitContent(ctx, req); done <- err }()
	<-entered
	cancel()
	if err := <-done; code(err) != api.CodeCancelled {
		t.Fatal(err)
	}
	other := req
	other.RequestID = "next"
	if _, err := n.e.SubmitContent(bg, other); code(err) != api.CodeResourceExhausted {
		t.Fatalf("processing entry evicted: %v", err)
	}
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	close(proceed)
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeNoTargets {
		t.Fatalf("cancelled caller cancelled admitted work: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("processor ran %d times, want 1", got)
	}
	// The result is published before the worker releases its content reference.
	eventually(t, "submission content to be released", func() bool { return stored(n.e) == 0 })
	// A terminal entry can be evicted; an invalid request cannot evict it.
	if _, err := n.e.SubmitContent(bg, other); code(err) != api.CodeResourceExpired {
		t.Fatal(err)
	}
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeNoTargets {
		t.Fatal(err)
	}
	h2 := importText(t, n.e, "next")
	other.LeaseID = h2.LeaseID
	if _, err := n.e.SubmitContent(bg, other); code(err) != api.CodeNoTargets {
		t.Fatal(err)
	}
	_ = n.e.ReleaseContent(bg, h2.LeaseID)
	if _, err := n.e.SubmitContent(bg, req); code(err) != api.CodeResourceExpired {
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
	req := api.SubmitRequest{RequestID: "independent", LeaseID: h.LeaseID, Origin: api.OriginExplicit}
	id, err := n.e.SubmitContent(bg, req)
	if err != nil {
		t.Fatal(err)
	}
	waitSend(t, n.e, id)
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	n.e.rt.Lock()
	n.e.ops.Drop(id) // simulate operation TTL/capacity eviction
	n.e.rt.Unlock()
	if retry, err := n.e.SubmitContent(bg, req); err != nil || retry != id {
		t.Fatalf("operation eviction lost submission result: %s %v", retry, err)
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
	// The old facade shares the record and keeps its error contract.
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	if _, err := n.e.SubmitContent(bg, api.SubmitRequest{RequestID: "commit-1", LeaseID: h.LeaseID, Origin: api.OriginExplicit}); code(err) != api.CodeNoTargets {
		t.Fatalf("facade: %v", err)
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
	if _, err := n.e.SubmitContent(bg, api.SubmitRequest{RequestID: "commit-off", LeaseID: h.LeaseID, Origin: api.OriginExplicit}); code(err) != api.CodeSyncDisabled {
		t.Fatal(err)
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
