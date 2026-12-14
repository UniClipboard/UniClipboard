package usecase

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

var commitLeases = map[string]content.LeaseID{}

func leaseOf(t *testing.T, _ *Node, id string) content.LeaseID { return commitLeases[id] }

func commitText(t *testing.T, e *Node, id, text string) SubmissionResult {
	t.Helper()
	h := importText(t, e, text)
	commitLeases[id] = h.LeaseID
	r, err := e.CommitContent(bg, CommitRequest{RequestID: RequestID(id), LeaseID: h.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	_ = e.ReleaseContent(bg, h.LeaseID)
	return r
}

func TestCommitPersistsHistoryWithoutTargets(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	r := commitText(t, n.e, "h1", "hello history")
	if r.HistoryID == "" || r.Phase != SubmissionCommitted || r.SyncDisposition != SyncNoTargets {
		t.Fatalf("%+v", r)
	}
	it, err := n.e.GetItem(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if it.Revision != 1 || it.Kind != HistoryText || it.Origin.Kind != OriginKindExplicit || it.TotalBytes != 13 || it.SyncState != delivery.HistorySyncNotRequested || len(it.Parts) != 1 || it.Tags == nil {
		t.Fatalf("%+v", it)
	}
	// Retry of the same request returns the same record, nothing new is stored.
	if r2, err := n.e.CommitContent(bg, CommitRequest{RequestID: "h1", LeaseID: leaseOf(t, n.e, "h1")}); err != nil || r2.HistoryID != r.HistoryID {
		t.Fatal("retry created a second record", r2, err)
	}
	h, err := n.e.RetainHistoryContent(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rd)
	_ = rd.Close()
	if string(b) != "hello history" {
		t.Fatalf("read %q", b)
	}
	if _, err := n.e.GetItem(bg, "nope"); code(err) != fault.NotFound {
		t.Fatal(err)
	}
}

func TestPersistFalseLeavesNoRecord(t *testing.T) {
	n := newContentNode(t, nil)
	n.e.setTestProcessors(newPipelineProcessor("nop", []string{pipelineCaptured}, false, func(_ context.Context, c plugin.ProcessContext) error {
		return c.SetPersist(false)
	}))
	start(t, n)
	r := commitText(t, n.e, "np", "secret")
	if r.HistoryID != "" || r.Phase != SubmissionCommitted {
		t.Fatalf("%+v", r)
	}
	page, err := n.e.ListHistory(bg, ListHistoryRequest{})
	if err != nil || len(page.Items) != 0 {
		t.Fatal(page, err)
	}
}

func TestListHistoryPagingAndCursorRules(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	for i := 0; i < 5; i++ {
		commitText(t, n.e, "p"+string(rune('a'+i)), "item "+string(rune('a'+i)))
	}
	p1, err := n.e.ListHistory(bg, ListHistoryRequest{Limit: 2})
	if err != nil || len(p1.Items) != 2 || p1.NextCursor == "" || p1.HistoryRevision != 5 {
		t.Fatalf("%+v %v", p1, err)
	}
	commitText(t, n.e, "late", "added during the walk")
	p2, err := n.e.ListHistory(bg, ListHistoryRequest{Limit: 10, Cursor: p1.NextCursor})
	if err != nil || len(p2.Items) != 3 || p2.NextCursor != "" {
		t.Fatalf("%+v %v", p2, err)
	}
	seen := map[HistoryID]bool{}
	for _, it := range append(p1.Items, p2.Items...) {
		if seen[it.ID] {
			t.Fatal("duplicate across pages")
		}
		seen[it.ID] = true
	}
	if _, err := n.e.ListHistory(bg, ListHistoryRequest{Cursor: p1.NextCursor, Filter: HistoryFilter{Kinds: []HistoryKind{HistoryImage}}}); code(err) != fault.Conflict {
		t.Fatalf("changed filter: %v", err)
	}
	if _, err := n.e.ListHistory(bg, ListHistoryRequest{Cursor: p1.NextCursor + "x"}); code(err) != fault.InvalidArgument {
		t.Fatalf("tampered: %v", err)
	}
	if _, err := n.e.ListHistory(bg, ListHistoryRequest{Limit: 500}); code(err) != fault.InvalidArgument {
		t.Fatal(err)
	}
	if _, err := n.e.ListHistory(bg, ListHistoryRequest{Filter: HistoryFilter{Kinds: []HistoryKind{"bogus"}}}); code(err) != fault.InvalidArgument {
		t.Fatal(err)
	}
	all, _ := n.e.ListHistory(bg, ListHistoryRequest{Filter: HistoryFilter{Kinds: []HistoryKind{HistoryText}}})
	if len(all.Items) != 6 {
		t.Fatalf("%d", len(all.Items))
	}
}

func TestHistorySurvivesRestartAndKeepsFiles(t *testing.T) {
	dir := t.TempDir()
	open := func() *Node {
		opts, _ := newOpts(t, dir)
		e, err := New(bg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	h, err := e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("doc.txt", "file body")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	r, err := e.CommitContent(bg, CommitRequest{RequestID: "f1", LeaseID: h.LeaseID})
	if err != nil || r.HistoryID == "" {
		t.Fatal(r, err)
	}
	_ = e.ReleaseContent(bg, h.LeaseID) // the inbox copy is gone; history owns its own
	if err := e.Close(bg); err != nil {
		t.Fatal(err)
	}
	e = open()
	defer func() { _ = e.Close(bg) }()
	it, err := e.GetItem(bg, r.HistoryID)
	if err != nil || it.Kind != HistoryFiles {
		t.Fatalf("%+v %v", it, err)
	}
	rh, err := e.RetainHistoryContent(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := e.ReadContent(bg, rh.LeaseID, rh.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rd)
	_ = rd.Close()
	if string(b) != "file body" || rh.Content.Parts[0].Name != "doc.txt" {
		t.Fatalf("%q %+v", b, rh.Content.Parts[0])
	}
}

func TestOrphanBlobsAreRemovedAtStartup(t *testing.T) {
	dir := t.TempDir()
	opts, _ := newOpts(t, dir)
	e, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	orphan := e.hist.Dir + "/deadbeef"
	_ = e.Close(bg)
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	e, err = New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("unreferenced blob survived startup")
	}
}

type refSource struct{ pathSource }

func (r refSource) PersistentRef() string { return r.path }

func TestReferencedFilesAreRememberedNotCopied(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func(resolve bool) *Node {
		opts, _ := newOpts(t, dir)
		if resolve {
			opts.ResolveFileRef = func(ref string) content.FileSource { return pathSource{ref} }
		}
		e, err := New(bg, opts)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open(true)
	h, err := e.ImportContent(bg, content.Input{Files: []content.FileInput{{Name: "big.bin", Size: 8, Source: refSource{pathSource{file}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	r, err := e.CommitContent(bg, CommitRequest{RequestID: "ref", LeaseID: h.LeaseID})
	if err != nil || r.HistoryID == "" {
		t.Fatal(r, err)
	}
	if ents, _ := os.ReadDir(e.hist.Dir); len(ents) != 0 {
		t.Fatalf("a referenced file was copied into history: %d entries", len(ents))
	}
	_ = e.Close(bg)

	read := func(e *Node) error {
		rh, err := e.RetainHistoryContent(bg, r.HistoryID)
		if err != nil {
			t.Fatal(err)
		}
		rd, err := e.ReadContent(bg, rh.LeaseID, rh.Content.Parts[0].ID)
		if err != nil {
			return err
		}
		defer func() { _ = rd.Close() }()
		b, _ := io.ReadAll(rd)
		if string(b) != "original" {
			t.Fatalf("read %q", b)
		}
		return nil
	}
	e = open(true)
	if err := read(e); err != nil {
		t.Fatal(err)
	}
	_ = e.Close(bg)

	// Without a resolver, or once the file changed, reading says source_changed.
	e = open(false)
	if err := read(e); code(err) != fault.SourceChanged {
		t.Fatalf("no resolver: %v", err)
	}
	_ = e.Close(bg)
	if err := os.WriteFile(file, []byte("CHANGED!"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Second)
	_ = os.Chtimes(file, later, later)
	e = open(true)
	defer func() { _ = e.Close(bg) }()
	rh, _ := e.RetainHistoryContent(bg, r.HistoryID)
	if _, err := e.ReadContent(bg, rh.LeaseID, rh.Content.Parts[0].ID); code(err) != fault.SourceChanged {
		t.Fatalf("changed file: %v", err)
	}
	if it, err := e.GetItem(bg, r.HistoryID); err != nil || it.TotalBytes != 8 {
		t.Fatal(it, err)
	}
}

func TestUpdateAndDeleteRules(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	sub, err := n.e.SubscribeEvents(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	r := commitText(t, n.e, "u1", "to update")
	ctx, cancel := context.WithTimeout(bg, time.Second)
	defer cancel()
	ev, err := sub.Next(ctx)
	if err != nil || ev.Kind != EventSubmissions || len(ev.Objects) != 1 || ev.Objects[0].ID != "u1" {
		t.Fatalf("submission admission event: %+v, %v", ev, err)
	}
	ev, err = sub.Next(ctx)
	if err != nil || ev.Kind != EventHistory || len(ev.Objects) != 1 || ev.Objects[0].ID != string(r.HistoryID) {
		t.Fatalf("event %+v", ev)
	}
	if st := state(t, n.e); st.HistoryRevision != 1 {
		t.Fatalf("HistoryRevision = %d", st.HistoryRevision)
	}
	tags := []string{"b", "a", "a"}
	it, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 1, Tags: &tags})
	if err != nil || it.Revision != 2 || len(it.Tags) != 2 || it.Tags[0] != "a" {
		t.Fatalf("%+v %v", it, err)
	}
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 1, Tags: &tags}); code(err) != fault.Conflict {
		t.Fatalf("stale revision: %v", err)
	}
	same := []string{"a", "b"}
	if it2, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 2, Tags: &same}); err != nil || it2.Revision != 2 {
		t.Fatalf("no-op update changed the revision: %+v %v", it2, err)
	}
	past := int64(1)
	for _, bad := range []UpdateItemRequest{
		{ID: r.HistoryID, ExpectedRevision: 2},
		{ID: r.HistoryID, ExpectedRevision: 2, ExpiresAtMs: &past},
		{ID: r.HistoryID, Tags: &tags},
	} {
		if _, err := n.e.UpdateItem(bg, bad); code(err) != fault.InvalidArgument {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	// A reader opened before the delete keeps working; new requests do not.
	h, err := n.e.RetainHistoryContent(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 1}); code(err) != fault.Conflict {
		t.Fatal(err)
	}
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.GetItem(bg, r.HistoryID); code(err) != fault.NotFound {
		t.Fatal(err)
	}
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 2}); code(err) != fault.NotFound {
		t.Fatalf("delete is not idempotent: %v", err)
	}
	if _, err := n.e.RetainHistoryContent(bg, r.HistoryID); code(err) != fault.NotFound {
		t.Fatal(err)
	}
	rd, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rd); string(b) != "to update" {
		t.Fatalf("%q", b)
	}
	_ = rd.Close()
}

func TestDeletedFileBlobSurvivesUntilReleased(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	in, err := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("keep.txt", "still here")}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := n.e.CommitContent(bg, CommitRequest{RequestID: "blob", LeaseID: in.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	_ = n.e.ReleaseContent(bg, in.LeaseID)
	h, _ := n.e.RetainHistoryContent(bg, r.HistoryID)
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	rd, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("a held blob vanished with its record: %v", err)
	}
	_ = rd.Close()
	_ = n.e.ReleaseContent(bg, h.LeaseID)
	eventually(t, "blob removed once nothing holds it", func() bool {
		ents, _ := os.ReadDir(n.e.hist.Dir)
		return len(ents) == 0
	})
}

func TestExpirySweepRemovesRecords(t *testing.T) {
	old := history.SweepEvery
	history.SweepEvery = 20 * time.Millisecond
	t.Cleanup(func() { history.SweepEvery = old })
	n := newContentNode(t, nil)
	start(t, n)
	r := commitText(t, n.e, "exp", "short lived")
	at := time.Now().Add(150 * time.Millisecond).UnixMilli()
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 1, ExpiresAtMs: &at}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "expired and hidden", func() bool {
		_, err := n.e.GetItem(bg, r.HistoryID)
		return code(err) == fault.NotFound
	})
	eventually(t, "row physically gone", func() bool {
		items, _, _, _ := n.e.st.ListHistory(store.HistoryQuery{Limit: 10})
		return len(items) == 0
	})
}

func TestHistoryEvictsOldestOverCount(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.Settings = DefaultSettings(); o.Settings.History.MaxItems = 2 })
	start(t, n)
	a := commitText(t, n.e, "e1", "one")
	commitText(t, n.e, "e2", "two")
	c := commitText(t, n.e, "e3", "three")
	if _, err := n.e.GetItem(bg, a.HistoryID); code(err) != fault.NotFound {
		t.Fatalf("oldest survived: %v", err)
	}
	if _, err := n.e.GetItem(bg, c.HistoryID); err != nil {
		t.Fatal(err)
	}
	page, _ := n.e.ListHistory(bg, ListHistoryRequest{})
	if len(page.Items) != 2 {
		t.Fatalf("%d items", len(page.Items))
	}
}

func TestBeginApplyHistoryUsesTheSharedSlot(t *testing.T) {
	n := newContentNode(t, withHost)
	start(t, n)
	hb := newHost(t, n.e)
	hb.must(ObserveBaseline, "")
	r := commitText(t, n.e, "ah1", "from history")
	req := ApplyHistoryRequest{HistoryID: r.HistoryID, ExpectedEpoch: hb.epoch, ExpectedSequence: hb.seq}

	stale := req
	stale.ExpectedSequence--
	if _, err := n.e.BeginApplyHistory(bg, stale); code(err) != fault.Conflict {
		t.Fatalf("stale observation: %v", err)
	}
	if _, err := n.e.BeginApplyHistory(bg, ApplyHistoryRequest{HistoryID: "nope", ExpectedEpoch: hb.epoch, ExpectedSequence: hb.seq}); code(err) != fault.NotFound {
		t.Fatal(err)
	}
	// Pausing sync does not matter for a local record, and does not void the ticket.
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false })
	tk, err := n.e.BeginApplyHistory(bg, req)
	if err != nil {
		t.Fatal(err)
	}
	updateSettings(t, n.e, func(s *Settings) { s.Sync.Enabled = false; s.DeviceName = "renamed" })
	if st := state(t, n.e); st.ActiveApply == nil || st.ActiveApply.Kind != ApplyKindHistory || st.ActiveApply.HistoryID != r.HistoryID {
		t.Fatalf("%+v", st.ActiveApply)
	}
	if _, err := n.e.BeginApplyHistory(bg, req); code(err) != fault.InUse {
		t.Fatalf("second apply: %v", err)
	}
	// Deleting the record mid-application leaves the ticket's content readable.
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if got := readParts(t, n.e, tk); got[content.MimeText] != "from history" {
		t.Fatalf("ticket content = %v", got)
	}
	// The write comes back marked with the token: an echo, not a new item.
	if res, err := hb.observe(ObserveChange, "from history", tk.Token); err != nil || res.Disposition != DispEcho {
		t.Fatalf("echo = %+v, %v", res, err)
	}
	back := importText(t, n.e, "from history")
	hb.seq++
	if err := n.e.ReportApplyResult(bg, ApplyResult{Token: tk.Token, Outcome: ApplyOutcomeApplied, BaselineLeaseID: back.LeaseID, Epoch: hb.epoch, Sequence: hb.seq}); err != nil {
		t.Fatal(err)
	}
	if st := state(t, n.e); st.ActiveApply != nil {
		t.Fatal("slot not freed")
	}
	if page, _ := n.e.ListHistory(bg, ListHistoryRequest{}); len(page.Items) != 0 {
		t.Fatalf("applying created history: %d items", len(page.Items))
	}
}

