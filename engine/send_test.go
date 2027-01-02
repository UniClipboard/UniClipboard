package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

// remote is a second engine, paired with the one under test, that receives
// what it sends.
type remote struct{ node }

// newLegacy starts a second engine and pairs it with a, as two users would.
func newLegacy(t *testing.T, a node) *remote {
	t.Helper()
	b := newContentNode(t, nil)
	start(t, b)
	pairTwo(t, a, b)
	return &remote{b}
}

// count is the number of clips received so far (the list is long enough here).
func (r *remote) count() int { return len(received(r.e)) }

// text is the text of the newest clip received.
func (r *remote) text() string {
	rs := received(r.e)
	if len(rs) == 0 {
		return ""
	}
	return textOfE(r.e, rs[0])
}

func senderNode(t *testing.T, mutate func(*Options)) (node, *remote) {
	t.Helper()
	n := newContentNode(t, func(o *Options) {
		o.noPersistDefault = true // these tests are about the transfer, not the history
		if mutate != nil {
			mutate(o)
		}
	})
	start(t, n)
	return n, newLegacy(t, n)
}

func importText(t *testing.T, e *Engine, s string) api.ContentHandle {
	t.Helper()
	h, err := e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, s)}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

var reqN atomic.Int64

func requireDisposition(t *testing.T, r SubmissionResult, err error, want api.SyncDisposition) {
	t.Helper()
	if err != nil || r.Phase != api.SubmissionCommitted || r.Error != nil || r.SyncError != nil || r.SyncDisposition != want || (r.OperationID != "") != (want == api.SyncQueued) {
		t.Fatalf("want committed %s, got %+v, %v", want, r, err)
	}
}

func commitQueued(t *testing.T, e *Engine, h api.ContentHandle) api.OperationID {
	t.Helper()
	r, err := commitHandle(e, h)
	requireDisposition(t, r, err, api.SyncQueued)
	return r.OperationID
}

func commitHandle(e *Engine, h api.ContentHandle) (SubmissionResult, error) {
	return e.CommitContent(bg, api.CommitRequest{RequestID: api.RequestID(fmt.Sprint("commit-", reqN.Add(1))), LeaseID: h.LeaseID})
}

func waitSend(t *testing.T, e *Engine, id api.OperationID) Operation {
	t.Helper()
	var o Operation
	eventually(t, "send to complete", func() bool {
		var err error
		if o, err = e.GetOperation(bg, id); err != nil {
			t.Fatal(err)
		}
		return o.Done()
	})
	return o
}

