package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
)

func indexBlob(t testing.TB, text string) (*Records, store.HistoryPart) {
	t.Helper()
	h := &Records{Dir: t.TempDir(), MaxBytes: 64 << 20}
	p := store.HistoryPart{Kind: "rep", MIME: clip.Text, Blob: "blob", Size: int64(len(text))}
	dir := filepath.Join(h.Dir, p.Blob)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, p
}

func TestIndexBlobRequiresCompleteUTF8(t *testing.T) {
	h, p := indexBlob(t, "<p>café</p>")
	for _, delta := range []int64{-1, 1} {
		wrong := p
		wrong.Size += delta
		if _, ok := h.indexText(wrong); ok {
			t.Fatal("accepted mismatched size", delta)
		}
	}
	p.MIME = clip.HTML
	if text, ok := h.indexText(p); !ok || strings.TrimSpace(text) != "café" {
		t.Fatal("incorrect HTML index")
	}
	h, p = indexBlob(t, "bad\xff")
	if _, ok := h.indexText(p); ok {
		t.Fatal("accepted invalid UTF-8")
	}
}

func BenchmarkIndexBlob(b *testing.B) {
	text := strings.Repeat("clipboard text. ", 128<<10)
	h, p := indexBlob(b, text)
	item := store.HistoryItem{Parts: []store.HistoryPart{p}}
	b.SetBytes(p.Size)
	b.ReportAllocs()
	for b.Loop() {
		h.Index(&item, h.MaxBytes)
		if !item.SearchReady || len(item.SearchDocs) != 1 || item.SearchDocs[0].Text != text || item.SearchDocs[0].Folded != text {
			b.Fatal("incomplete index")
		}
	}
}