func TestBeginApplyHistoryNeedsHostAbility(t *testing.T) {
	n := newContentNode(t, nil) // no host abilities
	start(t, n)
	r := commitText(t, n.e, "ah2", "x")
	if _, err := n.e.BeginApplyHistory(bg, ApplyHistoryRequest{HistoryID: r.HistoryID}); code(err) != fault.Unsupported {
		t.Fatal(err)
	}
}

// ---- fault injection (history-contract §8) ----

func entries(t *testing.T, dir string) int {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(ents)
}

func TestFailedDatabaseWriteFailsTheCommitAndLeavesNoDebris(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	good := commitText(t, n.e, "keep", "earlier history")

	// Make every further insert fail from outside, as a full or broken database would.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(n.dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TRIGGER inject BEFORE INSERT ON clip_items BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	in, err := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("big.bin", "payload")}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := n.e.CommitContent(bg, CommitRequest{RequestID: "doomed", LeaseID: in.LeaseID})
	if code(err) != fault.Unavailable || r.Phase != SubmissionFailed || r.HistoryID != "" || r.OperationID != "" {
		t.Fatalf("%+v %v", r, err)
	}
	if got := entries(t, n.e.hist.Dir); got != 0 {
		t.Fatalf("%d blobs left behind by the failed commit", got)
	}
	// The failure is the cached answer for this request, and earlier history is untouched.
	if r2, err := n.e.GetSubmission(bg, "doomed"); err != nil || r2.Phase != SubmissionFailed {
		t.Fatalf("%+v %v", r2, err)
	}
	if _, err := n.e.GetItem(bg, good.HistoryID); err != nil {
		t.Fatal(err)
	}
	// Once the database works again a fresh request succeeds.
	if _, err := db.Exec(`DROP TRIGGER inject`); err != nil {
		t.Fatal(err)
	}
	if r3, err := n.e.CommitContent(bg, CommitRequest{RequestID: "retry", LeaseID: in.LeaseID}); err != nil || r3.HistoryID == "" {
		t.Fatalf("%+v %v", r3, err)
	}
}

