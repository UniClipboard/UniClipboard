package history

import (
	"context"
	"hash/maphash"
	"log/slog"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/store"
)

// No log callbacks run inside publication. Use the local level even if the
// host accepts more verbose records for remote export.
func localEnabled(log *slog.Logger, level slog.Level) bool {
	if log == nil {
		return false
	}
	if h, ok := log.Handler().(interface{ LocalEnabled(slog.Level) bool }); ok {
		return h.LocalEnabled(level)
	}
	return log.Enabled(context.Background(), level)
}

func (p *Prepared) enableImageLog(log *slog.Logger) {
	it := &p.Item
	if log == nil || len(it.Parts) != 1 || (it.ImageWidth <= 0 && !content.IsImageRepresentation(it.Parts[0].MIME) && it.Parts[0].MIME != content.DefaultFileMIME) {
		return
	}
	p.imageDebug = localEnabled(log, slog.LevelDebug)
	if it.ImageWidth > 0 && it.ImageHeight > 0 && (p.imageDebug || localEnabled(log, slog.LevelInfo)) {
		it.ImageDecision = &store.ImageDecision{}
	}
}

// Keep only the last debug sample. This explains a pairwise mismatch
// without fetching rejected candidates or changing eligibility.
type imageObservation struct {
	width, height int
	size, first   int64
	source        uint64
}

var observationSeed = maphash.MakeSeed()

func (h *Records) observeImage(p *Prepared) {
	it := &p.Item
	d := it.ImageDecision
	if d == nil {
		p.imageSkip = "missing_dimensions"
		return
	}
	if d.FirstMs == 0 {
		return
	}
	var source uint64
	switch it.OriginKind {
	case "apple_handoff":
		source = maphash.String(observationSeed, "apple_handoff")
	case "remote_device":
		source = maphash.String(observationSeed, it.DeviceID)
	case "external":
		source = maphash.Comparable(observationSeed, [2]string{it.PluginID, it.ImageChannel})
	}
	prev := h.previousImage
	h.previousImage = imageObservation{width: it.ImageWidth, height: it.ImageHeight, size: it.TotalBytes, first: d.FirstMs, source: source}
	if d.Members > 0 || it.Seq != 0 {
		return
	}
	switch {
	case prev.first == 0 || it.CreatedMs < prev.first:
		p.imageSkip = "no_match"
	case it.CreatedMs-prev.first >= store.ImageWindow.Milliseconds():
		p.imageSkip = "previous_window"
	case prev.source == source:
		p.imageSkip = "previous_source"
	case prev.width != it.ImageWidth || prev.height != it.ImageHeight:
		p.imageSkip = "previous_dimensions"
	case prev.size != it.TotalBytes:
		p.imageSkip = "previous_size"
	default:
		p.imageSkip = "no_match"
	}
}

func (p *Prepared) logDecision(log *slog.Logger) {
	if log == nil {
		return
	}
	it := &p.Item
	d := it.ImageDecision
	joined := d != nil && d.Members > 0
	level := slog.LevelInfo
	decision := "new"
	origin := "local"
	switch {
	case it.Seq != 0 && it.ID == p.richID:
		decision = "rich_echo"
	case it.Seq != 0:
		decision = "exact_reuse"
	case !joined:
		level = slog.LevelDebug
	}
	if !localEnabled(log, level) {
		return
	}
	if p.AppleHandoff {
		origin = "apple_handoff"
	} else if decision != "rich_echo" {
		switch it.OriginKind {
		case "local_system", "explicit":
		case "remote_device":
			origin = "device"
		case "external":
			origin = "external"
		default:
			return
		}
	}
	switch it.Kind {
	case "text", "image", "files":
	default:
		return
	}
	var fields [7]slog.Attr
	attrs := append(fields[:0], slog.String("decision", decision), slog.String("origin", origin), slog.String("content_kind", it.Kind))
	if joined {
		attrs = append(attrs, slog.String("group", "joined"), slog.Int64("elapsed_ms", max(it.CreatedMs, it.LastSeenMs)-d.FirstMs), slog.Int64("members", d.Members), slog.Uint64("group_tag", uint64(d.Tag)))
	} else if p.imageSkip != "" && level == slog.LevelDebug {
		attrs = append(attrs, slog.String("group", "skipped"), slog.String("reason", p.imageSkip))
	}
	log.LogAttrs(context.Background(), level, "history.decision", attrs...)
}
