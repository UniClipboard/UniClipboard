package engine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewOwnsHistoryCleanupTags(t *testing.T) {
	tags := []string{"keep", "a", "keep"}
	n := newContentNode(t, func(o *Options) {
		o.Settings = DefaultSettings()
		o.Settings.History.MaxItems = 1
		o.Settings.History.ExcludedTags = tags
	})
	start(t, n)
	before := state(t, n.e)

	tags[0] = "changed"
	tags[2] = "changed"

	after := state(t, n.e)
	if got := after.Settings.Value.History.ExcludedTags; !slices.Equal(got, []string{"keep", "a", "keep"}) {
		t.Errorf("live settings tags = %q, want original order and values", got)
	}
	if after.Settings.Revision != before.Settings.Revision || after.Revision != before.Revision {
		t.Fatal("caller slice mutation changed the revision")
	}

	protected := commitText(t, n.e, "protected", "tagged item")
	keep := []string{"keep"}
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: protected.HistoryID, ExpectedRevision: 1, Tags: &keep}); err != nil {
		t.Fatal(err)
	}
	commitText(t, n.e, "normal", "untagged item")
	if _, err := n.e.GetItem(bg, protected.HistoryID); err != nil {
		t.Fatalf("excluded item was removed: %v", err)
	}
}

func TestHistoryCleanupUsesUpdatedSettings(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	protected := commitText(t, n.e, "protected", "tagged item")
	old := commitText(t, n.e, "old", "old item")
	recent := commitText(t, n.e, "recent", "recent item")
	tags := []string{"keep"}
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: protected.HistoryID, ExpectedRevision: 1, Tags: &tags}); err != nil {
		t.Fatal(err)
	}

	exclusions := []string{"keep", "a", "keep"}
	updateSettings(t, n.e, func(s *Settings) {
		s.History.MaxItems = 1
		s.History.ExcludedTags = exclusions
	})
	exclusions[0] = "changed"
	exclusions[2] = "changed"
	if got := state(t, n.e).Settings.Value.History.ExcludedTags; !slices.Equal(got, []string{"a", "keep"}) {
		t.Fatalf("updated settings tags = %q", got)
	}
	if _, err := n.e.GetItem(bg, old.HistoryID); code(err) != CodeNotFound {
		t.Fatalf("cleanup after settings update: %v", err)
	}
	if _, err := n.e.GetItem(bg, recent.HistoryID); err != nil {
		t.Fatal(err)
	}

	commitText(t, n.e, "new", "new item")
	if _, err := n.e.GetItem(bg, recent.HistoryID); code(err) != CodeNotFound {
		t.Fatalf("cleanup during history commit: %v", err)
	}
	if _, err := n.e.GetItem(bg, protected.HistoryID); err != nil {
		t.Fatalf("excluded item was removed: %v", err)
	}
}

func TestReceivedAndHistoryApplyShareOneTicket(t *testing.T) {
	a, b, host := appliedPair(t)
	r := receiveFrom(t, a, b, "received")
	if r.HistoryID == "" {
		t.Fatal("received content has no history record")
	}
	received := ApplyRequest{ReceiptID: r.ReceiptID, ExpectedEpoch: host.epoch, ExpectedSequence: host.seq}
	history := ApplyHistoryRequest{HistoryID: r.HistoryID, ExpectedEpoch: host.epoch, ExpectedSequence: host.seq}

	ticket, err := b.e.BeginApply(bg, received)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.e.BeginApplyHistory(bg, history); code(err) != CodeInUse {
		t.Fatalf("history apply while a receipt has the slot: %v", err)
	}
	if err := b.e.ReportApplyResult(bg, ApplyResult{Token: ticket.Token, Outcome: ApplyOutcomeDeferred}); err != nil {
		t.Fatal(err)
	}
	if err := b.e.ReleaseContent(bg, ticket.LeaseID); err != nil {
		t.Fatal(err)
	}

	ticket, err = b.e.BeginApplyHistory(bg, history)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.e.BeginApply(bg, received); code(err) != CodeInUse {
		t.Fatalf("received apply while history has the slot: %v", err)
	}
	if err := b.e.ReportApplyResult(bg, ApplyResult{Token: ticket.Token, Outcome: ApplyOutcomeDeferred}); err != nil {
		t.Fatal(err)
	}
	if err := b.e.ReleaseContent(bg, ticket.LeaseID); err != nil {
		t.Fatal(err)
	}
}

