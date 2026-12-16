package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/history"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
)

func largeSyntheticPNG(t *testing.T, minBytes int) []byte {
	t.Helper()
	// Use a non-uniform pattern so PNG compression keeps the payload > history.InlineMaxBytes.
	w, h := 640, 640
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var state uint32 = 0x12345678
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			img.SetRGBA(x, y, color.RGBA{
				R: byte(state),
				G: byte(state >> 8),
				B: byte(state >> 16),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if buf.Len() <= minBytes {
		t.Fatalf("synthetic PNG too small: %d <= %d", buf.Len(), minBytes)
	}
	return buf.Bytes()
}

func TestHistoryImageBlobOnDemandReadDeleteCancelResend(t *testing.T) {
	n := newContentNode(t, nil)
	start(t, n)

	pngBytes := largeSyntheticPNG(t, history.InlineMaxBytes+64<<10)

	in, err := n.e.ImportContent(bg, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimePNG, Size: int64(len(pngBytes)), Reader: bytes.NewReader(pngBytes)}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	origObj, oerr := n.e.cs.Lookup(in.LeaseID, false)
	if oerr != nil {
		t.Fatalf("contentOf(import): %v", oerr)
	}
	origKey := content.Key(origObj)

	committed, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "big-img-1", LeaseID: in.LeaseID})
	if err != nil {
		t.Fatalf("CommitContent: %v", err)
	}
	if err := n.e.ReleaseContent(bg, in.LeaseID); err != nil {
		t.Fatalf("ReleaseContent(import): %v", err)
	}

	// 1. Retaining the history image must not load the blob into p.data.
	h, err := n.e.RetainHistoryContent(bg, committed.HistoryID)
	if err != nil {
		t.Fatalf("RetainHistoryContent: %v", err)
	}
	obj, oerr := n.e.cs.Lookup(h.LeaseID, false)
	if oerr != nil {
		t.Fatalf("contentOf(history): %v", oerr)
	}
	if len(obj.Parts) != 1 {
		t.Fatalf("parts = %d, want 1", len(obj.Parts))
	}
	p := obj.Parts[0]
	if p.Data != nil {
		t.Fatalf("history blob part eagerly loaded %d bytes into heap", len(p.Data))
	}
	if p.Path == "" {
		t.Fatal("history blob part missing disk path")
	}
	blobDir := filepath.Dir(p.Path)

	// LocalFilePath must still reject non-file representations.
	if _, err := n.e.LocalFilePath(bg, h.LeaseID, h.Content.Parts[0].ID); code(err) != api.CodeUnsupported {
		t.Fatalf("LocalFilePath on image part = %v, want CodeUnsupported", err)
	}

	// contentKey and buildSendSet must match the original in-memory content hash.
	if gotKey := content.Key(obj); gotKey != origKey {
		t.Fatalf("contentKey mismatch: disk-backed=%s, in-memory=%s", gotKey, origKey)
	}
	set := delivery.ContentParts(obj).Select(syncpolicy.DefaultBackendPolicy(), true)
	if set.Hash != origKey {
		t.Fatalf("buildSendSet hash mismatch: got=%s, want=%s", set.Hash, origKey)
	}

	// 2. Cancelled context passed to ReadContent fails with CodeCancelled.
	cctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := n.e.ReadContent(cctx, h.LeaseID, h.Content.Parts[0].ID); code(err) != api.CodeCancelled {
		t.Fatalf("ReadContent with cancelled ctx = %v, want CodeCancelled", err)
	}

	// 3. Open two readers: one reads to completion after deletion, one is closed early (cancelled mid-read).
	rdFull, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("ReadContent(full): %v", err)
	}
	rdEarly, err := n.e.ReadContent(bg, h.LeaseID, h.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("ReadContent(early): %v", err)
	}

	// Read a small prefix from both readers before deleting history and releasing the lease.
	prefix := make([]byte, 4096)
	if _, err := io.ReadFull(rdFull, prefix); err != nil {
		t.Fatalf("ReadFull(prefix): %v", err)
	}
	if !bytes.Equal(prefix, pngBytes[:len(prefix)]) {
		t.Fatal("prefix bytes mismatch")
	}
	earlyBuf := make([]byte, 1024)
	if _, err := io.ReadFull(rdEarly, earlyBuf); err != nil {
		t.Fatalf("ReadFull(early): %v", err)
	}

	// Release the lease and delete the history item while readers are still active.
	if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
		t.Fatalf("ReleaseContent(history): %v", err)
	}
	if err := n.e.DeleteItem(bg, api.DeleteItemRequest{ID: committed.HistoryID, ExpectedRevision: 1}); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}

	// Blob directory must stay alive while readers hold references.
	if _, err := os.Stat(blobDir); err != nil {
		t.Fatalf("blob removed while readers still active: %v", err)
	}

	// Close early reader mid-stream: blob must still stay alive for rdFull.
	if err := rdEarly.Close(); err != nil {
		t.Fatalf("rdEarly.Close: %v", err)
	}
	if _, err := os.Stat(blobDir); err != nil {
		t.Fatalf("blob removed while rdFull still active: %v", err)
	}

	// Finish reading the rest of the image from rdFull.
	rest, err := io.ReadAll(rdFull)
	if err != nil {
		t.Fatalf("ReadAll(rest): %v", err)
	}
	got := append(prefix, rest...)
	if !bytes.Equal(got, pngBytes) {
		t.Fatalf("streamed image bytes mismatch: got %d bytes, want %d", len(got), len(pngBytes))
	}
	if err := rdFull.Close(); err != nil {
		t.Fatalf("rdFull.Close: %v", err)
	}

	// After the last reader closes, the doomed blob must be removed from disk.
	if _, err := os.Stat(blobDir); !os.IsNotExist(err) {
		t.Fatalf("doomed blob still exists after all readers closed: err=%v", err)
	}

	// 4. Re-sending a disk-backed history image via RetainHistoryForSend + CommitContent works.
	in2, err := n.e.ImportContent(bg, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimePNG, Size: int64(len(pngBytes)), Reader: bytes.NewReader(pngBytes)}},
	})
	if err != nil {
		t.Fatalf("ImportContent(2): %v", err)
	}
	c2, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "big-img-2", LeaseID: in2.LeaseID})
	if err != nil {
		t.Fatalf("CommitContent(2): %v", err)
	}
	_ = n.e.ReleaseContent(bg, in2.LeaseID)

	sendLease, err := n.e.RetainHistoryForSend(bg, c2.HistoryID)
	if err != nil {
		t.Fatalf("RetainHistoryForSend: %v", err)
	}
	defer func() { _ = n.e.ReleaseContent(bg, sendLease.LeaseID) }()
	resent, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "big-img-resend", LeaseID: sendLease.LeaseID})
	if err != nil {
		t.Fatalf("CommitContent(resend): %v", err)
	}
	if resent.HistoryID == "" {
		t.Fatal("resent HistoryID is empty")
	}
	rh, err := n.e.RetainHistoryContent(bg, resent.HistoryID)
	if err != nil {
		t.Fatalf("RetainHistoryContent(resent): %v", err)
	}
	defer func() { _ = n.e.ReleaseContent(bg, rh.LeaseID) }()
	rrd, err := n.e.ReadContent(bg, rh.LeaseID, rh.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("ReadContent(resent): %v", err)
	}
	defer func() { _ = rrd.Close() }()
	resentBytes, err := io.ReadAll(rrd)
	if err != nil {
		t.Fatalf("ReadAll(resent): %v", err)
	}
	if !bytes.Equal(resentBytes, pngBytes) {
		t.Fatalf("resent image bytes mismatch: got %d, want %d", len(resentBytes), len(pngBytes))
	}
}

