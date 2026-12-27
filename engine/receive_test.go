package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/clip"
)

func updateSettings(t *testing.T, e *Engine, f func(*Settings)) {
	t.Helper()
	s := state(t, e).Settings
	f(&s.Value)
	if _, err := e.UpdateSettings(bg, UpdateSettingsRequest{ExpectedRevision: s.Revision, Value: s.Value}); err != nil {
		t.Fatal(err)
	}
}

// pairedPair starts two engines (b built with mutate) and pairs them.
func pairedPair(t *testing.T, mutateB func(*Options)) (a, b node) {
	t.Helper()
	a, b = newContentNode(t, nil), newContentNode(t, mutateB)
	start(t, a)
	start(t, b)
	pairTwo(t, a, b)
	return a, b
}

func sendText(t *testing.T, from, to node, s string) Operation {
	t.Helper()
	h := importText(t, from.e, s)
	defer func() { _ = from.e.ReleaseContent(bg, h.LeaseID) }()
	id := commitQueued(t, from.e, h)
	return waitSend(t, from.e, id)
}

func received(e *Engine) []api.ReceivedContent { r, _ := e.ListReceived(bg); return r }

func waitReceived(t *testing.T, e *Engine, n int) []api.ReceivedContent {
	t.Helper()
	eventually(t, "received list", func() bool { return len(received(e)) == n })
	return received(e)
}

func receiveInto(dir string) func(*Options) {
	return func(o *Options) {
		o.StoreReceivedFile = func(_ context.Context, f api.ReceivedFile) (api.PersistentFileSource, error) {
			path := filepath.Join(dir, f.Name)
			out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(out, f.Reader)
			closeErr := out.Close()
			if err != nil {
				return nil, err
			}
			return refSource{pathSource{path}}, closeErr
		}
	}
}

