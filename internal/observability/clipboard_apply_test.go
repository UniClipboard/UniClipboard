package observability

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

func TestClipboardApplyFailureInLocalLogs(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var records [][]byte
	c := New(Options{
		Dir:    t.TempDir(),
		Config: Config{Logging: Logging{Level: "info"}},
		LocalOutput: func(line []byte) {
			mu.Lock()
			defer mu.Unlock()
			records = append(records, append([]byte(nil), line...))
		},
	})
	defer c.Close(context.Background())

	log := c.Logger()
	log.Debug("desktop.clipboard_apply", "result", "applied")
	log.Warn("desktop.clipboard_apply", "trigger", "received", "result", "failed",
		"reason", "readback_file_path_mismatch", "duration_ms", int64(1),
		"path", "private file path")
	if !c.FlushLocal(context.Background()) {
		t.Fatal("local log flush failed")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(records) != 1 {
		t.Fatalf("got %d local records, want one warning", len(records))
	}
	var record map[string]string
	if err := json.Unmarshal(records[0], &record); err != nil {
		t.Fatal(err)
	}
	if record["msg"] != "desktop.clipboard_apply" || record["trigger"] != "received" ||
		record["result"] != "failed" || record["reason"] != "readback_file_path_mismatch" ||
		record["duration_ms"] != "1" {
		t.Fatalf("unexpected clipboard apply log: %v", record)
	}
	if _, ok := record["path"]; ok {
		t.Fatal("clipboard apply log contains a path")
	}
}
