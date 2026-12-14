package engine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
)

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

func TestObserveClipboardDoesNotEmitSubmissionEvents(t *testing.T) {
	e, err := New(bg, Options{
		DataDir: t.TempDir(),
		HostCapabilities: HostCapabilities{
			ReadFormats: []string{MimeText}, WriteFormats: []string{MimeText},
			Observe: AbilityAvailable, Apply: AbilityAvailable,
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
	h1 := importText(t, e, "baseline")
	if _, err := e.ObserveClipboard(bg, Observation{Epoch: "ep", Sequence: 1, Mode: ObserveBaseline, LeaseID: h1.LeaseID}); err != nil {
		t.Fatal(err)
	}
	_ = e.ReleaseContent(bg, h1.LeaseID)
	h2 := importText(t, e, "observed-copy")
	if _, err := e.ObserveClipboard(bg, Observation{Epoch: "ep", Sequence: 2, Mode: ObserveChange, LeaseID: h2.LeaseID}); err != nil {
		t.Fatal(err)
	}
	_ = e.ReleaseContent(bg, h2.LeaseID)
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
			t.Fatalf("ObserveClipboard must not emit EventSubmissions: %+v", ev)
		}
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
		SourceApplication: &content.SourceApplication{Platform: "darwin", Identifier: "example.audit", Attribution: "clipboard_owner"},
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
			if e.hist.Writer.TryLock() {
				e.hist.Writer.Unlock()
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

func TestSuspendDuringStartCancelsRun(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	releaseEnrich := e.enrich.HoldForTest()
	defer releaseEnrich()
	done := make(chan error, 1)
	go func() { done <- e.Start(bg) }()
	eventually(t, "Start opened a run context", func() bool {
		e.rt.Lock()
		defer e.rt.Unlock()
		return Lifecycle(e.rt.Phase()) == LifecycleStarting && e.rt.Run() != nil
	})
	suspended := make(chan error, 1)
	go func() { suspended <- e.SetRuntimeState(bg, RuntimeSuspended) }()
	// Suspension must wait while Start is still setting up its run.
	select {
	case err := <-suspended:
		t.Fatalf("suspension returned during startup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	releaseEnrich()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-suspended; err != nil {
		t.Fatal(err)
	}
	e.rt.Lock()
	runErr, runtime, netUp := e.rt.Run().Err(), e.rt.Mode(), e.rt.NetworkUp()
	e.rt.Unlock()
	if RuntimeState(runtime) != RuntimeSuspended || netUp || runErr == nil {
		t.Fatalf("runtime=%s netUp=%t run context error=%v", runtime, netUp, runErr)
	}
}

func TestExpiredApplyReceiptDoesNotRearmTimer(t *testing.T) {
	e, err := New(bg, Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	e.rt.Lock()
	defer e.rt.Unlock()
	rc := &receipt{Expires: time.Now().Add(-time.Second)}
	rc.ReceivedContent = receive.ReceivedContent{ApplyState: clipboard.Applying}
	e.clip.State().Begin(&clipboard.Write[clipboard.ApplyDetails]{Host: clipboard.ApplyDetails{Receipt: &clipboard.AppliedReceipt{Opaque: rc}}}, "pin-test", "", 0)
	e.recv.Inbox().Install(-1, rc)
	if e.recv.Inbox().Scheduled() {
		e.recv.Inbox().Clear()
		t.Error("the expired locked receipt schedules an immediate expiry callback again")
	}
}

type publicationBackend struct {
	probe func(delivery.DispatchReporter) (bool, *fault.Error)
}

func (b publicationBackend) ID() ids.Plugin               { return "example.publication" }
func (b publicationBackend) Kind() delivery.TransportKind { return delivery.TransportObjectStore }
func (b publicationBackend) Submit(_ context.Context, _ backendView, h delivery.DispatchReporter) (bool, *fault.Error) {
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
			probe := func(h delivery.DispatchReporter) (bool, *fault.Error) {
				ctx, cancel := context.WithTimeout(bg, time.Second)
				defer cancel()
				before, err := e.ListHistory(ctx, ListHistoryRequest{})
				if err != nil || len(before.Items) != 0 {
					t.Errorf("backend preparation saw history before commit: %+v, %v", before, err)
				}
				key := delivery.Target{Backend: ids.Plugin(backendID), Kind: delivery.TargetRepository, ID: "repository"}
				if err := h.Register([]delivery.Target{key}); err != nil {
					return false, err
				}
				backendStarted = true
				submission, err := e.GetSubmission(ctx, request)
				if err != nil || submission.Phase != SubmissionCommitted || submission.HistoryID == "" || submission.OperationID == "" {
					t.Errorf("backend started before submission publication: %+v, %v", submission, err)
					h.Report(key, delivery.Update{State: delivery.TargetFailed, Cause: err})
					return true, nil
				}
				op, err := e.GetOperation(ctx, submission.OperationID)
				if err != nil || op.HistoryID != submission.HistoryID {
					t.Errorf("operation and submission disagree on history: %+v, %v", op, err)
				}
				if _, err := e.GetItem(ctx, submission.HistoryID); err != nil {
					t.Errorf("backend started before history publication: %v", err)
				}
				h.Report(key, delivery.Update{State: delivery.TargetSent})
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
			imported := importText(t, e, "submission publication")
			res, err := e.CommitContent(bg, CommitRequest{RequestID: request, LeaseID: imported.LeaseID, BackendIDs: []PluginID{backendID}})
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
