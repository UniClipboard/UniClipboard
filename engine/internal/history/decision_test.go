package history

import (
	"io"
	"log/slog"
	"testing"

	"github.com/uniclipboard/unic/internal/store"
)

func logImage() store.HistoryItem {
	return store.HistoryItem{Kind: "image", OriginKind: "local_system", ImageWidth: 11, ImageHeight: 12, TotalBytes: 400, CreatedMs: 100,
		Parts: []store.HistoryPart{{Kind: "rep", MIME: "image/png"}}}
}

func TestHistoryDecisionDebug(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for _, tc := range []struct {
		reason string
		change func(*store.HistoryItem)
	}{
		{"previous_window", func(it *store.HistoryItem) { it.CreatedMs += 3000 }},
		{"previous_source", func(it *store.HistoryItem) { it.OriginKind = "explicit" }},
		{"previous_dimensions", func(it *store.HistoryItem) { it.ImageHeight++ }},
		{"previous_size", func(it *store.HistoryItem) { it.TotalBytes++ }},
		{"no_match", func(it *store.HistoryItem) { it.CreatedMs-- }},
		{"missing_dimensions", func(it *store.HistoryItem) { it.ImageWidth = 0 }},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := new(Records)
			first := Prepared{Item: logImage()}
			first.enableImageLog(log)
			first.Item.ImageDecision.FirstMs = first.Item.CreatedMs
			h.observeImage(&first)
			next := Prepared{Item: logImage()}
			next.Item.OriginKind = "remote_device"
			tc.change(&next.Item)
			next.enableImageLog(log)
			if d := next.Item.ImageDecision; d != nil {
				d.FirstMs = next.Item.CreatedMs
			}
			h.observeImage(&next)
			if next.imageSkip != tc.reason {
				t.Fatal("incorrect debug explanation")
			}
		})
	}
}

func TestHistoryLogDisabled(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn}))
	it := logImage()
	if n := testing.AllocsPerRun(100, func() {
		p := Prepared{Item: it}
		p.enableImageLog(log)
		if p.Item.ImageDecision != nil || p.imageDebug {
			t.Fatal("disabled diagnostics requested image data")
		}
		p.logDecision(log)
	}); n != 0 {
		t.Fatalf("disabled logging allocated %v times per image", n)
	}
}