func TestSubmissionPublicationAndEvents(t *testing.T) {
	const id = RequestID("audit-commit")
	type cueObservation struct {
		historical bool
		phase      SubmissionPhase
		err        error
	}
	var e *Engine
	var observed cueObservation
	e, err := New(bg, Options{
		DataDir: t.TempDir(),
		OnCueMatch: func(m CueMatch) {
			page, err := e.ListHistory(bg, ListHistoryRequest{})
			if err != nil {
				observed.err = err
				return
			}
			for _, item := range page.Items {
				observed.historical = observed.historical || item.ID == m.HistoryID
			}
			result, err := e.GetSubmission(bg, id)
			observed.phase, observed.err = result.Phase, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(bg) })
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	sub, err := e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	h := importText(t, e, "synthetic audit text")
	if _, err := e.CommitContent(bg, CommitRequest{RequestID: id, LeaseID: h.LeaseID, LocalOnly: true}); err != nil {
		t.Fatal(err)
	}
	if observed.err != nil || !observed.historical {
		t.Fatalf("cue observation failed: %+v", observed)
	}
	if observed.phase != SubmissionCommitted {
		t.Errorf("ListHistory exposed the item while GetSubmission returned %s", observed.phase)
	}
	var submissionEvents int
	ctx, cancel := context.WithTimeout(bg, 75*time.Millisecond)
	defer cancel()
	for {
		ev, err := sub.Next(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == EventSubmissions {
			for _, obj := range ev.Objects {
				if obj.ID == string(id) {
					submissionEvents++
				}
			}
		}
	}
	if submissionEvents != 2 {
		t.Errorf("observed %d submission events, want admission and completion", submissionEvents)
	}
}

func TestEventObjectsAreIndependent(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	a, err := e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	h := importText(t, e, "synthetic event text")
	r, err := e.CommitContent(bg, CommitRequest{RequestID: "audit-event", LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	nextHistory := func(s *Subscription) Event {
		ctx, cancel := context.WithTimeout(bg, time.Second)
		defer cancel()
		for {
			ev, err := s.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if ev.Kind == EventHistory {
				return ev
			}
		}
	}
	first := nextHistory(a)
	first.Objects[0].ID = "modified-by-first-subscriber"
	second := nextHistory(b)
	if second.Objects[0].ID != string(r.HistoryID) {
		t.Fatal("subscriber A changed subscriber B's queued event")
	}
}

func TestReceivedSourceApplicationIsIndependent(t *testing.T) {
	a, b := pairedPair(t, nil)
	h, err := a.e.ImportContent(bg, ContentInput{
		Representations:   []RepresentationInput{rep(MimeText, "synthetic provenance text")},
		SourceApplication: &SourceApplication{Platform: "darwin", Identifier: "example.audit", Attribution: "clipboard_owner"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := submit(a.e, h)
	if err != nil {
		t.Fatal(err)
	}
	waitSend(t, a.e, id)
	prior := waitReceived(t, b.e, 1)
	if prior[0].Content.SourceApplication == nil {
		t.Fatal("sender metadata was not received")
	}
	sub, err := b.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	prior[0].Content.SourceApplication.Identifier = "changed-by-list-caller"
	snapshot := sub.Snapshot()
	if snapshot.Received[0].Content.SourceApplication.Identifier != "example.audit" {
		t.Error("ListReceived mutation changed the subscription's initial state")
	}
	snapshot.Received[0].Content.SourceApplication.Identifier = "changed-by-snapshot-caller"
	if got := state(t, b.e).Received[0].Content.SourceApplication.Identifier; got != "example.audit" {
		t.Error("Snapshot mutation changed Engine state")
	}
}

func TestFailedReceivePreservesPreviousReceipt(t *testing.T) {
	a, b := pairedPair(t, func(o *Options) {
		o.History.MaxBytes = 16
		o.Resources.MaxReceived = 1
	})
	sendText(t, a, b, "first")
	first := waitReceived(t, b.e, 1)[0].ReceiptID
	events, err := b.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = events.Close() }()
	sendText(t, a, b, strings.Repeat("x", 32))
	ctx, cancel := context.WithTimeout(bg, 150*time.Millisecond)
	defer cancel()
	for {
		ev, err := events.Next(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, obj := range ev.Objects {
			if ev.Kind == EventReceived && obj.ID == string(first) {
				t.Error("second receive failed its history quota but evicted the first receipt")
				return
			}
		}
	}
	got := received(b.e)
	if len(got) != 1 || got[0].ReceiptID != first {
		t.Fatalf("expected previous receipt, received count=%d", len(got))
	}
}

func TestResolveFileRefUsesNoHistoryLock(t *testing.T) {
	file := filepath.Join(t.TempDir(), "synthetic.bin")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	var e *Engine
	var resolverSawLock bool
	var err error
	e, err = New(bg, Options{
		DataDir: t.TempDir(),
		ResolveFileRef: func(ref string) FileSource {
			if e.hist.mu.TryLock() {
				e.hist.mu.Unlock()
			} else {
				resolverSawLock = true
			}
			return pathSource{ref}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	h, err := e.ImportContent(bg, ContentInput{Files: []FileInput{{Name: "synthetic.bin", Size: 4, Source: refSource{pathSource{file}}}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.CommitContent(bg, CommitRequest{RequestID: "audit-reference", LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetainHistoryContent(bg, r.HistoryID); err != nil {
		t.Fatal(err)
	}
	if resolverSawLock {
		t.Error("ResolveFileRef called while history lock was held")
	}
}

func TestEnrichmentWorkerStartsOnFirstTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var scheduler enrichmentScheduler
	scheduler.start(ctx)
	t.Cleanup(scheduler.stop)
	if scheduler.notify != nil || scheduler.queued != nil {
		t.Fatal("starting without work allocated the worker queue")
	}

	task := enrichTask{historyID: "history", pluginID: "preview"}
	started := make(chan enrichTask, 1)
	stopped := make(chan struct{})
	scheduler.enqueue(task, false, func(ctx context.Context, task enrichTask) {
		started <- task
		<-ctx.Done()
		close(stopped)
	})
	select {
	case got := <-started:
		if got != task {
			t.Fatalf("enrichment task = %+v, want %+v", got, task)
		}
	case <-ctx.Done():
		t.Fatal("the first task did not start the enrichment worker")
	}

	scheduler.stop()
	select {
	case <-stopped:
	default:
		t.Fatal("stop returned before the enrichment worker stopped")
	}
	if scheduler.notify != nil || scheduler.queued != nil {
		t.Fatal("stopping retained the worker queue")
	}
}

func TestSuspendDuringStartCancelsRun(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	e.enrich.mu.Lock()
	locked := true
	defer func() {
		if locked {
			e.enrich.mu.Unlock()
		}
	}()
	done := make(chan error, 1)
	go func() { done <- e.Start(bg) }()
	eventually(t, "Start opened a run context", func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.lifecycle.life == LifecycleStarting && e.lifecycle.runCtx != nil
	})
	suspended := make(chan error, 1)
	go func() { suspended <- e.SetRuntimeState(bg, RuntimeSuspended) }()
	// Suspension must wait while Start is still setting up its run.
	select {
	case err := <-suspended:
		t.Fatalf("suspension returned during startup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	e.enrich.mu.Unlock()
	locked = false
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-suspended; err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	runErr, runtime, netUp := e.lifecycle.runCtx.Err(), e.lifecycle.runtime, e.lifecycle.netUp
	e.mu.Unlock()
	if runtime != RuntimeSuspended || netUp || runErr == nil {
		t.Fatalf("runtime=%s netUp=%t run context error=%v", runtime, netUp, runErr)
	}
}

func TestExpiredApplyReceiptDoesNotRearmTimer(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.receives.items = []*receipt{{locked: true, expires: time.Now().Add(-time.Second)}}
	e.rescheduleRecvLocked()
	if e.receives.timer != nil {
		e.receives.timer.Stop()
		e.receives.timer = nil
		e.receives.items = nil
		t.Error("the expired locked receipt schedules an immediate expiry callback again")
	}
}

type publicationBackend struct {
	probe func(backendHost) (bool, *Error)
}

func (b publicationBackend) ID() PluginID        { return "example.publication" }
func (b publicationBackend) Kind() TransportKind { return TransportObjectStore }
func (b publicationBackend) Submit(_ context.Context, _ backendView, h backendHost) (bool, *Error) {
	return b.probe(h)
}

func TestSubmissionPublishesBeforeBackendStarts(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		name := "committed"
		if failCommit {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			const request = RequestID("submission-publication")
			const backendID = PluginID("example.publication")
			var e *Engine
			var backendStarted bool
			probe := func(h backendHost) (bool, *Error) {
				ctx, cancel := context.WithTimeout(bg, time.Second)
				defer cancel()
				before, err := e.ListHistory(ctx, ListHistoryRequest{})
				if err != nil || len(before.Items) != 0 {
					t.Errorf("backend preparation saw history before commit: %+v, %v", before, err)
				}
				key := targetKey{backend: backendID, kind: TargetRepository, id: "repository"}
				if err := h.Register([]targetKey{key}); err != nil {
					return false, err
				}
				backendStarted = true
				submission, err := e.GetSubmission(ctx, request)
				if err != nil || submission.Phase != SubmissionCommitted || submission.HistoryID == "" || submission.OperationID == "" {
					t.Errorf("backend started before submission publication: %+v, %v", submission, err)
					h.Report(key, TargetFailed, err)
					return true, nil
				}
				op, err := e.GetOperation(ctx, submission.OperationID)
				if err != nil || op.HistoryID != submission.HistoryID {
					t.Errorf("operation and submission disagree on history: %+v, %v", op, err)
				}
				if _, err := e.GetItem(ctx, submission.HistoryID); err != nil {
					t.Errorf("backend started before history publication: %v", err)
				}
				h.Report(key, TargetSent, nil)
				return true, nil
			}
			n := newContentNode(t, func(o *Options) {
				o.extraBackends = []syncBackend{publicationBackend{probe: probe}}
			})
			e = n.e
			start(t, n)
			if failCommit {
				db, err := sql.Open("sqlite", "file:"+filepath.Join(n.dir, "unic.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = db.Close() }()
				if _, err := db.Exec(`CREATE TRIGGER test_fail_history_insert BEFORE INSERT ON clip_items BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			content := importText(t, e, "submission publication")
			res, err := e.CommitContent(bg, CommitRequest{RequestID: request, LeaseID: content.LeaseID, BackendIDs: []PluginID{backendID}})
			if failCommit {
				if err == nil || res.Phase != SubmissionFailed || backendStarted {
					t.Fatalf("failed history commit released dispatch: %+v, %v", res, err)
				}
				if ops, err := e.ListOperations(bg); err != nil || len(ops) != 0 {
					t.Fatalf("failed commit published an operation: %+v, %v", ops, err)
				}
			} else if err != nil || res.SyncDisposition != SyncQueued || !backendStarted {
				t.Fatalf("committed submission did not release dispatch: %+v, %v", res, err)
			}
		})
	}
}

func TestSubmissionRetryPreservesHistoryAfterSendFailure(t *testing.T) {
	var starts atomic.Int32
	backend := publicationBackend{probe: func(h backendHost) (bool, *Error) {
		target := targetKey{backend: "example.publication", kind: TargetRepository, id: "repository"}
		if err := h.Register([]targetKey{target}); err != nil {
			return false, err
		}
		starts.Add(1)
		h.Report(target, TargetFailed, newErr(CodeUnavailable, "test delivery failure"))
		return true, nil
	}}
	n := newContentNode(t, func(o *Options) {
		o.extraBackends = []syncBackend{backend}
	})
	start(t, n)
	content := importText(t, n.e, "committed before send failure")
	req := CommitRequest{RequestID: "retry-after-delivery-failure", LeaseID: content.LeaseID, BackendIDs: []PluginID{backend.ID()}}
	first, err := n.e.CommitContent(bg, req)
	if err != nil || first.HistoryID == "" || first.OperationID == "" {
		t.Fatalf("commit did not return a history item and send operation: %+v %v", first, err)
	}
	failed := waitOp(t, n.e, first.OperationID, PhaseCompleted)
	if failed.Outcome != OutcomeFailed || len(failed.Targets) != 1 || failed.Targets[0].State != TargetFailed {
		t.Fatalf("expected a separate failed send: %+v", failed)
	}

	retry, err := n.e.CommitContent(bg, req)
	if err != nil || retry.HistoryID != first.HistoryID || retry.OperationID != first.OperationID {
		t.Fatalf("retry did not return the original result: %+v %v", retry, err)
	}
	if starts.Load() != 1 || historyCount(t, n.e) != 1 {
		t.Fatal("retry repeated the commit or dispatch")
	}
}
