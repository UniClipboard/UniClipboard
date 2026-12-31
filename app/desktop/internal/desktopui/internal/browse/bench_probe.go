//go:build bench_probe

package browse

import (
	"slices"
	"sync"
	"weak"

	"github.com/egoist/mygo/ui"
)

// BenchCacheSnapshot holds aggregated, privacy-safe counts of UI projection and image cache objects.
type BenchCacheSnapshot struct {
	ViewAlive         bool   `json:"view_alive"`
	LiveBitmaps       int    `json:"live_bitmaps"`
	Entries           int    `json:"entries"`
	MetadataItems     int    `json:"metadata_items"`
	Details           int    `json:"details"`
	DetailWindow      int    `json:"detail_window"`
	DetailReads       int    `json:"detail_reads"`
	ImageOwners       int    `json:"image_owners"`
	SelectedOriginals int    `json:"selected_originals"`
	ReleasedImages    int    `json:"released_images"`
	LastHistoryPaint  int64  `json:"last_history_paint_unix_ms,omitempty"`
	Layout            string `json:"layout,omitempty"`
}

var (
	benchMu                sync.Mutex
	benchActiveView        weak.Pointer[View]
	benchBitmaps           []weak.Pointer[ui.Bitmap]
	benchLastSelectionView weak.Pointer[View]
	benchOriginal          func(uint64, uint64, int, int)
	benchLastSelectedID    string
	benchLastSelectedReady bool
	benchEventSeq          uint64
	benchSelectionSeq      uint64
)

// A renderer can retain a decoded preview after its owning view is gone.
// Track each decode independently, including thumbnails and replaced images.
func observeBenchBitmap(bitmap *ui.Bitmap) {
	benchMu.Lock()
	defer benchMu.Unlock()
	if benchOriginal != nil {
		benchBitmaps = append(benchBitmaps, weak.Make(bitmap))
	}
}

// ObserveBenchOriginal records the first full-resolution bitmap per selection.
func ObserveBenchOriginal(notify func(uint64, uint64, int, int)) {
	benchMu.Lock()
	benchOriginal = notify
	benchMu.Unlock()
}

func RegisterProbe(d *View) {
	if d == nil {
		return
	}
	benchMu.Lock()
	benchActiveView = weak.Make(d)
	benchMu.Unlock()
}

func NotifyProbe(d *View) {
	if d == nil {
		return
	}
	benchMu.Lock()
	view := weak.Make(d)
	benchActiveView = view
	notify := benchOriginal
	selected := d.Selected
	if selected == "" {
		benchLastSelectedID = ""
		benchLastSelectedReady = false
	} else if selected != benchLastSelectedID || view != benchLastSelectionView {
		// A warm Quick Panel reopen can select the same item in a new view.
		benchLastSelectedID = selected
		benchLastSelectedReady = false
		benchSelectionSeq++
	}
	benchLastSelectionView = view
	shouldEmit := false
	var w, h int
	var seq, selSeq uint64
	if selected != "" && !benchLastSelectedReady {
		if cur := d.Current(); cur != nil && cur.Picture != nil && cur.Picture.Edge == 0 && cur.Picture.Bitmap != nil {
			benchLastSelectedReady = true
			benchEventSeq++
			seq = benchEventSeq
			selSeq = benchSelectionSeq
			shouldEmit = true
			w, h = cur.Picture.Width, cur.Picture.Height
		}
	}
	benchMu.Unlock()

	if !shouldEmit {
		return
	}
	if notify != nil {
		notify(seq, selSeq, w, h)
	}
}

// ReadBenchCacheSnapshot reads aggregated cache object counts via a weak pointer
// without retaining released view states or image buffers. Call on the UI thread.
func ReadBenchCacheSnapshot() (BenchCacheSnapshot, bool) {
	benchMu.Lock()
	wp := benchActiveView
	benchBitmaps = slices.DeleteFunc(benchBitmaps, func(b weak.Pointer[ui.Bitmap]) bool {
		return b.Value() == nil
	})
	live := len(benchBitmaps)
	benchMu.Unlock()

	d := wp.Value()
	if d == nil {
		return BenchCacheSnapshot{LiveBitmaps: live}, wp != (weak.Pointer[View]{}) || live > 0
	}
	seen := make(map[*Image]struct{})
	add := func(e Entry) {
		if e.Picture != nil {
			seen[e.Picture] = struct{}{}
		}
	}
	for _, e := range d.media {
		if e.Picture != nil {
			seen[e.Picture] = struct{}{}
		}
	}
	for _, e := range d.Rows {
		add(e)
	}
	if d.retained != nil {
		add(*d.retained)
	}
	originals := 0
	released := 0
	for p := range seen {
		if p.Edge == 0 {
			originals++
		}
		if p.Released {
			released++
		}
	}
	var lastPaint int64
	if !d.lastHistoryPaint.IsZero() {
		lastPaint = d.lastHistoryPaint.UnixMilli()
	}
	return BenchCacheSnapshot{
		ViewAlive:         true,
		LiveBitmaps:       live,
		Entries:           len(d.Rows),
		MetadataItems:     len(d.Items),
		Details:           d.Details.CacheSize(),
		DetailWindow:      len(d.Details.Viewport()),
		DetailReads:       d.Details.Pending(),
		ImageOwners:       len(seen),
		SelectedOriginals: originals,
		ReleasedImages:    released,
		LastHistoryPaint:  lastPaint,
		Layout:            d.Layout,
	}, true
}
