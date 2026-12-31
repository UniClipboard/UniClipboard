package store

import (
	"runtime"
	"testing"
)

func TestHistorySearchCache(t *testing.T) {
	s, _ := openTemp(t)
	var want int
	switch runtime.GOOS {
	case "android", "ios", "linux":
		want = -256
		var writer int
		if err := s.db.QueryRow("PRAGMA cache_size").Scan(&writer); err != nil {
			t.Fatal(err)
		}
		if writer == want {
			t.Fatal("search cache limit applied to writer")
		}
	case "darwin":
		want = -64
	case "windows":
		want = -128
	default:
		return
	}
	// Force a physical reopen to check that the limit follows the DSN.
	s.search.SetMaxIdleConns(0)
	for range 2 {
		var reader int
		if err := s.search.QueryRow("PRAGMA cache_size").Scan(&reader); err != nil {
			t.Fatal(err)
		}
		if reader != want {
			t.Fatalf("history reader cache_size = %d, want %d", reader, want)
		}
	}
}