func TestShareIntentReceive(t *testing.T) {
	t.Run("Automatic", func(t *testing.T) {
		dir := t.TempDir()
		a, b := newContentNode(t, withHost), newContentNode(t, receiveInto(dir))
		start(t, a)
		start(t, b)
		pairTwo(t, a, b)
		host := newHost(t, a.e)
		host.must(api.ObserveBaseline, "")
		h, err := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(MimePNG, string(pngBytes(t)))}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
		result, err := a.e.ObserveClipboard(bg, api.Observation{Epoch: host.epoch, Sequence: host.seq + 1, Mode: api.ObserveChange, LeaseID: h.LeaseID})
		if err != nil || result.OperationID == "" || waitSend(t, a.e, result.OperationID).Outcome != api.OutcomeSuccess {
			t.Fatalf("clipboard sync failed: %v", err)
		}
		receipt := waitReceived(t, b.e, 1)[0]
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || receipt.SendIntent != "automatic" {
			t.Fatal("automatic clipboard image should not create a file")
		}
	})
	t.Run("TextAndFile", func(t *testing.T) {
		dir := t.TempDir()
		a, b := pairedPair(t, receiveInto(dir))
		for i, input := range []api.ContentInput{
			{Representations: []api.RepresentationInput{rep(MimeText, "shared text")}},
			{Files: []api.FileInput{fileIn("report.pdf", "file body")}},
		} {
			h, err := a.e.ImportContent(bg, input)
			if err != nil {
				t.Fatal(err)
			}
			result, err := a.e.CommitContent(clip.WithSystemShare(bg), api.CommitRequest{RequestID: api.RequestID(fmt.Sprint("share-", i)), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{selfID(b.e)}})
			_ = a.e.ReleaseContent(bg, h.LeaseID)
			if err != nil || waitSend(t, a.e, result.OperationID).Outcome != api.OutcomeSuccess {
				t.Fatalf("share failed: %v", err)
			}
			for _, receipt := range waitReceived(t, b.e, i+1) {
				if receipt.SendIntent != "share" {
					t.Fatalf("intent=%q", receipt.SendIntent)
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != i {
				t.Fatalf("unexpected file count %d", len(entries))
			}
		}
		if data, err := os.ReadFile(filepath.Join(dir, "report.pdf")); err != nil || string(data) != "file body" {
			t.Fatal("ordinary file share lost its name or bytes")
		}
	})

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	t.Run("PNG", func(t *testing.T) { checkSharedPhoto(t, MimePNG, ".png", pngBytes(t)) })
	t.Run("JPEG", func(t *testing.T) { checkSharedPhoto(t, MimeJPEG, ".jpeg", jpg.Bytes()) })
}

func checkSharedPhoto(t *testing.T, mime, extension string, img []byte) {
	t.Helper()
	dir := t.TempDir()
	a, b := pairedPair(t, receiveInto(dir))
	h, err := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(mime, string(img))}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	saved, err := a.e.CommitContent(bg, api.CommitRequest{RequestID: "save", LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, shared := range []bool{false, true} {
		req := api.SendHistoryRequest{RequestID: api.RequestID(fmt.Sprint("send-", i)), HistoryID: saved.HistoryID, DeviceIDs: []api.DeviceID{selfID(b.e)}}
		ctx := bg
		if shared {
			ctx = clip.WithSystemShare(ctx)
		}
		result, err := a.e.SendHistory(ctx, req)
		if err != nil || waitSend(t, a.e, result.OperationID).Outcome != api.OutcomeSuccess {
			t.Fatalf("send failed: %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != i {
			t.Fatalf("shared=%t: received %d files, %v", shared, len(entries), err)
		}
		if shared {
			path := filepath.Join(dir, entries[0].Name())
			data, err := os.ReadFile(path)
			if err != nil || filepath.Ext(path) != extension || !bytes.Equal(data, img) {
				t.Fatal("missing or altered original")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if _, err := a.e.SendHistory(bg, req); code(err) != api.CodeConflict {
				t.Fatal("request identity ignored share intent")
			}
		}
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	failed, err := a.e.SendHistory(clip.WithSystemShare(bg), api.SendHistoryRequest{RequestID: "storage-failure", HistoryID: saved.HistoryID, DeviceIDs: []api.DeviceID{selfID(b.e)}})
	if err != nil || waitSend(t, a.e, failed.OperationID).Outcome == api.OutcomeSuccess {
		t.Fatal("storage failure was acknowledged")
	}
	intents := map[string]int{}
	for _, r := range waitReceived(t, b.e, 2) {
		intents[r.SendIntent]++
		item, err := b.e.GetItem(bg, r.HistoryID)
		if err != nil || item.Kind != api.HistoryImage || len(r.Content.Parts) != 1 || r.Content.Parts[0].Kind != api.PartRepresentation || r.Content.Parts[0].MIME != mime || r.ApplyState != api.ApplyAvailable {
			t.Fatal("expected one pasteable image")
		}
		lease, err := b.e.RetainContent(bg, r.Content.ID)
		if err != nil || readAll(t, b.e, lease.LeaseID, r.Content.Parts[0].ID) != string(img) {
			t.Fatal("image depended on downloaded file")
		}
		_ = b.e.ReleaseContent(bg, lease.LeaseID)
	}
	if intents["share"] != 1 || intents["explicit"] != 1 {
		t.Fatalf("unexpected intents %v", intents)
	}
}

func TestReceiveBetweenEngines(t *testing.T) {
	a, b := pairedPair(t, nil)
	sub, _ := b.e.SubscribeEvents(bg)
	defer func() { _ = sub.Close() }()

	img := pngBytes(t)
	h, err := a.e.ImportContent(bg, api.ContentInput{
		Representations: []api.RepresentationInput{rep(MimeText, "héllo"), rep(MimeHTML, "<i>x</i>"),
			{MIME: MimePNG, Size: int64(len(img)), Reader: strings.NewReader(string(img))}},
		Files: []api.FileInput{fileIn("../report.txt", "file body")},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := commitQueued(t, a.e, h)
	if o := waitSend(t, a.e, id); o.Outcome != api.OutcomeSuccess {
		t.Fatalf("send = %+v", o)
	}
	rs := waitReceived(t, b.e, 1)
	r := rs[0]
	if r.PeerID != selfID(a.e) || r.ApplyState != api.ApplyAvailable || r.ExpiresAtMs <= r.ReceivedAtMs || len(r.Content.Parts) != 4 {
		t.Fatalf("received = %+v", r)
	}
	if st := state(t, b.e); len(st.Received) != 1 || st.Received[0].ReceiptID != r.ReceiptID {
		t.Fatalf("State.Received = %+v", st.Received)
	}

	lease, err := b.e.RetainContent(bg, r.Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	var file api.PartDescriptor
	for _, p := range lease.Content.Parts {
		switch p.MIME {
		case MimeText:
			if readAll(t, b.e, lease.LeaseID, p.ID) != "héllo" {
				t.Fatal("text differs")
			}
		case MimePNG:
			if readAll(t, b.e, lease.LeaseID, p.ID) != string(img) {
				t.Fatal("png differs")
			}
		}
		if p.Kind == api.PartFile {
			file = p
		}
	}
	if file.Name != "report.txt" || readAll(t, b.e, lease.LeaseID, file.ID) != "file body" {
		t.Fatalf("file = %+v", file)
	}
	path, err := b.e.LocalFilePath(bg, lease.LeaseID, file.ID)
	if err != nil || !strings.HasPrefix(path, filepath.Join(b.dir, "inbox", "file-cache")+string(filepath.Separator)) {
		t.Fatalf("LocalFilePath = %q, %v", path, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "file body" {
		t.Fatal("file on disk differs")
	}

	// A received event came through, without any content in it.
	var saw bool
	for !saw {
		ev, err := sub.Next(bg)
		if err != nil {
			t.Fatal(err)
		}
		saw = ev.Kind == api.EventReceived && len(ev.Objects) == 1 && ev.Objects[0].ID == string(r.ReceiptID)
	}
}

func TestDismissAndRetain(t *testing.T) {
	a, b := pairedPair(t, nil)
	sendText(t, a, b, "keep me")
	r := waitReceived(t, b.e, 1)[0]
	lease, _ := b.e.RetainContent(bg, r.Content.ID)

	for i := 0; i < 2; i++ { // idempotent
		if err := b.e.DismissReceived(bg, r.ReceiptID); err != nil {
			t.Fatal(err)
		}
	}
	if len(received(b.e)) != 0 {
		t.Fatal("still listed")
	}
	if readAll(t, b.e, lease.LeaseID, lease.Content.Parts[0].ID) != "keep me" {
		t.Fatal("a retained lease lost its content on dismiss")
	}
	_ = b.e.ReleaseContent(bg, lease.LeaseID)
	if stored(b.e) != 0 || liveContents(b.e) != 0 {
		t.Fatalf("content not freed: stored=%d", stored(b.e))
	}
}

func TestReceivedListIsBounded(t *testing.T) {
	a, b := pairedPair(t, func(o *Options) { o.Resources.MaxReceived = 2 })
	for _, s := range []string{"one", "two", "three"} {
		sendText(t, a, b, s)
		eventually(t, s, func() bool { return len(received(b.e)) > 0 && textOf(t, b.e, received(b.e)[0]) == s })
	}
	rs := received(b.e)
	if len(rs) != 2 || textOf(t, b.e, rs[0]) != "three" || textOf(t, b.e, rs[1]) != "two" {
		t.Fatalf("list = %d entries", len(rs))
	}
	if liveContents(b.e) != 2 {
		t.Fatalf("the evicted content was not freed: %d contents", liveContents(b.e))
	}
}

func textOf(t *testing.T, e *Engine, r api.ReceivedContent) string {
	t.Helper()
	l, err := e.RetainContent(bg, r.Content.ID)
	if err != nil {
		return ""
	}
	defer func() { _ = e.ReleaseContent(bg, l.LeaseID) }()
	for _, p := range l.Content.Parts {
		if p.MIME == MimeText {
			return readAll(t, e, l.LeaseID, p.ID)
		}
	}
	return ""
}

func TestReceivedEntriesExpire(t *testing.T) {
	a, b := pairedPair(t, func(o *Options) { o.Resources.ReceivedTTL = 400 * time.Millisecond })
	sub, _ := b.e.SubscribeEvents(bg)
	defer func() { _ = sub.Close() }()
	sendText(t, a, b, "fleeting")
	waitReceived(t, b.e, 1)
	eventually(t, "expiry", func() bool { return len(received(b.e)) == 0 })
	eventually(t, "content freed", func() bool {

		return liveContents(b.e) == 0 && stored(b.e) == 0
	})
	// The change was announced, so a UI does not have to poll for it.
	var events int
	for {
		ev, err := sub.Next(bg)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == api.EventReceived {
			if events++; events == 2 { // arrival, then expiry
				break
			}
		}
	}
}

func TestStorageIsMadeByDroppingOldEntries(t *testing.T) {
	a, b := pairedPair(t, func(o *Options) {
		o.Settings = DefaultSettings()
		o.Settings.Limits.MaxTotalBytes = 200
		o.Resources.MaxStoredBytes = 200
	})
	sub, _ := b.e.SubscribeEvents(bg)
	defer func() { _ = sub.Close() }()
	big := func(c string) string { return strings.Repeat(c, 150) }

	sendText(t, a, b, big("a"))
	waitReceived(t, b.e, 1)
	// The second does not fit next to the first, but the first is only listed:
	// it gives way.
	sendText(t, a, b, big("b"))
	eventually(t, "second replaces first", func() bool {
		rs := received(b.e)
		return len(rs) == 1 && textOf(t, b.e, rs[0]) == big("b")
	})

	// Now someone holds the newest: nothing can be dropped, so the next one is
	// refused, the connection survives and a warning is raised.
	rs := received(b.e)
	held, _ := b.e.RetainContent(bg, rs[0].Content.ID)
	sendText(t, a, b, big("c"))
	var warned bool
	for !warned {
		ev, err := sub.Next(bg)
		if err != nil {
			t.Fatal(err)
		}
		warned = ev.Kind == api.EventResourceWarning
	}
	if rs := received(b.e); len(rs) != 1 || textOf(t, b.e, rs[0]) != big("b") {
		t.Fatal("the held content must stay listed")
	}
	if stored(b.e) != 150 {
		t.Fatalf("stored = %d: the refused clip's reservation leaked", stored(b.e))
	}
	// Releasing makes room again, and the link still works.
	_ = b.e.ReleaseContent(bg, held.LeaseID)
	sendText(t, a, b, "small")
	eventually(t, "link still works", func() bool {
		rs := received(b.e)
		return len(rs) > 0 && textOf(t, b.e, rs[0]) == "small"
	})
}

func TestReceiverHonoursItsOwnSettings(t *testing.T) {
	a, b := pairedPair(t, nil)

	// Sync paused: read and dropped, connection kept.
	updateSettings(t, b.e, func(s *Settings) { s.Sync.Enabled = false })
	sendText(t, a, b, "dropped")
	time.Sleep(200 * time.Millisecond)
	if len(received(b.e)) != 0 || stored(b.e) != 0 {
		t.Fatalf("paused receiver kept content (stored %d)", stored(b.e))
	}
	updateSettings(t, b.e, func(s *Settings) {
		s.Sync.Enabled = true
		policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Text = false })(s)
	})

	// Text off: only the file of a mixed clip is kept; a text-only clip vanishes.
	h, _ := a.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, "words")}, Files: []api.FileInput{fileIn("f.bin", "file")}})
	id := commitQueued(t, a.e, h)
	waitSend(t, a.e, id)
	r := waitReceived(t, b.e, 1)[0]
	if len(r.Content.Parts) != 1 || r.Content.Parts[0].Kind != api.PartFile || stored(b.e) != 0 || b.e.cs.Cache.Bytes() != 4 {
		t.Fatalf("received = %+v stored=%d", r.Content.Parts, stored(b.e))
	}
	sendText(t, a, b, "only text")
	time.Sleep(200 * time.Millisecond)
	if len(received(b.e)) != 1 || stored(b.e) != 0 || b.e.cs.Cache.Bytes() != 4 {
		t.Fatalf("filtered-out clip was kept or leaked quota: stored=%d", stored(b.e))
	}

	// The receiver's own size limit applies too (the sender allows more).
	updateSettings(t, b.e, func(s *Settings) {
		policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Text = true })(s)
		s.Limits.MaxTotalBytes = 10
	})
	sendText(t, a, b, "this is longer than ten bytes")
	sendText(t, a, b, "short")
	eventually(t, "short one arrives", func() bool {
		rs := received(b.e)
		return len(rs) == 2 && textOf(t, b.e, rs[0]) == "short"
	})
	if len(received(b.e)) != 2 {
		t.Fatal("the over-limit clip was kept")
	}
}

func TestReceivedFilesAreRemovedWithTheirContent(t *testing.T) {
	a, b := pairedPair(t, nil)
	h, _ := a.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn("f", "bytes")}})
	id := commitQueued(t, a.e, h)
	waitSend(t, a.e, id)
	r := waitReceived(t, b.e, 1)[0]
	lease, err := b.e.RetainContent(bg, r.Content.ID)
	if err != nil {
		t.Fatal(err)
	}
	path, err := b.e.LocalFilePath(bg, lease.LeaseID, lease.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.e.DismissReceived(bg, r.ReceiptID); err != nil {
		t.Fatal(err)
	}
	item, err := b.e.GetItem(bg, r.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.e.DeleteItem(bg, api.DeleteItemRequest{ID: item.ID, ExpectedRevision: item.Revision}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "bytes" {
		t.Fatalf("active lease lost its file: %v", err)
	}
	if err := b.e.ReleaseContent(bg, lease.LeaseID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "files removed after the last owner releases them", func() bool {
		_, err := os.Stat(path)
		return os.IsNotExist(err) && b.e.cs.Cache.Bytes() == 0
	})
}

func TestCloseAndStartupClearTheReceiveDirectory(t *testing.T) {
	a, b := pairedPair(t, nil)
	h, _ := a.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn("f", "bytes")}})
	id := commitQueued(t, a.e, h)
	waitSend(t, a.e, id)
	waitReceived(t, b.e, 1)
	if err := b.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "inbox", content.ReceiveDir)); !os.IsNotExist(err) {
		t.Fatalf("Close left received files: %v", err)
	}
	// A crash leaves them behind; the next start removes them.
	if err := os.MkdirAll(filepath.Join(b.dir, "inbox", content.ReceiveDir, "clip-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	opts, _ := newOpts(t, b.dir)
	e2, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e2.Close(bg) }()
	if _, err := os.Stat(filepath.Join(b.dir, "inbox", content.ReceiveDir)); !os.IsNotExist(err) {
		t.Fatal("startup kept stale received files")
	}
}

