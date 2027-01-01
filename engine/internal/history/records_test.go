package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/store"
)

type testPathSource struct{ path string }

func (p testPathSource) Open(context.Context) (io.ReadCloser, api.FileMeta, error) {
	f, err := os.Open(p.path)
	if err != nil {
		return nil, api.FileMeta{}, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, api.FileMeta{}, err
	}
	return f, api.FileMeta{Size: info.Size(), Version: info.ModTime().UTC().Format(time.RFC3339Nano)}, nil
}

func (p testPathSource) PersistentRef() string { return p.path }

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }
func (f failingWriter) Close() error              { return nil }

func newTestRecords(t *testing.T, dir string, resolve func(string) api.FileSource) (*Records, *content.Store, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec, _, err := Open(dir, "test-inst", st, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	cs := content.NewStore("test-inst", filepath.Join(dir, "inbox"), content.NewBlobs(rec.Dir), &rec.Bytes, 64<<20, 64<<20)
	cs.SetLimit(64 << 20)
	rec.Configure(Hooks{ResolveFileRef: resolve})
	rec.AttachContent(cs)
	return rec, cs, st
}

func TestResolveFileRefUsesNoHistoryLock(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "synthetic.bin")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	var rec *Records
	var resolverSawLock bool
	rec, cs, _ := newTestRecords(t, dir, func(ref string) api.FileSource {
		if rec.Writer.TryLock() {
			rec.Writer.Unlock()
		} else {
			resolverSawLock = true
		}
		return testPathSource{ref}
	})

	h, err := cs.Import(context.Background(), api.ContentInput{
		Files: []api.FileInput{{Name: "synthetic.bin", Size: 4, Source: testPathSource{file}}},
	}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, ferr := cs.Lookup(h.LeaseID, true)
	if ferr != nil {
		t.Fatal(ferr)
	}
	defer cs.Drop(obj)
	_ = cs.Release(h.LeaseID)

	prep, ferr := rec.Prepare(context.Background(), PrepareInput{
		Object:      obj,
		ContentType: "files",
		OriginKind:  "explicit",
	})
	if ferr != nil {
		t.Fatal(ferr)
	}
	rec.Writer.Lock()
	_, ferr = rec.CommitPreparedLocked(context.Background(), Retention{Records: rec}, obj, prep, nil, false)
	rec.Writer.Unlock()
	if ferr != nil {
		t.Fatal(ferr)
	}

	loaded, ferr := rec.LoadContent(prep.Item.ID, false)
	if ferr != nil {
		t.Fatal(ferr)
	}
	cs.Drop(loaded)
	if resolverSawLock {
		t.Fatal("ResolveFileRef called while history Writer lock was held")
	}
}

func TestOrphanBlobsAreRemovedAtOpen(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := Open(dir, "test-inst", st, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(rec.Dir, "deadbeef")
	_ = st.Close()

	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(filepath.Join(dir, "unic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st2.Close() }()
	if _, _, err := Open(dir, "test-inst", st2, 64<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("unreferenced blob survived Open: err=%v", err)
	}
}

func TestExpiryFollowsWallClockAndSweep(t *testing.T) {
	base := time.Now()
	now := base
	oldNow := Now
	Now = func() time.Time { return now }
	t.Cleanup(func() { Now = oldNow })

	dir := t.TempDir()
	rec, cs, _ := newTestRecords(t, dir, nil)
	h, err := cs.Import(context.Background(), api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: "text/plain", Size: 7, Reader: strings.NewReader("expires")}},
	}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, ferr := cs.Lookup(h.LeaseID, true)
	if ferr != nil {
		t.Fatal(ferr)
	}
	defer cs.Drop(obj)
	_ = cs.Release(h.LeaseID)

	prep, ferr := rec.Prepare(context.Background(), PrepareInput{
		Object:      obj,
		ContentType: "text",
		OriginKind:  "explicit",
		ExpireAfter: time.Hour,
	})
	if ferr != nil {
		t.Fatal(ferr)
	}
	rec.Writer.Lock()
	_, ferr = rec.CommitPreparedLocked(context.Background(), Retention{Records: rec}, obj, prep, nil, false)
	rec.Writer.Unlock()
	if ferr != nil {
		t.Fatal(ferr)
	}
	itemID := prep.Item.ID

	// Set clock backward: must not expire early.
	now = base.Add(-24 * time.Hour)
	if _, ferr := rec.Get(itemID, false); ferr != nil {
		t.Fatalf("clock set back hid item: %v", ferr)
	}
	// Set clock forward: hidden immediately before sweep.
	now = base.Add(2 * time.Hour)
	if _, ferr := rec.Get(itemID, false); ferr == nil || ferr.Code != api.CodeNotFound {
		t.Fatalf("clock set forward did not hide item: %v", ferr)
	}
	expired := NewMaintainer(MaintainerConfig{Records: rec}).SweepExpired()
	if len(expired) != 1 || expired[0] != itemID {
		t.Fatalf("SweepExpired = %v, want [%s]", expired, itemID)
	}
	// Moving the clock back after sweep does not resurrect the deleted item.
	now = base
	if _, ferr := rec.Get(itemID, false); ferr == nil || ferr.Code != api.CodeNotFound {
		t.Fatalf("deleted record reappeared after clock reset: %v", ferr)
	}
}

func TestFullDiskFailsPrepareWithRetryableError(t *testing.T) {
	dir := t.TempDir()
	rec, cs, _ := newTestRecords(t, dir, nil)
	h, err := cs.Import(context.Background(), api.ContentInput{
		Files: []api.FileInput{{Name: "f.bin", Size: 7, Reader: strings.NewReader("payload")}},
	}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, ferr := cs.Lookup(h.LeaseID, true)
	if ferr != nil {
		t.Fatal(ferr)
	}
	defer cs.Drop(obj)
	_ = cs.Release(h.LeaseID)

	oldCreate := cs.CreateNewFile
	cs.CreateNewFile = func(string) (io.WriteCloser, error) { return failingWriter{syscall.ENOSPC}, nil }
	t.Cleanup(func() { cs.CreateNewFile = oldCreate })

	_, ferr = rec.Prepare(context.Background(), PrepareInput{
		Object:      obj,
		ContentType: "files",
		OriginKind:  "explicit",
	})
	if ferr == nil || ferr.Code != api.CodeResourceExhausted || !ferr.Retryable {
		t.Fatalf("Prepare on ENOSPC = %v, want retryable resource_exhausted", ferr)
	}
	if ents, err := os.ReadDir(rec.Dir); err != nil || len(ents) != 0 {
		t.Fatalf("failed Prepare left debris: ents=%d err=%v", len(ents), err)
	}
	cs.CreateNewFile = oldCreate
	prep, ferr := rec.Prepare(context.Background(), PrepareInput{
		Object:      obj,
		ContentType: "files",
		OriginKind:  "explicit",
	})
	if ferr != nil {
		t.Fatalf("Prepare after space recovered failed: %v", ferr)
	}
	rec.Writer.Lock()
	_, ferr = rec.CommitPreparedLocked(context.Background(), Retention{Records: rec}, obj, prep, nil, false)
	rec.Writer.Unlock()
	if ferr != nil || prep.Item.ID == "" {
		t.Fatalf("CommitPreparedLocked after space recovered = (%q, %v)", prep.Item.ID, ferr)
	}
}

func TestCommitPreparedDetachesLargeBlobFromHeap(t *testing.T) {
	dir := t.TempDir()
	rec, cs, _ := newTestRecords(t, dir, nil)
	payload := bytes.Repeat([]byte("img-"), (InlineMaxBytes+64<<10)/4)
	h, err := cs.Import(context.Background(), api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: "text/plain", Size: int64(len(payload)), Reader: bytes.NewReader(payload)}},
	}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, ferr := cs.Lookup(h.LeaseID, true)
	if ferr != nil {
		t.Fatal(ferr)
	}
	defer cs.Drop(obj)
	_ = cs.Release(h.LeaseID)

	prep, ferr := rec.Prepare(context.Background(), PrepareInput{
		Object:      obj,
		ContentType: "image",
		OriginKind:  "remote_device",
	})
	if ferr != nil {
		t.Fatal(ferr)
	}
	rec.Writer.Lock()
	_, ferr = rec.CommitPreparedLocked(context.Background(), Retention{Records: rec}, obj, prep, nil, true)
	rec.Writer.Unlock()
	if ferr != nil {
		t.Fatal(ferr)
	}
	if obj.Parts[0].Data != nil {
		t.Fatalf("large representation still pinned %d bytes in heap after detach", len(obj.Parts[0].Data))
	}
	if obj.Parts[0].Path == "" {
		t.Fatal("detached representation missing history blob path")
	}
	loaded, ferr := rec.LoadContent(prep.Item.ID, false)
	if ferr != nil {
		t.Fatal(ferr)
	}
	defer cs.Drop(loaded)
	if loaded.Parts[0].Data != nil || loaded.Parts[0].Path == "" {
		t.Fatalf("LoadContent eagerly loaded blob into heap: data=%d path=%q", len(loaded.Parts[0].Data), loaded.Parts[0].Path)
	}
}

func TestImageFileFallbackAfterVerification(t *testing.T) {
	rec, cs, db := newTestRecords(t, t.TempDir(), nil)
	ctx := t.Context()
	prepare := func(mime string) (*Prepared, *content.Object) {
		h, err := cs.Import(ctx, api.ContentInput{Files: []api.FileInput{{
			Name: "one.png", MIME: mime, Size: 4, Reader: strings.NewReader("data"),
		}}}, 64<<20, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		obj, failure := cs.Lookup(h.LeaseID, true)
		if failure != nil {
			t.Fatal(failure)
		}
		t.Cleanup(func() { cs.Drop(obj) })
		_ = cs.Release(h.LeaseID)
		p, failure := rec.Prepare(ctx, PrepareInput{Object: obj, ContentType: "files", OriginKind: "explicit"})
		if failure != nil {
			t.Fatal(failure)
		}
		return p, obj
	}
	// Seed two exact candidates so publication must try the newest first.
	older, _ := prepare("image/png")
	exact, _ := prepare("image/png")
	for _, row := range []*Prepared{older, exact} {
		if _, _, err := db.InsertHistory(row.Item); err != nil {
			t.Fatal(err)
		}
	}
	p, obj := prepare("image/png")
	defer p.Discard(rec.Dir)
	r := Retention{Records: rec}
	if err := r.resolve(p, Now().UnixMilli()); err != nil || p.match == nil || p.match.ID != exact.Item.ID {
		t.Fatal("did not prefer the exact image file")
	}
	part := exact.Item.Parts[0]
	if err := os.WriteFile(filepath.Join(rec.Dir, part.Blob, BlobName(part)), []byte("edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.planCommit(p, obj); err != nil || p.Item.ID != older.Item.ID {
		t.Fatal("edited payload hid the remaining verified file")
	}
}

func TestChangedPlainEchoFallsBack(t *testing.T) {
	rec, cs, _ := newTestRecords(t, t.TempDir(), nil)
	ctx := t.Context()
	h, err := cs.Import(ctx, api.ContentInput{Representations: []api.RepresentationInput{{
		MIME: "text/plain", Size: 4, Reader: strings.NewReader("edit"),
	}}}, 64<<20, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, failure := cs.Lookup(h.LeaseID, true)
	if failure != nil {
		t.Fatal(failure)
	}
	t.Cleanup(func() { cs.Drop(obj) })
	_ = cs.Release(h.LeaseID)
	p, failure := rec.Prepare(ctx, PrepareInput{Object: obj, ContentType: "text", OriginKind: "local_system",
		RichEcho: &RichEcho{ID: "peer", Plain: sha256.Sum256([]byte("data"))}})
	if failure != nil {
		t.Fatal(failure)
	}
	defer p.Discard(rec.Dir)
	if p.richID != "" {
		t.Fatal("changed final text retained the rich receipt hint")
	}
}
