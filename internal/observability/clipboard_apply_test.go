package observability

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
)

func TestCaptureFailureCodes(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"cancelled", "closed", "timeout"} {
		attr, ok := safeCaptureAttr(slog.String("code", code))
		if !ok || attr.Value.String() != code {
			t.Errorf("missing capture code %q", code)
		}
	}
	if _, ok := safeCaptureAttr(slog.String("code", "raw error")); ok {
		t.Fatal("capture code allowed free text")
	}
}

func TestCaptureImageFields(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"image_reads", "image_imports", "image_observations", "image_persisted"} {
		if attr, ok := safeCaptureAttr(slog.Int64(name, 3)); !ok || attr.Value.String() != "3" {
			t.Errorf("missing count %s", name)
		}
	}
	if _, ok := safeCaptureAttr(slog.String("content_kind", "image")); !ok {
		t.Fatal("missing image category")
	}
	for _, attr := range []slog.Attr{
		slog.String("content_kind", "arbitrary"),
		slog.String("history_id", "private"),
		slog.String("image_reads", "private"),
		slog.Int64("image_reads", -1),
	} {
		if _, ok := safeCaptureAttr(attr); ok {
			t.Errorf("unexpected capture attribute %s", attr.Key)
		}
	}
}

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