func TestReceivedImageDetachesBlobFromHeap(t *testing.T) {
	a, b := pairedPair(t, nil)

	pngBytes := largeSyntheticPNG(t, history.InlineMaxBytes+64<<10)
	in, err := a.e.ImportContent(bg, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimePNG, Size: int64(len(pngBytes)), Reader: bytes.NewReader(pngBytes)}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	if _, err := a.e.CommitContent(bg, api.CommitRequest{RequestID: "send-big-img", LeaseID: in.LeaseID}); err != nil {
		t.Fatalf("CommitContent: %v", err)
	}
	_ = a.e.ReleaseContent(bg, in.LeaseID)

	var got api.ReceivedContent
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		list, err := b.e.ListReceived(bg)
		if err == nil && len(list) > 0 {
			got = list[0]
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got.ReceiptID == "" {
		t.Fatal("timed out waiting for receiver to get big image")
	}

	// The received entry in b.e.recv must be backed by the persisted history blob, not pinned in p.data.
	b.e.rt.Lock()
	items := b.e.recv.Inbox().Items()
	if len(items) != 1 || len(items[0].ContentObj.Parts) != 1 {
		b.e.rt.Unlock()
		t.Fatalf("unexpected recv state: len=%d", len(items))
	}
	rp := items[0].ContentObj.Parts[0]
	if rp.Data != nil {
		b.e.rt.Unlock()
		t.Fatalf("received image part still pinned %d bytes in heap", len(rp.Data))
	}
	if rp.Path == "" {
		b.e.rt.Unlock()
		t.Fatal("received image part missing history blob path")
	}
	blobDir := filepath.Dir(rp.Path)
	b.e.rt.Unlock()

	// Deleting the history item while the receipt is still in e.recv must keep the blob readable.
	if err := b.e.DeleteItem(bg, api.DeleteItemRequest{ID: got.HistoryID, ExpectedRevision: 1}); err != nil {
		t.Fatalf("DeleteItem(received history): %v", err)
	}
	rh, err := b.e.RetainContent(bg, got.Content.ID)
	if err != nil {
		t.Fatalf("RetainContent(received): %v", err)
	}
	rd, err := b.e.ReadContent(bg, rh.LeaseID, rh.Content.Parts[0].ID)
	if err != nil {
		t.Fatalf("ReadContent(received): %v", err)
	}
	readBytes, err := io.ReadAll(rd)
	if err != nil {
		t.Fatalf("ReadAll(received): %v", err)
	}
	_ = rd.Close()
	_ = b.e.ReleaseContent(bg, rh.LeaseID)
	if !bytes.Equal(readBytes, pngBytes) {
		t.Fatalf("received image bytes mismatch: got %d, want %d", len(readBytes), len(pngBytes))
	}

	// Dismissing the receipt releases the last blob holder and removes the doomed blob from disk.
	if err := b.e.DismissReceived(bg, got.ReceiptID); err != nil {
		t.Fatalf("DismissReceived: %v", err)
	}
	if _, err := os.Stat(blobDir); !os.IsNotExist(err) {
		t.Fatalf("doomed blob still exists after DismissReceived: err=%v", err)
	}
}

func TestRetainedHistoryBudgetEndToEnd(t *testing.T) {
	const limit = 1 << 20
	for _, mode := range []string{"delete", "expire", "count", "pressure", "mixed", "blob"} {
		t.Run(mode, func(t *testing.T) {
			var clock atomic.Int64
			clock.Store(time.Now().UnixMilli())
			old := history.Now
			history.Now = func() time.Time { return time.UnixMilli(clock.Load()) }
			t.Cleanup(func() { history.Now = old })
			n := newContentNode(t, func(o *Options) {
				smallBudget(limit)(o)
				o.Settings.History.AutoCleanup = true
				o.Settings.History.MaxItems = 1
			})
			start(t, n)
			size := history.InlineMaxBytes
			if mode == "blob" {
				size++
			}
			text := strings.Repeat("a", size)
			input := api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, text)}}
			if mode == "mixed" {
				input.Representations = append(input.Representations, rep(MimeHTML, "<p>b</p>"))
				input.Files = []api.FileInput{fileIn("small.bin", "data")}
				size += len("<p>b</p>") + len("data")
			}
			in, err := n.e.ImportContent(bg, input)
			if err != nil {
				t.Fatal(err)
			}
			r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "retained", LeaseID: in.LeaseID, LocalOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			release := func(h api.ContentHandle) {
				t.Helper()
				if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
					t.Fatal(err)
				}
			}
			release(in)
			retain := func() api.ContentHandle {
				t.Helper()
				h, err := n.e.RetainHistoryContent(bg, r.HistoryID)
				if err != nil {
					t.Fatal(err)
				}
				return h
			}
			a, b := retain(), retain()
			rd, err := n.e.ReadContent(bg, b.LeaseID, b.Content.Parts[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rd.Close() }()
			// Two independent leases and a reader still charge each payload once.
			release(importText(t, n.e, strings.Repeat("b", limit-size)))
			if _, err := n.e.GetItem(bg, r.HistoryID); err != nil {
				t.Fatal("the exact budget must fit without eviction")
			}
			switch mode {
			case "expire":
				exp := clock.Load() + 1000
				if _, err := n.e.UpdateItem(bg, api.UpdateItemRequest{ID: r.HistoryID, ExpectedRevision: 1, ExpiresAtMs: &exp}); err != nil {
					t.Fatal(err)
				}
				clock.Store(exp)
				if len(n.e.maint.SweepExpired()) != 1 {
					t.Fatal("the explicit deadline did not expire the row")
				}
			case "count":
				commitText(t, n.e, "replacement", "y")
			case "pressure":
				// The storage limit must skip an entirely held record.
			default:
				if err := n.e.DeleteItem(bg, api.DeleteItemRequest{ID: r.HistoryID, ExpectedRevision: 1}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := n.e.GetItem(bg, r.HistoryID); mode != "pressure" && code(err) != api.CodeNotFound {
				t.Fatal("the original row was not removed")
			}
			release(b)
			if mode != "count" {
				release(importText(t, n.e, strings.Repeat("b", limit-size)))
			}
			release(a)
			over := strings.Repeat("z", limit-size+1)
			if _, err := n.e.ImportContent(bg, api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, over)}}); code(err) != api.CodeResourceExhausted {
				t.Fatalf("one byte over budget with an open reader: %v", err)
			}
			if _, err := n.e.GetItem(bg, r.HistoryID); mode == "pressure" && err != nil {
				t.Fatal("quota pressure removed a row without freeing any bytes")
			}
			got, err := io.ReadAll(rd)
			if err != nil || string(got) != text {
				t.Fatal("retained bytes changed")
			}
			if err := rd.Close(); err != nil {
				t.Fatal(err)
			}
			release(importText(t, n.e, over))
			writeReceiveE2EReceipt(t, "history-budget-"+mode+".json", map[string]any{
				"retained_bytes": size, "over_by": 1, "while_reading": api.CodeResourceExhausted, "after_close": true,
			})
		})
	}
}