func TestUnwritableBlobDirectoryFailsTheCommit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	n := newContentNode(t, nil)
	start(t, n)
	if err := os.Chmod(n.e.hist.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(n.e.hist.Dir, 0o700) }()
	in, _ := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("f.bin", "x")}})
	r, err := n.e.CommitContent(bg, CommitRequest{RequestID: "ro", LeaseID: in.LeaseID})
	if err == nil || r.Phase != SubmissionFailed {
		t.Fatalf("%+v %v", r, err)
	}
	if page, _ := n.e.ListHistory(bg, ListHistoryRequest{}); len(page.Items) != 0 {
		t.Fatal("a record exists although its blob could not be written")
	}
}

func TestOversizedItemIsRefusedWithoutDeletingHistory(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.History.MaxBytes = 16 })
	start(t, n)
	old := commitText(t, n.e, "small", "tiny")
	big := importText(t, n.e, "this text is longer than sixteen bytes")
	r, err := n.e.CommitContent(bg, CommitRequest{RequestID: "big", LeaseID: big.LeaseID})
	if code(err) != fault.ResourceExhausted || r.Phase != SubmissionFailed {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := n.e.GetItem(bg, old.HistoryID); err != nil {
		t.Fatalf("an oversized commit evicted older history: %v", err)
	}
}

