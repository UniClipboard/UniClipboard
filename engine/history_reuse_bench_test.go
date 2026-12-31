package engine_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

// Each timed commit has one live, immutable candidate. File creation, import,
// and the initial seed are outside the timer. Both commits are local, so a
// MIME change must keep both rows. Use -benchtime=1x to measure the first hit.
func BenchmarkHistoryImageFileRepeat(b *testing.B) {
	data := encodedBenchmarkImage(b, "image/png")
	for _, tc := range []struct{ name, first, repeat string }{
		{"exact", "image/png", "image/png"},
		{"generic-first", "", "image/png"},
		{"generic-last", "image/png", ""},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := b.Context()
			e, err := engine.New(ctx, engine.Options{DataDir: b.TempDir(), Settings: engine.DefaultSettings()})
			if err != nil {
				b.Fatal(err)
			}
			defer func() {
				if err := e.Close(ctx); err != nil {
					b.Fatal(err)
				}
			}()
			if err := e.Start(ctx); err != nil {
				b.Fatal(err)
			}
			load := func(mime string) api.LeaseID {
				h, err := e.ImportContent(ctx, api.ContentInput{Files: []api.FileInput{{
					Name: "sample.png", MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data),
				}}})
				if err != nil {
					b.Fatal(err)
				}
				return h.LeaseID
			}
			commit := func(id api.LeaseID, n int) {
				r, err := e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(fmt.Sprint("copy-", n)), LeaseID: id, LocalOnly: true})
				if err != nil || r.HistoryID == "" {
					b.Fatalf("missing committed history: %v", err)
				}
			}
			commit(load(tc.first), 0)
			id := load(tc.repeat)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				commit(id, i+1)
			}
			b.StopTimer()
			page, err := e.ListHistory(ctx, api.ListHistoryRequest{})
			want := 1
			if tc.first != tc.repeat {
				want = 2
			}
			if err != nil || page.NextCursor != "" || len(page.Items) != want {
				b.Fatal("incomplete history")
			}
			b.ReportMetric(float64(len(page.Items)), "rows")
		})
	}
}
