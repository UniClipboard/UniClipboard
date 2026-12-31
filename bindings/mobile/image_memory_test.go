package mobile

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/engine/api"
)

// Both bindings share this Go runtime. This checks the embedded Engine, not
// the UI, platform clipboard or the resident footprint of either mobile app.
func measureMobileImages(t *testing.T, a, b *Engine, last api.HistoryID) {
	if err := a.UpdateHostCapabilities(`{"read_formats":["image/png"],"observe":"available","apply":"unavailable"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ObserveClipboard(`{"epoch":"memory","sequence":1,"mode":"baseline"}`); err != nil {
		t.Fatal(err)
	}
	var first uint64
	for cycle := range 3 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		stop := make(chan struct{})
		peak := make(chan uint64, 1)
		go func() {
			ticker := time.NewTicker(25 * time.Millisecond)
			defer ticker.Stop()
			var high uint64
			for {
				high = max(high, retainedHeapBytes())
				select {
				case <-stop:
					peak <- high
					return
				case <-ticker.C:
				}
			}
		}()
		func() {
			defer close(stop)
			for i := range 3 {
				last = transferMobilePNG(t, a, b, last, cycle*3+i+2)
			}
		}()
		high := <-peak
		runtime.ReadMemStats(&after)
		time.Sleep(30 * time.Second)
		// Gate resident pages separately from growth in live objects.
		// The scavenger can leave reusable free pages in the heap.
		var pages []uint64
		for range 11 {
			pages = append(pages, retainedHeapBytes())
			time.Sleep(500 * time.Millisecond)
		}
		// Compare reachable objects only after recording natural recovery.
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		slices.Sort(pages)
		settled, live := pages[5], stats.HeapAlloc
		if cycle == 0 {
			first = live
		}
		allocated := (after.TotalAlloc - before.TotalAlloc) / 3
		t.Logf("memory cycle=%d host=%s peak=%d settled=%d heap_alloc=%d allocated_per_image=%d", cycle+1, runtime.GOOS, high, settled, live, allocated)
		if high == 0 || high >= 80_000_000 || settled == 0 || settled >= 24_000_000 || live >= first+8_000_000 || allocated >= 64<<20 {
			t.Error("paired binding memory budget exceeded")
		}
	}
}

func transferMobilePNG(t *testing.T, a, b *Engine, last api.HistoryID, seq int) api.HistoryID {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	rng := rand.NewPCG(123, uint64(seq))
	for i := 0; i < len(img.Pix); i += 4 {
		v := rng.Uint64()
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(v), byte(v>>8), byte(v>>16), 255
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw, err := a.ImportBytes("image/png", "", buf.Bytes())
	var h api.ContentHandle
	if err != nil || json.Unmarshal([]byte(raw), &h) != nil {
		t.Fatal("image import failed")
	}
	defer func() { _ = a.ReleaseContent(string(h.LeaseID)) }()
	req, _ := json.Marshal(map[string]any{"epoch": "memory", "mode": "change", "sequence": seq, "lease_id": h.LeaseID, "copy_id": fmt.Sprint(seq)})
	if _, err := a.ObserveClipboard(string(req)); err != nil {
		t.Fatal(err)
	}
	var id api.HistoryID
	eventuallyMobile(t, "new remote image", func() bool {
		raw, err := b.ListHistory(`{"limit":1}`)
		var page api.HistoryPage
		if err != nil || json.Unmarshal([]byte(raw), &page) != nil || len(page.Items) != 1 || page.Items[0].Origin.Kind != api.OriginKindRemoteDevice {
			return false
		}
		id = page.Items[0].ID
		return id != "" && id != last
	})
	received, err := b.e.RetainHistoryContent(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.ReleaseContent(string(received.LeaseID)) }()
	if len(received.Content.Parts) != 1 {
		t.Fatal("unexpected representation count")
	}
	stream, err := b.e.ReadContent(t.Context(), received.LeaseID, received.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
		}
	}()
	sum := sha256.New()
	want := sha256.Sum256(buf.Bytes())
	if _, err := io.Copy(sum, stream); err != nil || !bytes.Equal(sum.Sum(nil), want[:]) {
		t.Fatal("received image differs")
	}
	return id
}