func TestHistoryReclaimBeyondHeldPageEndToEnd(t *testing.T) {
	const held = 256
	now := time.Now()
	old := history.Now
	history.Now = func() time.Time { return now }
	t.Cleanup(func() { history.Now = old })
	n := newContentNode(t, func(o *Options) {
		smallBudget(held + 2)(o)
		o.Settings.History.AutoCleanup = true
		o.Settings.History.MaxItems = 0
	})
	start(t, n)
	var rows []api.HistoryID
	for i := range held + 2 {
		key := fmt.Sprintf("page-%d", i)
		h, err := n.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn(key, "a")}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: api.RequestID(key), LeaseID: h.LeaseID, LocalOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.ReleaseContent(bg, h.LeaseID); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r.HistoryID)
		if i < held {
			pin, err := n.e.RetainHistoryContent(bg, r.HistoryID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = n.e.ReleaseContent(bg, pin.LeaseID) })
		}
	}
	one := importText(t, n.e, "b")
	defer func() { _ = n.e.ReleaseContent(bg, one.LeaseID) }()
	for _, i := range []int{0, held - 1, held, held + 1} {
		_, err := n.e.GetItem(bg, rows[i])
		if (i == held && code(err) != api.CodeNotFound) || (i != held && err != nil) {
			t.Fatalf("wrong eviction for record %d: %v", i+1, err)
		}
	}
	writeReceiveE2EReceipt(t, "history-page.json", map[string]any{
		"held": held, "equal_timestamps": true, "evicted": held + 1, "newer_preserved": true,
	})
}