func TestByteLimitEvictsOldestAndFreesTheirBlobs(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.History.MaxBytes = 20 })
	start(t, n)
	file := func(id, body string) SubmissionResult {
		in, _ := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn(id+".bin", body)}})
		r, err := n.e.CommitContent(bg, CommitRequest{RequestID: RequestID(id), LeaseID: in.LeaseID})
		if err != nil {
			t.Fatal(err)
		}
		_ = n.e.ReleaseContent(bg, in.LeaseID)
		return r
	}
	a := file("a", "0123456789") // 10
	b := file("b", "0123456789") // 20: fits
	c := file("c", "0123456789") // 30: the oldest must go
	if _, err := n.e.GetItem(bg, a.HistoryID); code(err) != fault.NotFound {
		t.Fatalf("oldest survived: %v", err)
	}
	for _, r := range []SubmissionResult{b, c} {
		if _, err := n.e.GetItem(bg, r.HistoryID); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "evicted blob removed", func() bool { return entries(t, n.e.hist.Dir) == 2 })
}

func TestConcurrentCommitsKeepTheLimitAndNeverDuplicate(t *testing.T) {
	n := newContentNode(t, func(o *Options) { o.Settings = DefaultSettings(); o.Settings.History.MaxItems = 5 })
	start(t, n)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h := importText(t, n.e, fmt.Sprintf("item %d", i))
			if _, err := n.e.CommitContent(bg, CommitRequest{RequestID: RequestID(fmt.Sprintf("c%d", i)), LeaseID: h.LeaseID}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	page, err := n.e.ListHistory(bg, ListHistoryRequest{Limit: 200})
	if err != nil || len(page.Items) != 5 {
		t.Fatalf("%d items, %v", len(page.Items), err)
	}
	seen := map[HistoryID]bool{}
	for _, it := range page.Items {
		if seen[it.ID] {
			t.Fatal("duplicate")
		}
		seen[it.ID] = true
	}
}

func TestHistoryInStoppedEngine(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	r := commitText(t, n.e, "s1", "survives stop")
	if err := n.e.Stop(bg); err != nil {
		t.Fatal(err)
	}
	// Reads work after Stop; changes do not; nothing times out in the background.
	if _, err := n.e.GetItem(bg, r.HistoryID); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.RetainHistoryContent(bg, r.HistoryID); err != nil {
		t.Fatal(err)
	}
	tags := []string{"x"}
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 1, Tags: &tags}); code(err) != fault.InvalidState {
		t.Fatalf("update after stop: %v", err)
	}
	if err := n.e.DeleteItem(bg, DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 1}); code(err) != fault.InvalidState {
		t.Fatalf("delete after stop: %v", err)
	}
	if _, err := n.e.BeginApplyHistory(bg, ApplyHistoryRequest{HistoryID: r.HistoryID}); code(err) != fault.InvalidState {
		t.Fatalf("apply after stop: %v", err)
	}
	if err := n.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.GetItem(bg, r.HistoryID); code(err) != fault.Closed {
		t.Fatalf("after close: %v", err)
	}
}