func TestReconnectDeviceOnlyReplacesSelectedSession(t *testing.T) {
	n, a := senderNode(t, nil)
	b := newLegacy(t, n)
	backend := n.e.deliv.PeerProcs()[0]
	id, other := string(selfID(a.e)), string(selfID(b.e))
	first, ok := backend.ActiveSession(id)
	second, otherOK := backend.ActiveSession(other)
	if !ok || !otherOK {
		t.Fatal("missing initial sessions")
	}
	d, err := n.e.GetDevice(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := n.e.ReconnectDevice(bg, id, d.Revision)
	if err != nil || updated.Revision != d.Revision+1 || updated.Trust != d.Trust || updated.Name != d.Name {
		t.Fatalf("reset changed device identity or failed: %v", err)
	}
	if _, err := n.e.ReconnectDevice(bg, id, d.Revision); code(err) != api.CodeConflict {
		t.Fatal("stale reset accepted")
	}
	eventually(t, "selected session replaced", func() bool {
		next, live := backend.ActiveSession(id)
		return live && next.Connection != first.Connection && next.Binding == first.Binding && next.BindingRevision == first.BindingRevision
	})
	if current, live := backend.ActiveSession(other); !live || current.Connection != second.Connection {
		t.Fatal("unrelated session interrupted")
	}
	body := "after reset"
	op := commitQueued(t, n.e, importText(t, n.e, body))
	if waitSend(t, n.e, op).Outcome != api.OutcomeSuccess {
		t.Fatal("send after reset failed")
	}
	eventually(t, "both peers receive", func() bool { return a.text() == body && b.text() == body })
}

func TestSendAfterPeerRename(t *testing.T) {
	n, peer := senderNode(t, nil)
	d, err := n.e.GetDevice(bg, string(selfID(peer.e)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Office", ""} {
		d, err = n.e.RenameDevice(bg, api.RenameDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "peer connected after rename", func() bool { return connected(n, peer.node) })
		before := peer.count()
		body := "after rename " + name
		op := commitQueued(t, n.e, importText(t, n.e, body))
		if result := waitSend(t, n.e, op); result.Phase != api.PhaseCompleted || result.Outcome != api.OutcomeSuccess {
			t.Fatal("send failed after rename")
		}
		eventually(t, "one matching delivery after rename", func() bool {
			return peer.count() == before+1 && peer.text() == body
		})
	}
}

func TestSubmitDeliversEverything(t *testing.T) {
	n, l := senderNode(t, nil)
	assertSubmitDeliversEverything(t, n, l)
}

func assertSubmitDeliversEverything(t *testing.T, n node, l *remote) {
	t.Helper()
	img := pngBytes(t)
	ref := filepath.Join(t.TempDir(), "ref.bin")
	refData := strings.Repeat("r", 100_000)
	if err := os.WriteFile(ref, []byte(refData), 0o600); err != nil {
		t.Fatal(err)
	}

	h, err := n.e.ImportContent(bg, api.ContentInput{
		Representations: []api.RepresentationInput{rep(MimeText, "héllo"), rep(MimeHTML, "<i>x</i>"),
			{MIME: MimePNG, Size: int64(len(img)), Reader: bytes.NewReader(img)}},
		Files: []api.FileInput{fileIn("copied.txt", "copied bytes"), {Name: "ref.bin", Size: int64(len(refData)), Source: pathSource{ref}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := commitQueued(t, n.e, h)
	o := waitSend(t, n.e, id)
	if o.Kind != api.OperationSend || o.Phase != api.PhaseCompleted || o.Outcome != api.OutcomeSuccess || len(o.Targets) != 1 || o.Targets[0].State != api.TargetSent {
		t.Fatalf("operation = %+v", o)
	}
	eventually(t, "the peer has it", func() bool { return l.count() == 1 })
	reps, files := contentOf(t, l.e, received(l.e)[0])
	if reps[MimeText] != "héllo" || reps[MimeHTML] != "<i>x</i>" || reps[MimePNG] != string(img) {
		t.Fatalf("representations differ: %d", len(reps))
	}
	if files["copied.txt"] != "copied bytes" || files["ref.bin"] != refData || len(files) != 2 {
		t.Fatalf("files differ: %v", len(files))
	}
}

func TestSubmitNeedsAnOnlineTargetAndSendsNothingLater(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	h := importText(t, n.e, "nobody home")
	noPeers, err := commitHandle(n.e, h)
	requireDisposition(t, noPeers, err, api.SyncNoTargets)
	if ops := state(t, n.e).Operations; len(ops) != 0 {
		t.Fatalf("a commit without targets left an operation: %+v", ops)
	}
	// The commit holds no transfer reference: releasing the lease frees the content.
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	eventually(t, "release after commit without targets", func() bool { return liveContents(n.e) == 0 })
	// A device that connects afterwards gets nothing.
	l := newLegacy(t, n)
	time.Sleep(200 * time.Millisecond)
	if l.count() != 0 {
		t.Fatal("old content was delivered after the fact")
	}
}

func TestSubmitValidationAndIdempotency(t *testing.T) {
	n, l := senderNode(t, nil)
	h := importText(t, n.e, "once")
	req := api.CommitRequest{RequestID: "same", LeaseID: h.LeaseID}

	if _, err := n.e.CommitContent(bg, api.CommitRequest{LeaseID: h.LeaseID}); code(err) != api.CodeInvalidArgument {
		t.Fatalf("no RequestID: %v", err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "u", LeaseID: api.LeaseID(n.e.instanceID) + "-nope"}); code(err) != api.CodeNotFound {
		t.Fatalf("unknown lease: %v", err)
	}
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "u2", LeaseID: "0000000000000000-x"}); code(err) != api.CodeResourceExpired {
		t.Fatalf("foreign lease: %v", err)
	}
	first, err := n.e.CommitContent(bg, req)
	requireDisposition(t, first, err, api.SyncQueued)
	id := first.OperationID
	waitSend(t, n.e, id)
	// The same request is answered again without sending again, even after the
	// lease is gone; a different request under the same id is a conflict.
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	if again, err := n.e.CommitContent(bg, req); err != nil || !reflect.DeepEqual(again, first) {
		t.Fatalf("repeat = %v, %v", again, err)
	}
	h2 := importText(t, n.e, "other")
	if _, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "same", LeaseID: h2.LeaseID}); code(err) != api.CodeConflict {
		t.Fatalf("reused RequestID: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if l.count() != 1 {
		t.Fatalf("the peer applied %d clips, want 1", l.count())
	}
	// Identical content may be sent again on request: explicit sends are not de-duplicated.
	h3 := importText(t, n.e, "once")
	id3 := commitQueued(t, n.e, h3)
	waitSend(t, n.e, id3)
}

func TestSubmitFollowsSyncSettings(t *testing.T) {
	n, l := senderNode(t, nil)
	two := func() api.ContentInput {
		return api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, "words")}, Files: []api.FileInput{fileIn("f.txt", "file")}}
	}
	set := func(f func(*Settings)) {
		s := state(t, n.e).Settings
		f(&s.Value)
		if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value}); err != nil {
			t.Fatal(err)
		}
	}
	// Text off: only the file goes.
	set(policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Text = false }))
	h, _ := n.e.ImportContent(bg, two())
	id := commitQueued(t, n.e, h)
	waitSend(t, n.e, id)
	eventually(t, "file arrives", func() bool { return l.count() == 1 })
	if reps, files := contentOf(t, l.e, received(l.e)[0]); len(reps) != 0 || len(files) != 1 {
		t.Fatalf("filter ignored: %d representations, %d files", len(reps), len(files))
	}
	// Nothing enabled for this content, or everything paused: local commit only.
	set(policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Files = false }))
	h, _ = n.e.ImportContent(bg, two())
	filtered, err := commitHandle(n.e, h)
	requireDisposition(t, filtered, err, api.SyncPolicyFilter)
	set(func(s *Settings) { s.Sync = api.SyncSettings{Enabled: false} })
	paused, err := commitHandle(n.e, h)
	requireDisposition(t, paused, err, api.SyncDisabled)
}

