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
	return commitInboxAs(t, m, name, name, request)
}

func commitInboxAs(t *testing.T, m *Engine, stored, name, request string) api.HistoryItem {
	t.Helper()
	d, err := m.files.destination()
	checkInbox(t, err)
	path := filepath.Join(d.Directory, stored)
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
	raw, err := m.stageHistoryExport(string(item.ID), false, saveByDescriptor)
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
	checkInbox(t, pruneExports(filepath.Dir(out.Directory), true))
	assertInboxFile(t, out.Directory, false)
	item = commitInbox(t, m, "data.bin", "changed")
	checkInbox(t, os.WriteFile(path, []byte("changed"), 0o600))
	if _, err := m.PrepareHistorySave(string(item.ID)); err == nil {
		t.Fatal("exported changed source")
	}
}

func TestPrivateInboxStorageLinks(t *testing.T) {
	root := tempDirReal(t)
	m := &Engine{cacheDir: filepath.Join(root, "cache")}
	m.files.inbox = filepath.Join(root, "received")
	checkInbox(t, os.Mkdir(m.cacheDir, 0o700))
	checkInbox(t, os.Mkdir(m.files.inbox, 0o700))
	src := filepath.Join(m.files.inbox, "a")
	link := filepath.Join(m.cacheDir, "b")
	other := filepath.Join(m.cacheDir, "c")
	data := []byte("identical")
	checkInbox(t, os.WriteFile(src, data, 0o600))
	checkInbox(t, os.Link(src, link))
	checkInbox(t, os.WriteFile(other, data, 0o600))
	stamp := time.Unix(1700000000, 0)
	checkInbox(t, os.Chtimes(src, stamp, stamp))
	checkInbox(t, os.Chtimes(other, stamp, stamp))
	for _, paths := range [][]string{{src, link, other}, {other, link, src}} {
		usage := make(map[string]int64)
		links := make(storageLinks)
		for _, path := range paths {
			info, err := os.Stat(path)
			checkInbox(t, err)
			m.countFile(usage, links, path, info)
		}
		n := int64(len(data))
		if usage["received_bytes"] != n || usage["cache_bytes"] != n || usage["total_bytes"] != n*2 {
			t.Fatalf("expected one inbox file and one independent cache file: %v", usage)
		}
	}
}

func inboxUsage(t *testing.T, m *Engine) map[string]int64 {
	t.Helper()
	raw, err := m.GetStorageUsage()
	checkInbox(t, err)
	var usage map[string]int64
	checkInbox(t, json.Unmarshal([]byte(raw), &usage))
	return usage
}

func TestPrivateInboxPickerSurvivesEngineClose(t *testing.T) {
	dir := tempDirReal(t)
	m := openInbox(t, dir, 100)
	item := commitInboxAs(t, m, "report (1).pdf", "report.pdf", "picker")
	drainInboxPreviews(t, m)
	path := filepath.Join(m.files.inbox, "report (1).pdf")
	original, err := os.Stat(path)
	checkInbox(t, err)
	before := inboxUsage(t, m)
	raw, err := m.stageHistoryExport(string(item.ID), false, saveByURL)
	checkInbox(t, err)
	var out struct {
		LeaseID   string `json:"lease_id"`
		Directory string
		Files     []mobileExportFile
	}
	checkInbox(t, json.Unmarshal([]byte(raw), &out))
	if len(out.Files) != 1 || out.LeaseID == "" {
		t.Fatal("missing picker input")
	}
	input := out.Files[0].Path
	if filepath.Base(input) != "report.pdf" || !inside(input, out.Directory) {
		t.Fatal("picker URL did not preserve the history name in the save directory")
	}
	staged, err := os.Stat(input)
	checkInbox(t, err)
	if !os.SameFile(original, staged) {
		t.Fatal("picker created a second payload")
	}
	during := inboxUsage(t, m)
	if during["received_bytes"] != original.Size() || during["cache_bytes"] != before["cache_bytes"] {
		t.Fatalf("picker link miscounted: received=%d cache growth=%d", during["received_bytes"], during["cache_bytes"]-before["cache_bytes"])
	}
	deleteInbox(t, m, item)
	assertInboxFile(t, path, true)
	checkInbox(t, m.Close(nil))
	assertInboxFile(t, path, false)
	// Home releases the profile before the document picker opens its URL.
	past := time.Now().Add(-2 * exportMaxAge)
	abandoned := filepath.Join(filepath.Dir(out.Directory), "save-prior-process")
	checkInbox(t, os.Mkdir(abandoned, 0o700))
	checkInbox(t, os.Chtimes(abandoned, past, past))
	checkInbox(t, os.Chtimes(out.Directory, past, past))
	m = openInbox(t, dir, 100)
	assertInboxFile(t, abandoned, false)
	checkInbox(t, m.ClearHistoryPreviews())
	data, err := os.ReadFile(input)
	checkInbox(t, err)
	if string(data) != "synthetic" {
		t.Fatal("picker lost original bytes")
	}
	pending := inboxUsage(t, m)
	checkInbox(t, os.RemoveAll(out.Directory))
	assertInboxFile(t, input, false)
	if pending["received_bytes"] != 0 || pending["cache_bytes"]-inboxUsage(t, m)["cache_bytes"] != original.Size() {
		t.Fatal("the last remaining link must count once until picker cleanup")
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
	previews := filepath.Join(m.cacheDir, "previews")
	expired := filepath.Join(m.cacheDir, "exports", "share-expired")
	checkInbox(t, os.MkdirAll(previews, 0o700))
	checkInbox(t, os.WriteFile(filepath.Join(previews, "fixture"), []byte("preview"), 0o600))
	checkInbox(t, os.MkdirAll(expired, 0o700))
	past := time.Now().Add(-2 * exportMaxAge)
	checkInbox(t, os.Chtimes(expired, past, past))
	if m.ClearHistoryPreviews() == nil {
		t.Fatal("reported cleanup of a replaced root")
	}
	assertInboxFile(t, previews, false)
	assertInboxFile(t, expired, false)
	assertInboxFile(t, path, true)
	checkInbox(t, os.Remove(path))
	checkInbox(t, os.Rename(original, path))
	checkInbox(t, m.ClearHistoryPreviews())
	assertInboxFile(t, path, false)
}
