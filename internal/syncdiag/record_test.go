package syncdiag

import (
	"testing"
	"time"
)

func TestValidTransferLog(t *testing.T) {
	t.Parallel()

	valid := []Record{
		{
			Direction:     "outgoing",
			ContentKind:   "files",
			Result:        "succeeded",
			Path:          "derp",
			Declared:      1 << 20,
			Bytes:         1 << 20,
			Duration:      2500 * time.Millisecond,
			WriteSlotWait: 10 * time.Millisecond,
			BodyDuration:  2100 * time.Millisecond,
			AckWait:       350 * time.Millisecond,
			ReceiptStage:  "remote_received",
		},
		{
			Direction:   "outgoing",
			ContentKind: "image",
			Result:      "failed",
			Reason:      "timeout",
			Path:        "unknown",
			Declared:    4096,
			Bytes:       1024,
			Duration:    30 * time.Second,
		},
		{
			Direction:    "incoming",
			ContentKind:  "text",
			Result:       "succeeded",
			Path:         "direct",
			Declared:     128,
			Bytes:        128,
			Duration:     5 * time.Millisecond,
			BodyDuration: 2 * time.Millisecond,
		},
		{
			Direction:   "incoming",
			ContentKind: "files",
			Result:      "cancelled",
			Reason:      "cancellation",
			Path:        "peer_relay",
			Declared:    1024,
			Bytes:       512,
			Duration:    100 * time.Millisecond,
		},
	}
	for i, r := range valid {
		if !r.ValidTransferLog() {
			t.Fatalf("case %d should be valid: %+v", i, r)
		}
	}

	invalid := []Record{
		{Direction: "none", ContentKind: "files", Result: "succeeded", Path: "direct"},
		{Direction: "outgoing", ContentKind: "video", Result: "succeeded", Path: "direct"},
		{Direction: "outgoing", ContentKind: "files", Result: "started", Path: "direct"},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "relay"},
		{Direction: "outgoing", ContentKind: "files", Result: "failed", Reason: "raw error text", Path: "direct"},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", ReceiptStage: "unknown"},
		{Direction: "incoming", ContentKind: "files", Result: "succeeded", Path: "direct", ReceiptStage: "remote_received"},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", Declared: -1},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", Bytes: -1},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", Duration: -time.Millisecond},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", WriteSlotWait: -time.Millisecond},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", BodyDuration: -time.Millisecond},
		{Direction: "outgoing", ContentKind: "files", Result: "succeeded", Path: "direct", AckWait: -time.Millisecond},
	}
	for i, r := range invalid {
		if r.ValidTransferLog() {
			t.Fatalf("case %d should be invalid: %+v", i, r)
		}
	}
}
