package observability

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/syncdiag"
)

func TestLogSyncConnectionStartupFailuresWarnAtInfo(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var logged [][]byte
	c := New(Options{
		Dir:         t.TempDir(),
		Config:      Config{Logging: Logging{Level: "info"}},
		ServiceName: "unicd",
		Version:     "dev",
		LocalOutput: func(b []byte) {
			mu.Lock()
			logged = append(logged, append([]byte(nil), b...))
			mu.Unlock()
		},
	})
	defer c.Close(context.Background())

	// Successes and ordinary dial failures stay DEBUG and are filtered at INFO.
	c.LogSyncConnection(syncdiag.Record{Phase: "network_start", Direction: "none", Result: "started", Reason: "unknown"})
	c.LogSyncConnection(syncdiag.Record{Phase: "network_start", Direction: "none", Result: "succeeded", Reason: "unknown", Duration: 10 * time.Millisecond})
	c.LogSyncConnection(syncdiag.Record{Phase: "dial", Direction: "outgoing", Result: "failed", Reason: "timeout", Duration: time.Second})

	// Startup failures are emitted at WARN so default INFO archives capture them.
	c.LogSyncConnection(syncdiag.Record{Phase: "network_start", Direction: "none", Result: "failed", Reason: "unavailable", Duration: 250 * time.Millisecond})
	c.LogSyncConnection(syncdiag.Record{Phase: "listener_start", Direction: "incoming", Result: "failed", Reason: "io_failure", Duration: 5 * time.Millisecond})

	if !c.FlushLocal(context.Background()) {
		t.Fatal("FlushLocal returned false")
	}

	mu.Lock()
	var records []map[string]any
	for _, raw := range logged {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			mu.Unlock()
			t.Fatalf("unmarshal log: %v", err)
		}
		if m["msg"] == "sync.connection" {
			records = append(records, m)
		}
	}
	mu.Unlock()

	if len(records) != 2 {
		t.Fatalf("expected 2 WARN startup failure records at info level, got %d: %+v", len(records), records)
	}
	if records[0]["level"] != "WARN" || records[0]["phase"] != "network_start" || records[0]["result"] != "failed" || records[0]["reason"] != "unavailable" {
		t.Fatalf("unexpected network_start failure record: %+v", records[0])
	}
	if records[1]["level"] != "WARN" || records[1]["phase"] != "listener_start" || records[1]["result"] != "failed" || records[1]["reason"] != "io_failure" {
		t.Fatalf("unexpected listener_start failure record: %+v", records[1])
	}

	// Raising local level to error suppresses WARN startup failures too.
	if _, err := c.SetLevel("local", "error", 60, false); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	c.LogSyncConnection(syncdiag.Record{Phase: "network_start", Direction: "none", Result: "failed", Reason: "timeout", Duration: time.Second})
	if !c.FlushLocal(context.Background()) {
		t.Fatal("FlushLocal returned false")
	}
	mu.Lock()
	count := 0
	for _, raw := range logged {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && m["msg"] == "sync.connection" {
			count++
		}
	}
	mu.Unlock()
	if count != 2 {
		t.Fatalf("expected error level to suppress WARN startup failure, got %d records", count)
	}
}
