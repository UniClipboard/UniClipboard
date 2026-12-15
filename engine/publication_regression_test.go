package engine

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

func TestSubmissionPublicationAndEvents(t *testing.T) {
	const id = "audit-commit"
	type cueObservation struct {
		historical bool
		phase      api.SubmissionPhase
		err        error
	}
	var e *Engine
	var observed cueObservation
	e, err := New(bg, Options{
		DataDir: t.TempDir(),
		OnCueMatch: func(m api.CueMatch) {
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
	if _, err := e.CommitContent(bg, api.CommitRequest{RequestID: id, LeaseID: h.LeaseID, LocalOnly: true}); err != nil {
		t.Fatal(err)
	}
	if observed.err != nil || !observed.historical {
		t.Fatalf("cue observation failed: %+v", observed)
	}
	if observed.phase != api.SubmissionCommitted {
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
		if ev.Kind == api.EventSubmissions {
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
		HostCapabilities: api.HostCapabilities{
			ReadFormats: []string{MimeText}, WriteFormats: []string{MimeText},
			Observe: api.AbilityAvailable, Apply: api.AbilityAvailable,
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
	if _, err := e.ObserveClipboard(bg, api.Observation{Epoch: "ep", Sequence: 1, Mode: api.ObserveBaseline, LeaseID: h1.LeaseID}); err != nil {
		t.Fatal(err)
	}
	_ = e.ReleaseContent(bg, h1.LeaseID)
	h2 := importText(t, e, "observed-copy")
	if _, err := e.ObserveClipboard(bg, api.Observation{Epoch: "ep", Sequence: 2, Mode: api.ObserveChange, LeaseID: h2.LeaseID}); err != nil {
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
		if ev.Kind == api.EventSubmissions {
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
	r, err := e.CommitContent(bg, api.CommitRequest{RequestID: "audit-event", LeaseID: h.LeaseID, LocalOnly: true})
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
			if ev.Kind == api.EventHistory {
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
		Representations:   []api.RepresentationInput{rep(MimeText, "synthetic provenance text")},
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
			if ev.Kind == api.EventReceived && obj.ID == string(first) {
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

type publicationBackend struct {
	probe func(delivery.DispatchReporter) (bool, *fault.Error)
}

func (b publicationBackend) ID() api.PluginID        { return "example.publication" }
func (b publicationBackend) Kind() api.TransportKind { return api.TransportObjectStore }
func (b publicationBackend) Submit(_ context.Context, _ delivery.BackendView, h delivery.DispatchReporter) (bool, *fault.Error) {
	return b.probe(h)
}

func TestSubmissionPublishesBeforeBackendStarts(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		name := "committed"
		if failCommit {
			name = "failed"
		}
		t.Run(name, func(t *testing.T) {
			const request = "submission-publication"
			const backendID = api.PluginID("example.publication")
			var e *Engine
			var backendStarted bool
			probe := func(h delivery.DispatchReporter) (bool, *fault.Error) {
				ctx, cancel := context.WithTimeout(bg, time.Second)
				defer cancel()
				before, err := e.ListHistory(ctx, ListHistoryRequest{})
				if err != nil || len(before.Items) != 0 {
					t.Errorf("backend preparation saw history before commit: %+v, %v", before, err)
				}
				key := delivery.Target{Backend: backendID, Kind: api.TargetRepository, ID: "repository"}
				if err := h.Register([]delivery.Target{key}); err != nil {
					return false, err
				}
				backendStarted = true
				submission, err := e.GetSubmission(ctx, request)
				if err != nil || submission.Phase != api.SubmissionCommitted || submission.HistoryID == "" || submission.OperationID == "" {
					t.Errorf("backend started before submission publication: %+v, %v", submission, err)
					h.Report(key, delivery.Update{State: api.TargetFailed, Cause: err})
					return true, nil
				}
				op, err := e.GetOperation(ctx, submission.OperationID)
				if err != nil || op.HistoryID != submission.HistoryID {
					t.Errorf("operation and submission disagree on history: %+v, %v", op, err)
				}
				if _, err := e.GetItem(ctx, submission.HistoryID); err != nil {
					t.Errorf("backend started before history publication: %v", err)
				}
				h.Report(key, delivery.Update{State: api.TargetSent})
				return true, nil
			}
			n := newContentNode(t, func(o *Options) {
				o.extraBackends = []delivery.Backend{publicationBackend{probe: probe}}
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
			res, err := e.CommitContent(bg, api.CommitRequest{RequestID: request, LeaseID: imported.LeaseID, BackendIDs: []api.PluginID{backendID}})
			if failCommit {
				if err == nil || res.Phase != api.SubmissionFailed || backendStarted {
					t.Fatalf("failed history commit released dispatch: %+v, %v", res, err)
				}
				if ops, err := e.ListOperations(bg); err != nil || len(ops) != 0 {
					t.Fatalf("failed commit published an operation: %+v, %v", ops, err)
				}
			} else if err != nil || res.SyncDisposition != api.SyncQueued || !backendStarted {
				t.Fatalf("committed submission did not release dispatch: %+v, %v", res, err)
			}
		})
	}
}