func TestLimitsAreCheckedAtSubmit(t *testing.T) {
	n, l := senderNode(t, nil)
	h, _ := n.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn("f", "0123456789")}})
	s := state(t, n.e).Settings
	s.Value.Limits.MaxFileBytes = 5
	if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value}); err != nil {
		t.Fatal(err)
	}
	r, err := commitHandle(n.e, h)
	backend := resultOf(r, api.BackendTailcat)
	if err != nil || r.Phase != api.SubmissionCommitted || r.Error != nil || r.OperationID != "" ||
		r.SyncDisposition != api.SyncFailed || r.SyncError == nil || r.SyncError.Code != api.CodeLimitExceeded ||
		backend.Disposition != api.BackendFailed || backend.Error == nil || backend.Error.Code != api.CodeLimitExceeded {
		t.Fatalf("over the limit set after import: %+v, %v", r, err)
	}
	if l.count() != 0 {
		t.Fatal("sent over the limit")
	}
}

func TestChangedSourceFailsOnlyThatSend(t *testing.T) {
	n, l := senderNode(t, nil)
	path := filepath.Join(t.TempDir(), "doc")
	if err := os.WriteFile(path, []byte("version one"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := n.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{{Name: "doc", Size: 11, Source: pathSource{path}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("VERSION TWO"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	id := commitQueued(t, n.e, h)
	o := waitSend(t, n.e, id)
	if o.Outcome != api.OutcomeFailed || o.Targets[0].Error == nil || o.Targets[0].Error.Code != api.CodeSourceChanged {
		t.Fatalf("operation = %+v", o)
	}
	if l.count() != 0 {
		t.Fatal("changed bytes were sent")
	}
	// The connection is fine and the next send works.
	id2 := commitQueued(t, n.e, importText(t, n.e, "next"))
	if o := waitSend(t, n.e, id2); o.Outcome != api.OutcomeSuccess {
		t.Fatalf("next send = %+v", o)
	}
}

// gated is a referenced file whose Open can be made to wait.
type gated struct {
	pathSource
	gate atomic.Pointer[chan struct{}]
}

func (g *gated) Open(ctx context.Context) (io.ReadCloser, api.FileMeta, error) {
	if c := g.gate.Load(); c != nil {
		select {
		case <-*c:
		case <-ctx.Done():
			return nil, api.FileMeta{}, ctx.Err()
		}
	}
	return g.pathSource.Open(ctx)
}

func gatedFile(t *testing.T, n node) (*gated, api.ContentHandle) {
	path := filepath.Join(t.TempDir(), "slow")
	if err := os.WriteFile(path, []byte("slow data"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := &gated{pathSource: pathSource{path}}
	h, err := n.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{{Name: "slow", Size: 9, Source: g}}})
	if err != nil {
		t.Fatal(err)
	}
	return g, h
}

func targetState(t *testing.T, e *Engine, id api.OperationID) api.TargetState {
	o, err := e.GetOperation(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return o.Targets[0].State
}

func TestNewerContentSupersedesAWaitingOne(t *testing.T) {
	n, l := senderNode(t, nil)
	g, slow := gatedFile(t, n)
	gate := make(chan struct{})
	g.gate.Store(&gate)

	a := commitQueued(t, n.e, slow) // blocks inside the transfer
	eventually(t, "A sending", func() bool { return targetState(t, n.e, a) == api.TargetSending })
	b := commitQueued(t, n.e, importText(t, n.e, "B")) // waits behind A
	if st := targetState(t, n.e, b); st != api.TargetQueued {
		t.Fatalf("B = %s", st)
	}
	c := commitQueued(t, n.e, importText(t, n.e, "C")) // replaces B
	eventually(t, "B superseded", func() bool { return targetState(t, n.e, b) == api.TargetSuperseded })
	ob, _ := n.e.GetOperation(bg, b)
	if ob.Phase != api.PhaseCompleted || ob.Outcome != api.OutcomeSuperseded {
		t.Fatalf("B = %+v", ob)
	}

	close(gate)
	if o := waitSend(t, n.e, a); o.Outcome != api.OutcomeSuccess {
		t.Fatalf("A = %+v", o)
	}
	if o := waitSend(t, n.e, c); o.Outcome != api.OutcomeSuccess {
		t.Fatalf("C = %+v", o)
	}
	eventually(t, "two clips applied", func() bool { return l.count() == 2 })
	if l.text() != "C" {
		t.Fatalf("the peer ended with %q, want C", l.text())
	}
}

func TestSuspendFailsWaitingAndRunningSends(t *testing.T) {
	n, l := senderNode(t, nil)
	g, slow := gatedFile(t, n)
	gate := make(chan struct{})
	g.gate.Store(&gate)

	a := commitQueued(t, n.e, slow)
	eventually(t, "A sending", func() bool { return targetState(t, n.e, a) == api.TargetSending })
	b := commitQueued(t, n.e, importText(t, n.e, "B"))

	began := time.Now()
	if err := n.e.SetRuntimeState(bg, api.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > 5*time.Second {
		t.Fatalf("suspending waited %v for a transfer stuck on the host", d) // it must cancel the transfer, not wait it out
	}
	ob := waitSend(t, n.e, b)
	if ob.Outcome != api.OutcomeFailed || ob.Targets[0].Error.Code != api.CodeSuspended {
		t.Fatalf("B = %+v", ob)
	}
	oa := waitSend(t, n.e, a)
	if oa.Outcome != api.OutcomeFailed || oa.Targets[0].Error == nil {
		t.Fatalf("A = %+v", oa)
	}
	// Resuming does not resend what failed.
	if err := n.e.SetRuntimeState(bg, api.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	eventually(t, "reconnected", func() bool {
		ds, _ := n.e.ListDevices(bg)
		return len(ds) == 1 && len(ds[0].Bindings) == 1 && ds[0].Bindings[0].Connection == api.Connected
	})
	time.Sleep(200 * time.Millisecond)
	if l.count() != 0 {
		t.Fatal("a failed send was delivered after the reconnect")
	}
}

func TestOperationHoldsContentUntilFinished(t *testing.T) {
	n, _ := senderNode(t, nil)
	g, slow := gatedFile(t, n)
	gate := make(chan struct{})
	g.gate.Store(&gate)
	a := commitQueued(t, n.e, slow)
	eventually(t, "A sending", func() bool { return targetState(t, n.e, a) == api.TargetSending })

	_ = n.e.ReleaseContent(bg, slow.LeaseID) // the caller lets go; the transfer still needs it
	if liveContents(n.e) != 1 {
		t.Fatal("content freed under a running transfer")
	}
	close(gate)
	waitSend(t, n.e, a)
	eventually(t, "content freed", func() bool {
		return liveContents(n.e) == 0
	})
}

func TestSendNeedsRunning(t *testing.T) {
	n := newContentNode(t, nil)
	h := importText(t, n.e, "x")
	if _, err := commitHandle(n.e, h); code(err) != api.CodeInvalidState {
		t.Fatalf("before Start: %v", err)
	}
	start(t, n)
	_ = n.e.SetRuntimeState(bg, api.RuntimeSuspended)
	if _, err := commitHandle(n.e, h); code(err) != api.CodeSuspended {
		t.Fatalf("suspended: %v", err)
	}
}

// contentOf reads a received clip: its representations by MIME type and its
// files by name.
func contentOf(t *testing.T, e *Engine, r api.ReceivedContent) (reps, files map[string]string) {
	t.Helper()
	l, err := e.RetainContent(bg, r.Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.ReleaseContent(bg, l.LeaseID) }()
	reps, files = map[string]string{}, map[string]string{}
	for _, p := range l.Content.Parts {
		if p.Kind == api.PartFile {
			files[p.Name] = readAll(t, e, l.LeaseID, p.ID)
		} else {
			reps[p.MIME] = readAll(t, e, l.LeaseID, p.ID)
		}
	}
	return
}

func TestCommitReportsPolicyFilteredAndKeepsFullContent(t *testing.T) {
	n, _ := senderNode(t, nil)
	s := state(t, n.e).Settings
	policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Text, p.Files = false, false })(&s.Value)
	if _, err := n.e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value}); err != nil {
		t.Fatal(err)
	}
	h, err := n.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, "words")}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "filtered", LeaseID: h.LeaseID})
	if err != nil || r.Phase != api.SubmissionCommitted || r.SyncDisposition != api.SyncPolicyFilter || r.OperationID != "" {
		t.Fatalf("%+v, %v", r, err)
	}
	// The send view is empty, but the committed content itself is untouched.
	rd, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("content lost after a filtered commit: %v", err)
	}
	_ = rd.Close()
}

