package observability

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/syncdiag"
)

func TestLogSyncTransferLocalDebugOnly(t *testing.T) {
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

	rec := syncdiag.Record{
		Direction:     "outgoing",
		ContentKind:   "files",
		Result:        "succeeded",
		Path:          "derp",
		Declared:      1 << 20,
		Bytes:         1 << 20,
		Duration:      27870 * time.Millisecond,
		WriteSlotWait: 12 * time.Millisecond,
		BodyDuration:  27100 * time.Millisecond,
		AckWait:       420 * time.Millisecond,
		ReceiptStage:  "remote_received",
	}

	// Ignored when local level is info.
	c.LogSyncTransfer(rec)
	if !c.FlushLocal(context.Background()) {
		t.Fatalf("FlushLocal returned false")
	}
	mu.Lock()
	if len(logged) != 0 {
		t.Fatalf("expected 0 records at info level, got %d", len(logged))
	}
	mu.Unlock()

	// Enabled via local debug override (even with telemetry disabled).
	if _, err := c.SetLevel("local", "debug", 60, false); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	c.LogSyncTransfer(rec)
	c.LogSyncTransfer(syncdiag.Record{
		Direction:    "incoming",
		ContentKind:  "files",
		Result:       "failed",
		Reason:       "timeout",
		Path:         "direct",
		Declared:     1024,
		Bytes:        512,
		Duration:     30 * time.Second,
		BodyDuration: 29 * time.Second,
	})
	// Invalid record must be rejected.
	c.LogSyncTransfer(syncdiag.Record{
		Direction:   "outgoing",
		ContentKind: "files",
		Result:      "failed",
		Reason:      "secret-raw-error",
		Path:        "direct",
	})
	if !c.FlushLocal(context.Background()) {
		t.Fatalf("FlushLocal returned false")
	}

	mu.Lock()
	defer mu.Unlock()
	var transfers []map[string]any
	for _, raw := range logged {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal log: %v", err)
		}
		if m["msg"] == "sync.transfer" {
			transfers = append(transfers, m)
		}
	}
	if len(transfers) != 2 {
		t.Fatalf("expected 2 valid sync.transfer records at debug level, got %d (total logs=%d)", len(transfers), len(logged))
	}

	out := transfers[0]
	if out["msg"] != "sync.transfer" || out["level"] != "DEBUG" || out["direction"] != "outgoing" ||
		out["content_kind"] != "files" || out["result"] != "succeeded" || out["path"] != "derp" ||
		out["receipt_stage"] != "remote_received" {
		t.Fatalf("unexpected outgoing record: %+v", out)
	}
	if out["declared_bytes"] != float64(1<<20) || out["transferred_bytes"] != float64(1<<20) ||
		out["total_ms"] != float64(27870) || out["body_ms"] != float64(27100) ||
		out["write_slot_ms"] != float64(12) || out["ack_ms"] != float64(420) {
		t.Fatalf("unexpected outgoing timings/bytes: %+v", out)
	}
	if _, hasReason := out["reason"]; hasReason {
		t.Fatalf("succeeded record should omit reason: %+v", out)
	}

	in := transfers[1]
	if in["msg"] != "sync.transfer" || in["direction"] != "incoming" || in["result"] != "failed" || in["reason"] != "timeout" {
		t.Fatalf("unexpected incoming record: %+v", in)
	}
	if _, hasWriteSlot := in["write_slot_ms"]; hasWriteSlot {
		t.Fatalf("incoming record should omit write_slot_ms: %+v", in)
	}
	if _, hasAck := in["ack_ms"]; hasAck {
		t.Fatalf("incoming record should omit ack_ms: %+v", in)
	}
}
