package desktopui

import (
	"runtime/debug"
	"runtime/metrics"
	"time"
)

// Let preview uploads and the renderer's idle trim settle before returning pages.
const previewHeapQuietPeriod = 10 * time.Second

func (l *viewBinding) noteHistoryPaint(d *historyView, frameTime time.Time) {
	l.lastHistoryPaint = frameTime
	if !l.trackPreviewHeap {
		return
	}
	// A new frame can restore textures even when no history item has changed.
	// Extend the existing deadline without updating its timer on every frame.
	armed := !l.previewHeapDue.IsZero()
	l.previewHeapDue = frameTime.Add(previewHeapQuietPeriod)
	if !armed {
		l.scheduleWake(d)
	}
}

// releasePreviewHeap returns unused pages after preview work and painting settle.
// The view thread owns the deadline. Collection itself runs in the background.
func (l *viewBinding) releasePreviewHeap() {
	if l.previewHeapDue.IsZero() || l.Details.Pending() != 0 || time.Now().Before(l.previewHeapDue) {
		return
	}
	l.previewHeapDue = time.Time{}
	go func() {
		samples := [...]metrics.Sample{
			{Name: "/memory/classes/heap/free:bytes"},
			{Name: "/memory/classes/heap/objects:bytes"},
			{Name: "/memory/classes/heap/unused:bytes"},
		}
		metrics.Read(samples[:])
		backed := samples[0].Value.Uint64() + samples[1].Value.Uint64() + samples[2].Value.Uint64()
		if backed >= 32<<20 && l.Context.Err() == nil {
			debug.FreeOSMemory()
		}
	}()
}
