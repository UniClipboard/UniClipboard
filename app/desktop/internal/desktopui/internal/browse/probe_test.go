//go:build bench_probe

package browse

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktophost"
)

func (*previewJobs) Viewport() []string { return nil }
func (*previewJobs) CacheSize() int     { return 0 }

func TestBenchBitmapsOutliveView(t *testing.T) {
	ObserveBenchOriginal(func(uint64, uint64, int, int) {})
	t.Cleanup(func() { ObserveBenchOriginal(nil) })
	bitmap := &ui.Bitmap{}
	func() {
		view := &View{Details: &previewJobs{}}
		RegisterProbe(view)
		observeBenchBitmap(bitmap)
		snap, ok := ReadBenchCacheSnapshot()
		if !ok || !snap.ViewAlive || snap.LiveBitmaps != 1 {
			t.Fatalf("open snapshot = %+v, ok = %v", snap, ok)
		}
		runtime.KeepAlive(view)
	}()
	runtime.GC()
	snap, ok := ReadBenchCacheSnapshot()
	if !ok || snap.ViewAlive || snap.LiveBitmaps != 1 {
		t.Fatalf("retained bitmap snapshot = %+v, ok = %v", snap, ok)
	}
	runtime.KeepAlive(bitmap)
	runtime.GC()
	snap, ok = ReadBenchCacheSnapshot()
	if !ok || snap.ViewAlive || snap.LiveBitmaps != 0 {
		t.Fatalf("released snapshot = %+v, ok = %v", snap, ok)
	}
}

func TestBenchOriginalReadyOnSameSelectionInNewView(t *testing.T) {
	dir := t.TempDir()
	const benchRoleName = "desktop"
	ObserveBenchOriginal(func(seq, selection uint64, w, h int) {
		desktophost.WriteOriginalReady(benchRoleName, seq, selection, w, h)
	})
	t.Cleanup(func() { ObserveBenchOriginal(nil) })
	t.Setenv("UNIC_BENCH_METRICS_DIR", dir)
	for range 2 {
		d := &View{Selected: "first-image", Rows: []Entry{{ID: "first-image", Picture: &Image{Bitmap: &ui.Bitmap{}, Width: 2048, Height: 1536}}}}
		RegisterProbe(d)
		NotifyProbe(d)
		NotifyProbe(d)
	}

	f, err := os.Open(filepath.Join(dir, fmt.Sprintf("%s-%d.events.jsonl", benchRoleName, os.Getpid())))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var first, second struct {
		Event        string `json:"event"`
		Seq          uint64 `json:"seq"`
		SelectionSeq uint64 `json:"selection_seq"`
	}
	dec := json.NewDecoder(f)
	if err := dec.Decode(&first); err != nil {
		t.Fatalf("read initial original readiness: %v", err)
	}
	if err := dec.Decode(&second); err != nil {
		t.Fatalf("read original readiness after reopening with the same selection: %v", err)
	}
	if first.Event != "selected-original-ready" || second.Event != first.Event ||
		second.Seq != first.Seq+1 || second.SelectionSeq != first.SelectionSeq+1 {
		t.Fatalf("expected consecutive original readiness events for the two views, got %+v and %+v", first, second)
	}
	if err := dec.Decode(&second); err != io.EOF {
		t.Fatalf("expected one readiness event per view, got another record or read error: %v", err)
	}
}
