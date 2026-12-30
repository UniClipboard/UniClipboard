package mobile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

func checkInbox(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openInbox(t *testing.T, dir string, maxItems int) *Engine {
	t.Helper()
	settings := engine.DefaultSettings()
	settings.Sync.Enabled = false
	settings.History.AutoCleanup = true
	settings.History.MaxItems = maxItems
	checkInbox(t, saveSettingsAtomic(filepath.Join(dir, mobileSettingsFilename), settings))
	cfg, err := json.Marshal(map[string]string{"data_dir": dir})
	checkInbox(t, err)
	m, err := NewEngine(string(cfg))
	checkInbox(t, err)
	t.Cleanup(func() { _ = m.Close(nil) })
	checkInbox(t, m.Start(nil))
	return m
}

func commitInbox(t *testing.T, m *Engine, name, request string) api.HistoryItem {
	t.Helper()
	d, err := m.files.destination()
	checkInbox(t, err)
	path := filepath.Join(d.Directory, name)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		checkInbox(t, os.WriteFile(path, []byte("synthetic"), 0o600))
		info, err = os.Stat(path)
	}
	checkInbox(t, err)
	source, err := d.Adopt(path, info.IsDir())
	checkInbox(t, err)
	ctx := t.Context()
	var size int64
	if !info.IsDir() {
		size = info.Size()
	}
	h, err := m.e.ImportContent(ctx, api.ContentInput{Files: []api.FileInput{{Name: name, Source: source, Size: size}}})
	checkInbox(t, err)
	var id api.HistoryID
	if info.IsDir() {
		// Keep the deferred directory source. An explicit send would freeze
		// its contents and enforce the unrelated directory send limit.
		_, err := m.e.ObserveClipboard(ctx, api.Observation{Epoch: request, Sequence: 1, Mode: api.ObserveBaseline})
		checkInbox(t, err)
		observation := api.Observation{Epoch: request, Sequence: 2, Mode: api.ObserveChange, LeaseID: h.LeaseID, CopyID: name, LocalOnly: true}
		result, err := m.e.ObserveClipboard(ctx, observation)
		checkInbox(t, err)
		// Release the input before joining the asynchronous admission.
		checkInbox(t, m.e.ReleaseContent(ctx, h.LeaseID))
		if result.Disposition == api.DispPreparing {
			result, err = m.e.ObserveClipboard(ctx, observation)
			checkInbox(t, err)
		}
		id = result.HistoryID
	} else {
		result, err := m.e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(request), LeaseID: h.LeaseID, LocalOnly: true})
		checkInbox(t, err)
		checkInbox(t, m.e.ReleaseContent(ctx, h.LeaseID))
		id = result.HistoryID
	}
	item, err := m.e.GetItem(ctx, id)
	checkInbox(t, err)
	return item
}

func deleteInbox(t *testing.T, m *Engine, item api.HistoryItem) {
	t.Helper()
	checkInbox(t, m.DeleteHistoryItem(string(item.ID), strconv.FormatUint(item.Revision, 10)))
}

// On-commit enrichment can still be reading the file after CommitContent
// returns. Suspension joins those workers without closing the profile or
// running startup cleanup. Resume before exercising the operation under test.
func drainInboxPreviews(t *testing.T, m *Engine) {
	t.Helper()
	checkInbox(t, m.e.SetRuntimeState(t.Context(), api.RuntimeSuspended))
	checkInbox(t, m.e.SetRuntimeState(t.Context(), api.RuntimeActive))
}

func assertInboxFile(t *testing.T, path string, exists bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if exists && err != nil || !exists && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected present=%v, observed present=%v", exists, err == nil)
	}
}

func TestPrivateInboxHolders(t *testing.T) {
	dir := tempDirReal(t)
	m := openInbox(t, dir, 100)
	first := commitInbox(t, m, "data.bin", "one")
	second := commitInbox(t, m, "data.bin", "two")
	if first.ID == second.ID {
		t.Fatal("need two distinct references")
	}
	path := filepath.Join(m.files.inbox, "data.bin")
	if err := m.DeleteHistoryItem(string(first.ID), "999"); err == nil {
		t.Fatal("accepted stale revision")
	}
	assertInboxFile(t, path, true)
	deleteInbox(t, m, first)
	assertInboxFile(t, path, true)
	checkInbox(t, m.Close(nil))
	m = openInbox(t, dir, 100)
	ctx := t.Context()
	lease, err := m.e.RetainHistoryContent(ctx, second.ID)
	checkInbox(t, err)
	deleteInbox(t, m, second)
	assertInboxFile(t, path, true)
	reader, err := m.e.ReadContent(ctx, lease.LeaseID, lease.Content.Parts[0].ID)
	checkInbox(t, err)
	checkInbox(t, m.e.ReleaseContent(ctx, lease.LeaseID))
	assertInboxFile(t, path, true)
	data, err := io.ReadAll(reader)
	checkInbox(t, err)
	checkInbox(t, reader.Close())
	if !bytes.Equal(data, []byte("synthetic")) {
		t.Fatal("reader lost original data")
	}
	assertInboxFile(t, path, false)
}

