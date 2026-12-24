//go:build bench_probe

package desktopui

import (
	"sync"
	"weak"
)

// BenchCacheSnapshot holds aggregated, privacy-safe counts of UI projection and image cache objects.
type BenchCacheSnapshot struct {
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
	benchActiveView        weak.Pointer[historyView]
	benchLastSelectionView weak.Pointer[historyView]
	benchOriginal          func(uint64, uint64, int, int)
	benchLastSelectedID    string
	benchLastSelectedReady bool
	benchEventSeq          uint64
	benchSelectionSeq      uint64
)

// ObserveBenchOriginal records the first full-resolution bitmap per selection.
func ObserveBenchOriginal(notify func(uint64, uint64, int, int)) {
	benchMu.Lock()
	benchOriginal = notify
	benchMu.Unlock()
}

func benchRegisterView(d *historyView) {
	if d == nil {
		return
	}
	benchMu.Lock()
	benchActiveView = weak.Make(d)
	benchMu.Unlock()
}

func benchNotifyView(d *historyView) {
	if d == nil {
		return
	}
	benchMu.Lock()
	view := weak.Make(d)
	benchActiveView = view
	notify := benchOriginal
	selected := d.selected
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
		if cur := d.current(); cur != nil && cur.picture != nil && cur.picture.edge == 0 && cur.picture.bitmap != nil {
			benchLastSelectedReady = true
			benchEventSeq++
			seq = benchEventSeq
			selSeq = benchSelectionSeq
			shouldEmit = true
			w, h = cur.picture.width, cur.picture.height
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
	benchMu.Unlock()

	d := wp.Value()
	if d == nil {
		return BenchCacheSnapshot{}, false
	}
	l := d.live
	seen := make(map[*historyImage]struct{})
	add := func(e entry) {
		if e.picture != nil {
			seen[e.picture] = struct{}{}
		}
	}
	for _, e := range l.media {
		if e.picture != nil {
			seen[e.picture] = struct{}{}
		}
	}
	for _, e := range d.entries {
		add(e)
	}
	if l.retained != nil {
		add(*l.retained)
	}
	originals := 0
	released := 0
	for p := range seen {
		if p.edge == 0 {
			originals++
		}
		if p.released {
			released++
		}
	}
	var lastPaint int64
	if !l.lastHistoryPaint.IsZero() {
		lastPaint = l.lastHistoryPaint.UnixMilli()
	}
	return BenchCacheSnapshot{
		Entries:           len(d.entries),
		MetadataItems:     len(l.items),
		Details:           l.Details.CacheSize(),
		DetailWindow:      len(l.Details.Viewport()),
		DetailReads:       l.Details.Pending(),
		ImageOwners:       len(seen),
		SelectedOriginals: originals,
		ReleasedImages:    released,
		LastHistoryPaint:  lastPaint,
		Layout:            d.layout,
	}, true
}