func TestCrashLeftoversAreCleanedAndValidHistoryKept(t *testing.T) {
	dir := t.TempDir()
	opts, _ := newOpts(t, dir)
	e, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(bg); err != nil {
		t.Fatal(err)
	}
	in, _ := e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("keep.bin", "keep me")}})
	r, err := e.CommitContent(bg, CommitRequest{RequestID: "k", LeaseID: in.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	histDir := e.hist.Dir
	_ = e.Close(bg)
	// A crash mid-commit leaves a half-written temporary directory and an unreferenced blob.
	_ = os.MkdirAll(filepath.Join(histDir, "tmp-abc"), 0o700)
	_ = os.WriteFile(filepath.Join(histDir, "tmp-abc", "data"), []byte("half"), 0o600)
	_ = os.MkdirAll(filepath.Join(histDir, "ffff"), 0o700)
	e, err = New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(bg) }()
	if got := entries(t, histDir); got != 1 {
		t.Fatalf("%d entries after cleanup, want only the referenced blob", got)
	}
	h, err := e.RetainHistoryContent(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rd); string(b) != "keep me" {
		t.Fatalf("%q", b)
	}
	_ = rd.Close()
}

// ---- shared storage budget, slot reservation, clock, full disk ----

func smallBudget(max int64) func(*Options) {
	return func(o *Options) {
		o.Resources.MaxStoredBytes = max
		o.Settings = DefaultSettings()
		o.Settings.Limits = Limits{MaxFileBytes: max, MaxTotalBytes: max}
		o.History.MaxBytes = max
	}
}