func TestPrivateInboxCleanup(t *testing.T) {
	dir := tempDirReal(t)
	m := openInbox(t, dir, 10)
	first := commitInbox(t, m, "old.bin", "old")
	drainInboxPreviews(t, m)
	for i := range 10 {
		commitInbox(t, m, strconv.Itoa(i)+".bin", "new-"+strconv.Itoa(i))
	}
	if _, err := m.e.GetItem(t.Context(), first.ID); err == nil {
		t.Fatal("expected policy eviction")
	}
	inbox := m.files.inbox
	assertInboxFile(t, filepath.Join(inbox, "old.bin"), false)
	folder := filepath.Join(inbox, "folder")
	checkInbox(t, os.MkdirAll(folder, 0o700))
	checkInbox(t, os.WriteFile(filepath.Join(folder, "child"), []byte("fixture"), 0o600))
	item := commitInbox(t, m, "folder", "directory")
	drainInboxPreviews(t, m)
	deleteInbox(t, m, item)
	assertInboxFile(t, folder, false)
	checkInbox(t, m.Close(nil))
	orphan := filepath.Join(inbox, "leftover")
	stage := filepath.Join(inbox, ".unic-lan-0123456789abcdef0123456789abcdef.unicpart")
	checkInbox(t, os.WriteFile(orphan, []byte("fixture"), 0o600))
	checkInbox(t, os.Mkdir(stage, 0o700))
	external := filepath.Join(dir, "external")
	checkInbox(t, os.WriteFile(external, []byte("fixture"), 0o600))
	link := filepath.Join(inbox, "link")
	linked := os.Symlink(external, link) == nil
	openInbox(t, dir, 10)
	assertInboxFile(t, orphan, false)
	assertInboxFile(t, stage, true)
	assertInboxFile(t, external, true)
	if linked {
		assertInboxFile(t, link, true)
	}
	assertInboxFile(t, filepath.Join(inbox, "9.bin"), true)
}

func TestPrivateInboxSave(t *testing.T) {
	m := openInbox(t, tempDirReal(t), 100)
	item := commitInbox(t, m, "data.bin", "save")
	drainInboxPreviews(t, m)
	path := filepath.Join(m.files.inbox, "data.bin")
	original, err := os.Stat(path)
	checkInbox(t, err)
	raw, err := m.PrepareHistorySave(string(item.ID))
	checkInbox(t, err)
	var out struct {
		LeaseID   string `json:"lease_id"`
		Directory string
		Files     []mobileExportFile
	}
	checkInbox(t, json.Unmarshal([]byte(raw), &out))
	if len(out.Files) != 1 {
		t.Fatal("missing export")
	}
	staged, err := os.Stat(out.Files[0].Path)
	checkInbox(t, err)
	if out.LeaseID == "" || out.Files[0].Path != path || !os.SameFile(original, staged) {
		t.Fatal("save staged an independent payload")
	}
	deleteInbox(t, m, item)
	assertInboxFile(t, path, true)
	past := time.Now().Add(-2 * exportMaxAge)
	checkInbox(t, os.Chtimes(out.Directory, past, past))
	checkInbox(t, m.ClearHistoryPreviews())
	input, err := os.Open(out.Files[0].Path)
	checkInbox(t, err)
	checkInbox(t, m.ReleaseContent(out.LeaseID))
	data, err := io.ReadAll(input)
	checkInbox(t, err)
	checkInbox(t, input.Close())
	checkInbox(t, m.ClearHistoryPreviews())
	assertInboxFile(t, path, false)
	if string(data) != "synthetic" {
		t.Fatal("save lost original bytes")
	}
	pruneExports(filepath.Dir(out.Directory), true)
	assertInboxFile(t, out.Directory, false)
	item = commitInbox(t, m, "data.bin", "changed")
	checkInbox(t, os.WriteFile(path, []byte("changed"), 0o600))
	if _, err := m.PrepareHistorySave(string(item.ID)); err == nil {
		t.Fatal("exported changed source")
	}
}

func TestPrivateInboxExplicitCleanup(t *testing.T) {
	m := openInbox(t, tempDirReal(t), 100)
	d, err := m.files.destination()
	checkInbox(t, err)
	orphan := filepath.Join(d.Directory, "interrupted")
	checkInbox(t, os.WriteFile(orphan, []byte("fixture"), 0o600))
	item := commitInbox(t, m, "retained.bin", "keep")
	drainInboxPreviews(t, m)
	checkInbox(t, m.ClearHistoryPreviews())
	assertInboxFile(t, orphan, false)
	path := filepath.Join(d.Directory, "retained.bin")
	assertInboxFile(t, path, true)
	// A replacement never inherits the original's deletion permission.
	original := filepath.Join(m.dataDir, "original")
	checkInbox(t, os.Rename(path, original))
	checkInbox(t, os.WriteFile(path, []byte("replacement"), 0o600))
	deleteInbox(t, m, item)
	assertInboxFile(t, path, true)
	if m.ClearHistoryPreviews() == nil {
		t.Fatal("reported cleanup of a replaced root")
	}
	checkInbox(t, os.Remove(path))
	checkInbox(t, os.Rename(original, path))
	checkInbox(t, m.ClearHistoryPreviews())
	assertInboxFile(t, path, false)
}
