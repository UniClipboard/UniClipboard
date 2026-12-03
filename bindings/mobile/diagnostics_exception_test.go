package mobile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMobileRecordExceptionValidationAndPending(t *testing.T) {
	dir := t.TempDir()
	cfg, err := json.Marshal(map[string]any{"data_dir": dir, "device_name": "TestMobile"})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(string(cfg))
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer func() { _ = eng.Close(nil) }()

	if err := eng.RecordException(`{"type":"js.Error","unknown":1}`); err == nil {
		t.Fatal("expected error for unknown JSON field")
	}
	if err := eng.RecordException(`{}`); err == nil {
		t.Fatal("expected error for missing type")
	}
	if err := eng.RecordException(`{"type":"js.TypeError","handled":true,"frames":[{"function":"App","filename":"src/App.tsx","lineno":12,"platform":"javascript","lang":"javascript"}]}`); err != nil {
		t.Fatalf("expected handled exception accepted when telemetry disabled (no-op), got %v", err)
	}

	// Enable telemetry and verify unhandled JS crash writes a sanitized pending file.
	if _, err := eng.SetTelemetryEnabled(true); err != nil {
		t.Fatalf("SetTelemetryEnabled(true) failed: %v", err)
	}
	payload := `{"type":"js.TypeError","value":"secret-mobile-clipboard","handled":false,"frames":[{"function":"render","filename":"/Users/dev/app/src/Home.tsx","lineno":42,"platform":"javascript","lang":"javascript"}]}`
	if err := eng.RecordException(payload); err != nil {
		t.Fatalf("RecordException failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "logs"))
	if err != nil {
		t.Fatalf("ReadDir logs failed: %v", err)
	}
	foundPending := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "crash-pending-") {
			foundPending = true
			raw, err := os.ReadFile(filepath.Join(dir, "logs", entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "secret-mobile-clipboard") || strings.Contains(string(raw), "/Users/dev") {
				t.Fatalf("pending mobile crash leaked sensitive text: %s", string(raw))
			}
		}
	}
	if !foundPending {
		t.Fatal("expected unhandled mobile JS exception to persist pending crash file")
	}
}