// textOfE is textOf for callers without a *testing.T.
func textOfE(e *Engine, r api.ReceivedContent) string {
	l, err := e.RetainContent(bg, r.Content.ID)
	if err != nil {
		return ""
	}
	defer func() { _ = e.ReleaseContent(bg, l.LeaseID) }()
	for _, p := range l.Content.Parts {
		if p.MIME != MimeText {
			continue
		}
		rd, err := e.ReadContent(bg, l.LeaseID, p.ID)
		if err != nil {
			return ""
		}
		b, _ := io.ReadAll(rd)
		_ = rd.Close()
		return string(b)
	}
	return ""
}

// Several sends reuse the one connection, and a path the user paused carries
// nothing in either direction.
func TestConsecutiveSendsAndPausedPath(t *testing.T) {
	a, b := pairedPair(t, nil)
	for i := 0; i < 3; i++ {
		if o := sendText(t, a, b, fmt.Sprint("clip ", i)); o.Outcome != api.OutcomeSuccess {
			t.Fatalf("send %d = %+v", i, o)
		}
	}
	waitReceived(t, b.e, 3)

	d, err := a.e.GetDevice(bg, string(selfID(b.e)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.e.SetBindingSync(bg, api.SetBindingSyncRequest{ID: d.Bindings[0].ID, ExpectedRevision: d.Bindings[0].Revision, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	// The auth revision changes when a binding is paused. Wait for a session
	// on the new revision so this exercises a connected, paused path.
	eventually(t, "paused path reconnected", func() bool { return connected(a, b) })
	paused := sendText(t, a, b, "paused")
	if paused.Outcome != api.OutcomeFailed || len(paused.Targets) != 1 ||
		paused.Targets[0].Error == nil || paused.Targets[0].Error.Code != api.CodeSyncDisabled {
		t.Fatalf("paused peer send = %+v, want sync_disabled", paused)
	}
	if n := len(received(b.e)); n != 3 {
		t.Fatalf("received %d clips, want 3", n)
	}
}