// Turning sync off cancels the transfer in flight and the one waiting behind
// it; turning it on again does not resend them.
func TestSyncOffCancelsTransfersInFlight(t *testing.T) {
	n, l := senderNode(t, nil)
	g, slow := gatedFile(t, n)
	gate := make(chan struct{})
	g.gate.Store(&gate)

	a := commitQueued(t, n.e, slow)
	eventually(t, "A sending", func() bool { return targetState(t, n.e, a) == api.TargetSending })
	b := commitQueued(t, n.e, importText(t, n.e, "B"))

	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	for name, id := range map[string]api.OperationID{"A": a, "B": b} {
		o := waitSend(t, n.e, id)
		if o.Outcome != api.OutcomeFailed || o.Targets[0].Error == nil || o.Targets[0].Error.Code != api.CodeSyncDisabled {
			t.Fatalf("%s = %+v", name, o)
		}
	}
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = true })
	close(gate)
	time.Sleep(200 * time.Millisecond)
	if l.count() != 0 {
		t.Fatal("a cancelled send was delivered after sync came back")
	}
	// New work flows again.
	id := commitQueued(t, n.e, importText(t, n.e, "C"))
	if o := waitSend(t, n.e, id); o.Outcome != api.OutcomeSuccess {
		t.Fatalf("C = %+v", o)
	}
}