func TestHistoryAndLiveContentShareOneBudget(t *testing.T) {
	n := newContentNode(t, smallBudget(100))
	start(t, n)
	big := func(c byte, n int) string { return string(bytes.Repeat([]byte{c}, n)) }
	h1 := commitText(t, n.e, "h1", big('a', 60)) // history now stores 60 bytes
	// A 40-byte import fits next to it; committing it needs 60+40 = 100.
	in := importText(t, n.e, big('b', 40))
	r2, err := n.e.CommitContent(bg, CommitRequest{RequestID: "h2", LeaseID: in.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.GetItem(bg, h1.HistoryID); err != nil {
		t.Fatalf("both fit exactly; nothing should have been evicted: %v", err)
	}
	// Another import of 50 does not fit beside 100 stored bytes of history:
	// the oldest history item gives way instead of the import failing.
	_ = n.e.ReleaseContent(bg, in.LeaseID)
	in3, err := n.e.ImportContent(bg, content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, big('c', 50))}})
	if err != nil {
		t.Fatalf("history must make room for live content: %v", err)
	}
	if _, err := n.e.GetItem(bg, h1.HistoryID); code(err) != fault.NotFound {
		t.Fatalf("the oldest item should have been evicted: %v", err)
	}
	if _, err := n.e.GetItem(bg, r2.HistoryID); err != nil {
		t.Fatalf("the newer item must survive: %v", err)
	}
	// Committing it evicts what is needed so that live content plus history stay in budget.
	r3, err := n.e.CommitContent(bg, CommitRequest{RequestID: "h3", LeaseID: in3.LeaseID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.GetItem(bg, r3.HistoryID); err != nil {
		t.Fatal(err)
	}
	// While the host still holds its lease the source and the copy both exist;
	// once it lets go only the record remains.
	_ = n.e.ReleaseContent(bg, in3.LeaseID)
	if got := n.e.hist.Bytes.Load() + stored(n.e); got > 100 {
		t.Fatalf("budget overrun: %d", got)
	}
}

func TestFilesKeptByReferenceCostNoBudget(t *testing.T) {
	n := newContentNode(t, smallBudget(100))
	start(t, n)
	file := filepath.Join(t.TempDir(), "huge.bin")
	_ = os.WriteFile(file, make([]byte, 90), 0o600)
	in, err := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{{Name: "huge.bin", Size: 90, Source: refSource{pathSource{file}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.e.CommitContent(bg, CommitRequest{RequestID: "ref", LeaseID: in.LeaseID}); err != nil {
		t.Fatal(err)
	}
	if n.e.hist.Bytes.Load() != 0 {
		t.Fatalf("a referenced file was charged to history: %d", n.e.hist.Bytes.Load())
	}
}

func TestFullReceivedListIsNoticedBeforeAnythingIsStored(t *testing.T) {
	n := dedupNode(t, func(o *Options) {
		o.Resources.MaxReceived = 1
		o.HostCapabilities = HostCapabilities{
			ReadFormats: []string{content.MimeText}, WriteFormats: []string{content.MimeText},
			Observe: AbilityAvailable, Apply: AbilityAvailable,
		}
	})
	if !receiveVia(n.e, clipReq("test.a", "t1", "h", "first"), "first") {
		t.Fatal("first")
	}
	recs, err := n.e.ListReceived(bg)
	if err != nil || len(recs) != 1 {
		t.Fatalf("ListReceived: %+v %v", recs, err)
	}
	ticket, err := n.e.BeginApply(bg, ApplyRequest{ReceiptID: recs[0].ReceiptID})
	if err != nil {
		t.Fatalf("BeginApply: %v", err)
	}
	if !receiveVia(n.e, clipReq("test.a", "t2", "h", "second"), "second") {
		t.Fatal("admission happens before the list is consulted")
	}
	if historyCount(t, n.e) != 1 || receivedCount(t, n.e) != 1 {
		t.Fatalf("history=%d received=%d: a receive that cannot be listed must leave no record", historyCount(t, n.e), receivedCount(t, n.e))
	}
	if stored(n.e) != 5 {
		t.Fatalf("storage = %d, the dropped clip leaked its reservation", stored(n.e))
	}
	if err := n.e.ReportApplyResult(bg, ApplyResult{Token: ticket.Token, Outcome: ApplyDeferred}); err != nil {
		t.Fatalf("ReportApplyResult: %v", err)
	}
	_ = n.e.ReleaseContent(bg, ticket.LeaseID)
	if !receiveVia(n.e, clipReq("test.a", "t2", "h", "second"), "second") || historyCount(t, n.e) != 2 {
		t.Fatal("the dropped transfer was wrongly remembered as done")
	}
}

func TestExpiryFollowsTheWallClock(t *testing.T) {
	base := time.Now()
	now := base
	history.Now = func() time.Time { return now }
	t.Cleanup(func() { history.Now = time.Now })
	n := newContentNode(t, nil)
	start(t, n)
	a := commitText(t, n.e, "ca", "expires")
	exp := base.Add(time.Hour).UnixMilli()
	if _, err := n.e.UpdateItem(bg, UpdateItemRequest{ID: a.HistoryID, ExpectedRevision: 1, ExpiresAtMs: &exp}); err != nil {
		t.Fatal(err)
	}
	// Set the clock back: nothing expires early.
	now = base.Add(-24 * time.Hour)
	if _, err := n.e.GetItem(bg, a.HistoryID); err != nil {
		t.Fatalf("a clock set back must not hide it: %v", err)
	}
	// Set it forward: hidden at once, before any sweep.
	now = base.Add(2 * time.Hour)
	if _, err := n.e.GetItem(bg, a.HistoryID); code(err) != fault.NotFound {
		t.Fatalf("a clock set forward hides it: %v", err)
	}
	if page, _ := n.e.ListHistory(bg, ListHistoryRequest{}); len(page.Items) != 0 {
		t.Fatal("listed although expired")
	}
	if ids := n.e.sweepHistory(); len(ids) != 1 {
		t.Fatalf("sweep removed %d", len(ids))
	}
	// A deleted record does not come back when the clock returns.
	now = base
	if _, err := n.e.GetItem(bg, a.HistoryID); code(err) != fault.NotFound {
		t.Fatalf("a deleted record reappeared: %v", err)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }
func (f failingWriter) Close() error              { return nil }

func TestFullDiskFailsTheCommitWithARetryableError(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)
	in, err := n.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("f.bin", "payload")}})
	if err != nil {
		t.Fatal(err)
	}
	old := n.e.cs.CreateNewFile
	n.e.cs.CreateNewFile = func(string) (io.WriteCloser, error) { return failingWriter{syscall.ENOSPC}, nil }
	t.Cleanup(func() { n.e.cs.CreateNewFile = old })
	r, err := n.e.CommitContent(bg, CommitRequest{RequestID: "full", LeaseID: in.LeaseID})
	var ee *fault.Error
	if !errors.As(err, &ee) || ee.Code != fault.ResourceExhausted || !ee.Retryable || r.Phase != SubmissionFailed {
		t.Fatalf("%+v %v", r, err)
	}
	if entries(t, n.e.hist.Dir) != 0 || historyCount(t, n.e) != 0 {
		t.Fatal("a failed write left debris or a record")
	}
	n.e.cs.CreateNewFile = old
	if r2, err := n.e.CommitContent(bg, CommitRequest{RequestID: "again", LeaseID: in.LeaseID}); err != nil || r2.HistoryID == "" {
		t.Fatalf("once space is back a new request works: %+v %v", r2, err)
	}
}

func TestNewOpensEarlyV2DatabaseWithLegacyClipItemsColumns(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "unic.db")
	raw, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Minimal Nov 8 v2 database with source_app (no source_application, no sync_allowed)
	// and no channels table, at user_version = 1.
	nowMs := time.Now().UnixMilli()
	_, err = raw.Exec(`
PRAGMA foreign_keys = ON;
CREATE TABLE history_state (id INTEGER PRIMARY KEY CHECK (id = 1), revision INTEGER NOT NULL);
INSERT INTO history_state (id, revision) VALUES (1, 1);
CREATE TABLE clip_items (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, revision INTEGER NOT NULL,
  kind TEXT NOT NULL, origin_kind TEXT NOT NULL, device_id TEXT NOT NULL DEFAULT '',
  plugin_id TEXT NOT NULL DEFAULT '', source_app TEXT NOT NULL DEFAULT '',
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL DEFAULT 0,
  sync_state TEXT NOT NULL DEFAULT 'not_requested', total_bytes INTEGER NOT NULL
);
CREATE TABLE clip_item_parts (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  ord INTEGER NOT NULL, kind TEXT NOT NULL, mime TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL, inline BLOB,
  blob TEXT NOT NULL DEFAULT '', ref TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (item_seq, ord)
);
CREATE TABLE clip_tags (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  tag TEXT NOT NULL, PRIMARY KEY (item_seq, tag)
) WITHOUT ROWID;
CREATE TABLE clip_item_sync (
  item_seq INTEGER NOT NULL REFERENCES clip_items (seq) ON DELETE CASCADE,
  backend_id TEXT NOT NULL, state TEXT NOT NULL, disposition TEXT NOT NULL DEFAULT '',
  error_code TEXT NOT NULL DEFAULT '', PRIMARY KEY (item_seq, backend_id)
) WITHOUT ROWID;
CREATE TABLE sync_dedup (
  source TEXT NOT NULL, transfer_id TEXT NOT NULL, view_hash TEXT NOT NULL,
  created_ms INTEGER NOT NULL, PRIMARY KEY (source, transfer_id, view_hash)
) WITHOUT ROWID;
CREATE TABLE devices (
  id TEXT PRIMARY KEY, public_key BLOB NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '',
  reported_name TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL, revision INTEGER NOT NULL,
  created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE device_bindings (
  id TEXT PRIMARY KEY, device_id TEXT NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
  instance_id TEXT NOT NULL, remote_context BLOB NOT NULL DEFAULT x'',
  state TEXT NOT NULL, sync_enabled INTEGER NOT NULL DEFAULT 1,
  revision INTEGER NOT NULL, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
  last_active_ms INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
  endpoint BLOB NOT NULL DEFAULT x'', ticket INTEGER NOT NULL DEFAULT 0,
  UNIQUE (device_id, instance_id)
) WITHOUT ROWID;
INSERT INTO clip_items(id,revision,kind,origin_kind,source_app,created_ms,updated_ms,total_bytes) VALUES('legacy-1',1,'text','local_system','Terminal',?,?,5);
INSERT INTO clip_item_parts(item_seq,ord,kind,mime,size,inline) VALUES(1,0,'rep','text/plain',5,CAST('hello' AS BLOB));
PRAGMA user_version = 1;
`, nowMs, nowMs)
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	e, err := New(bg, Options{DataDir: dir})
	if err != nil {
		t.Fatalf("New on early v2 database failed: %v", err)
	}
	defer func() { _ = e.Close(bg) }()

	it, err := e.GetItem(bg, "legacy-1")
	if err != nil || it.ID != "legacy-1" {
		t.Fatalf("GetItem(legacy-1) = %+v, %v", it, err)
	}
	if _, err := e.ListPeers(bg); err != nil {
		t.Fatalf("ListPeers after opening early v2 db: %v", err)
	}
	res, err := e.SearchHistory(bg, HistorySearchRequest{Query: HistorySearchQuery{TextTerms: []string{"hello"}}, Limit: 10})
	if err != nil || len(res.Hits) != 1 || res.Hits[0].Item.ID != "legacy-1" {
		t.Fatalf("SearchHistory(hello) = %+v, %v", res, err)
	}
}