func TestRetainedHistoryBlobCountsAgainstStorageQuota(t *testing.T) {
	const (
		limit   = 1 << 20   // 1 MiB
		heldLen = 384 << 10 // 384 KiB (> InlineMaxBytes so stored as history blob)
		nextLen = 768 << 10 // 768 KiB (384 + 768 = 1152 KiB > 1 MiB)
	)
	heldPayload := string(bytes.Repeat([]byte{'a'}, heldLen))
	nextPayload := string(bytes.Repeat([]byte{'b'}, nextLen))

	t.Run("deleted_while_lease_held", func(t *testing.T) {
		n := newContentNode(t, smallBudget(limit))
		start(t, n)

		in := importText(t, n.e, heldPayload)
		committed, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "blob-384k", LeaseID: in.LeaseID})
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.ReleaseContent(bg, in.LeaseID); err != nil {
			t.Fatal(err)
		}

		retained, err := n.e.RetainHistoryContent(bg, committed.HistoryID)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.DeleteItem(bg, api.DeleteItemRequest{ID: committed.HistoryID, ExpectedRevision: 1}); err != nil {
			t.Fatal(err)
		}

		if _, err := n.e.ImportContent(bg, api.ContentInput{
			Representations: []api.RepresentationInput{rep(MimeText, nextPayload)},
		}); code(err) != api.CodeResourceExhausted {
			t.Fatalf("ImportContent(768 KiB) while holding deleted 384 KiB blob = %v, want resource_exhausted", err)
		}

		// Releasing the last holder frees the retired blob and restores quota.
		if err := n.e.ReleaseContent(bg, retained.LeaseID); err != nil {
			t.Fatal(err)
		}
		h2, err := n.e.ImportContent(bg, api.ContentInput{
			Representations: []api.RepresentationInput{rep(MimeText, nextPayload)},
		})
		if err != nil {
			t.Fatalf("ImportContent(768 KiB) after releasing 384 KiB blob failed: %v", err)
		}
		_ = n.e.ReleaseContent(bg, h2.LeaseID)
	})

	t.Run("eviction_while_reader_held", func(t *testing.T) {
		n := newContentNode(t, smallBudget(limit))
		start(t, n)

		in := importText(t, n.e, heldPayload)
		committed, err := n.e.CommitContent(bg, api.CommitRequest{RequestID: "blob-384k-evict", LeaseID: in.LeaseID})
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.ReleaseContent(bg, in.LeaseID); err != nil {
			t.Fatal(err)
		}

		retained, err := n.e.RetainHistoryContent(bg, committed.HistoryID)
		if err != nil {
			t.Fatal(err)
		}
		rd, err := n.e.ReadContent(bg, retained.LeaseID, retained.Content.Parts[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.e.ReleaseContent(bg, retained.LeaseID); err != nil {
			t.Fatal(err)
		}

		if _, err := n.e.ImportContent(bg, api.ContentInput{
			Representations: []api.RepresentationInput{rep(MimeText, nextPayload)},
		}); code(err) != api.CodeResourceExhausted {
			t.Fatalf("ImportContent(768 KiB) while reader holds 384 KiB blob = %v, want resource_exhausted", err)
		}
		// The held blob must still be readable in full.
		got, err := io.ReadAll(rd)
		if err != nil || len(got) != heldLen {
			t.Fatalf("ReadAll held blob = %d, %v", len(got), err)
		}
		if err := rd.Close(); err != nil {
			t.Fatal(err)
		}

		h2, err := n.e.ImportContent(bg, api.ContentInput{
			Representations: []api.RepresentationInput{rep(MimeText, nextPayload)},
		})
		if err != nil {
			t.Fatalf("ImportContent(768 KiB) after closing reader failed: %v", err)
		}
		_ = n.e.ReleaseContent(bg, h2.LeaseID)
	})
}
