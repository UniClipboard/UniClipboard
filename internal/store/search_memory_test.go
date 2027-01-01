package store

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
)

// Use one iteration in a fresh process. The idle window intentionally exceeds
// the reader's ten-second idle timeout on Windows and macOS.
func BenchmarkHistorySearchAfterIdle(b *testing.B) {
	for _, rows := range []int{1200, 10000} {
		b.Run(strconv.Itoa(rows), func(b *testing.B) {
			s, err := Open(filepath.Join(b.TempDir(), "search.db"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := s.Close(); err != nil {
					b.Error(err)
				}
			})
			now := time.Now().UnixMilli()
			seedSearchMemory(b, s, rows, now)
			search := func(term string, want int) time.Duration {
				b.Helper()
				q := SearchRead{Upper: int64(rows), Limit: 20, NowMs: now, Filter: SearchFilter{Terms: []string{term}}}
				start := time.Now()
				hits, _, _, complete, err := s.SearchHistory(b.Context(), q)
				elapsed := time.Since(start)
				if err != nil || !complete || len(hits) != want {
					b.Fatalf("got %d hits, complete %t, error %v", len(hits), complete, err)
				}
				for i, hit := range hits {
					if hit.Item.ID != fmt.Sprintf("%032x", rows-i) {
						b.Fatalf("unexpected result at index %d", i)
					}
				}
				return elapsed
			}
			var loaded, idle uint64
			var first, warm time.Duration
			for b.Loop() {
				for range 3 {
					search("zz", 0)
				}
				search("fixture", 20)
				loaded += searchFootprint(b)
				time.Sleep(12 * time.Second)
				idle += searchFootprint(b)
				first += search("fixture", 20)
				for range 8 {
					warm += search("fixture", 20)
				}
			}
			b.ReportMetric(0, "ns/op") // Wall time includes the deliberate wait.
			n := float64(b.N)
			basis := procmetrics.PerformanceMemoryBasis()
			b.ReportMetric(float64(loaded)/n, "loaded_"+basis+"-bytes")
			b.ReportMetric(float64(idle)/n, "idle_"+basis+"-bytes")
			b.ReportMetric(float64(first)/n, "first-ns")
			b.ReportMetric(float64(warm)/(8*n), "warm-ns")
		})
	}
}

func searchFootprint(b *testing.B) uint64 {
	b.Helper()
	// Standardize Go heap reclamation to isolate the SQLite cache. The
	// automatic clipboard benchmark measures natural recovery separately.
	debug.FreeOSMemory()
	snap := procmetrics.ReadPIDPerformanceSnapshot(os.Getpid())
	if snap.MemoryStatus != procmetrics.StatusOK || snap.MemoryFootprintBytes == 0 {
		b.Fatalf("process memory unavailable (%s)", snap.MemoryStatus)
	}
	return snap.MemoryFootprintBytes
}

func seedSearchMemory(b *testing.B, s *Store, rows int, now int64) {
	b.Helper()
	for i := 1; i <= rows; i++ {
		id := fmt.Sprintf("%032x", i)
		text := strings.Repeat("fixture "+id+" ", 48)
		size := int64(len(text))
		_, _, err := s.InsertHistory(HistoryItem{
			ID: id, CreatedMs: now - int64(rows-i), Kind: "text", OriginKind: "local", TotalBytes: size,
			Parts:       []HistoryPart{{Kind: "rep", MIME: "text/plain", Size: size, Inline: []byte(text)}},
			SearchReady: true, SearchDocs: []SearchDocument{{Text: text, Folded: text, Kind: "text"}},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
