package store

import (
	"database/sql"
	"testing"
	"testing/synctest"
	"time"
)

func TestWindowsHistoryCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := openTemp(t)
		checkCache := func(db *sql.DB) {
			t.Helper()
			var size int
			if err := db.QueryRow("PRAGMA cache_size").Scan(&size); err != nil {
				t.Fatal(err)
			}
			if size != -128 {
				t.Fatalf("cache_size = %d, want -128 (128 KiB)", size)
			}
		}
		checkCache(s.db)
		checkCache(s.search)

		time.Sleep(12 * time.Second)
		synctest.Wait()
		if stats := s.search.Stats(); stats.MaxIdleTimeClosed != 1 || stats.OpenConnections != 0 {
			t.Fatalf("idle search connection was not released: %+v", stats)
		}
		if s.db.Stats().OpenConnections != 1 {
			t.Fatal("writer closed with search reader")
		}
		checkCache(s.search)
	})
}
