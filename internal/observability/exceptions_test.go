package observability

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSanitizeExceptionFields(t *testing.T) {
	if got := SanitizeExceptionValue("runtime error: invalid memory address or nil pointer dereference"); got != "runtime error: invalid memory address or nil pointer dereference" {
		t.Fatalf("unexpected nil-deref value: %q", got)
	}
	if got := SanitizeExceptionValue("runtime error: index out of range [42] with length 3"); got != "runtime error: index out of range" {
		t.Fatalf("unexpected index value: %q", got)
	}
	if got := SanitizeExceptionValue("super-secret-clipboard-password-12345"); got != "redacted" {
		t.Fatalf("expected redacted, got %q", got)
	}
	if got := SanitizeExceptionValue("invalid_argument"); got != "invalid_argument" {
		t.Fatalf("expected engine code preserved, got %q", got)
	}

	if got := SanitizeExceptionFilename(`/Users/alice/code/github.com/uniclipboard/unic/engine/pipeline.go`); got != "github.com/uniclipboard/unic/engine/pipeline.go" {
		t.Fatalf("unexpected unix module path: %q", got)
	}
	if got := SanitizeExceptionFilename(`C:\Users\bob\work\github.com\uniclipboard\unic\internal\store\db.go`); got != "github.com/uniclipboard/unic/internal/store/db.go" {
		t.Fatalf("unexpected windows module path: %q", got)
	}
	if got := SanitizeExceptionFilename(`/home/mark/private/secret.go`); got != "secret.go" {
		t.Fatalf("unexpected absolute path fallback: %q", got)
	}
	if got := SanitizeExceptionType("runtime.Panic"); got != "runtime.Panic" {
		t.Fatalf("unexpected valid type: %q", got)
	}
	if got := SanitizeExceptionType("bad type with spaces / clipboard"); got != "UnknownException" {
		t.Fatalf("unexpected sanitized type: %q", got)
	}
}

func TestParseGoCrashReport(t *testing.T) {
	raw := []byte(`panic: private-clipboard-secret-token

goroutine 1 [running]:
github.com/uniclipboard/unic/engine.(*Engine).Commit(0x14000123400, {0x102a, 0x20})
	/Users/alice/src/github.com/uniclipboard/unic/engine/submission.go:142 +0x88
main.runDaemon()
	/Users/alice/src/github.com/uniclipboard/unic/app/service/cmd/unicd/daemon.go:55 +0x24

goroutine 2 [sleep]:
runtime.gopark()
	/usr/local/go/src/runtime/proc.go:400 +0x10
`)
	ts := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	report, ok := ParseGoCrashReport(raw, "cli", "unicd", ts)
	if !ok {
		t.Fatal("expected crash report to parse")
	}
	if report.Handled {
		t.Fatal("expected handled=false for fatal crash")
	}
	if report.Value != "redacted" {
		t.Fatalf("expected secret panic text redacted, got %q", report.Value)
	}
	if len(report.Frames) != 2 {
		t.Fatalf("expected 2 frames from crashing goroutine, got %d", len(report.Frames))
	}
	// Canonical bottom-up order: caller first, crash site last.
	if report.Frames[0].Filename != "github.com/uniclipboard/unic/app/service/cmd/unicd/daemon.go" || report.Frames[0].LineNo != 55 {
		t.Fatalf("unexpected bottom frame: %+v", report.Frames[0])
	}
	if report.Frames[1].Filename != "github.com/uniclipboard/unic/engine/submission.go" || report.Frames[1].LineNo != 142 || !report.Frames[1].InApp {
		t.Fatalf("unexpected top frame: %+v", report.Frames[1])
	}
}

func TestExceptionExportSanitizationAndCrashPickup(t *testing.T) {
	var mu sync.Mutex
	var received []map[string]any
	var rawBodies []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/batch/" {
			var batch struct {
				Batch []map[string]any `json:"batch"`
			}
			if err := json.Unmarshal(body, &batch); err == nil {
				mu.Lock()
				rawBodies = append(rawBodies, string(body))
				received = append(received, batch.Batch...)
				mu.Unlock()
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	crashFile := filepath.Join(logsDir, "crash-unicd-999999-1.txt")
	crashDump := `panic: secret-crash-clipboard-canary

goroutine 1 [running]:
github.com/uniclipboard/unic/engine.(*Engine).Start()
	/Users/alice/github.com/uniclipboard/unic/engine/engine.go:88 +0x12
`
	if err := os.WriteFile(crashFile, []byte(crashDump), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.Telemetry.Enabled = true
	cfg.Telemetry.Endpoint = srv.URL + "/i"
	cfg.Telemetry.Logs.Enabled = false
	cfg.Telemetry.Metrics.Enabled = false
	cfg.Telemetry.Traces.Enabled = false
	cfg.Telemetry.Analytics.Enabled = true

	ctrl := New(Options{
		Dir:               dir,
		Config:            cfg,
		ServiceName:       "unicd",
		Version:           "2.0.0-test",
		Token:             func(context.Context) (string, error) { return "phc_test_only_token", nil },
		AnalyticsInterval: 50 * time.Millisecond,
	})
	defer ctrl.Close(context.Background())

	ctrl.StartProduct("cli")

	// Live handled exception + duplicate within cooldown (second should be dropped).
	rep := ExceptionReport{
		Product:     "desktop",
		ProcessRole: "gui",
		Type:        "runtime.Panic",
		Value:       "secret-live-clipboard-canary",
		Handled:     true,
		Fingerprint: "desktop.gui.test",
		Frames: []ExceptionFrame{
			{Function: "main.guiBoom", Filename: "/Users/alice/github.com/uniclipboard/unic/app/desktop/cmd/unic-desktop/main.go", LineNo: 99, Platform: "go", Lang: "go"},
		},
	}
	if err := ctrl.RecordException(rep); err != nil {
		t.Fatalf("RecordException failed: %v", err)
	}
	if err := ctrl.RecordException(rep); err != nil {
		t.Fatalf("second RecordException failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		excCount := 0
		for _, ev := range received {
			if ev["event"] == "$exception" {
				excCount++
			}
		}
		mu.Unlock()
		if excCount >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	var exceptions []map[string]any
	for _, ev := range received {
		if ev["event"] == "$exception" {
			exceptions = append(exceptions, ev)
		}
	}
	if len(exceptions) != 2 {
		t.Fatalf("expected exactly 2 $exception events (1 crash pickup + 1 deduplicated live), got %d", len(exceptions))
	}
	for _, body := range rawBodies {
		for _, canary := range []string{"secret-crash-clipboard-canary", "secret-live-clipboard-canary", "/Users/alice"} {
			if strings.Contains(body, canary) {
				t.Fatalf("batch body leaked %q: %s", canary, body)
			}
		}
	}
	if _, err := os.Stat(crashFile); !os.IsNotExist(err) {
		t.Fatalf("expected crash file to be deleted after pickup, err=%v", err)
	}
}

func TestExceptionLimiterAndPendingCleanup(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	lim := newExceptionLimiter(10*time.Minute, 3)

	// Same fingerprint blocked during cooldown.
	if !lim.allow("fp-a", now) {
		t.Fatal("first fp-a should be allowed")
	}
	if lim.allow("fp-a", now.Add(5*time.Minute)) {
		t.Fatal("duplicate fp-a within cooldown should be blocked")
	}
	if !lim.allow("fp-a", now.Add(11*time.Minute)) {
		t.Fatal("fp-a after cooldown should be allowed")
	}
	// Hourly cap of 3 reached after one more distinct fingerprint.
	if !lim.allow("fp-b", now.Add(12*time.Minute)) {
		t.Fatal("fp-b should be allowed (3rd in hour)")
	}
	if lim.allow("fp-c", now.Add(13*time.Minute)) {
		t.Fatal("fp-c should be blocked by hourly cap")
	}
	// After 1 hour passes from first event, slot frees up.
	if !lim.allow("fp-c", now.Add(61*time.Minute)) {
		t.Fatal("fp-c should be allowed after hourly window slides")
	}

	// Verify WritePendingException + ClearPendingCrashes.
	dir := t.TempDir()
	err := WritePendingException(dir, ExceptionReport{
		Product:     "desktop",
		ProcessRole: "gui",
		Type:        "runtime.Panic",
		Value:       "my-secret-clipboard-text",
		Handled:     true,
		Frames: []ExceptionFrame{
			{Function: "main.boom", Filename: "/Users/secret/app/main.go", LineNo: 10, Platform: "go", Lang: "go"},
		},
	})
	if err != nil {
		t.Fatalf("WritePendingException failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "logs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 pending crash file, got %d (err=%v)", len(entries), err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "logs", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "my-secret-clipboard-text") || strings.Contains(string(raw), "/Users/secret") {
		t.Fatalf("pending crash file leaked unsanitized data: %s", string(raw))
	}
	ClearPendingCrashes(dir)
	entries, _ = os.ReadDir(filepath.Join(dir, "logs"))
	if len(entries) != 0 {
		t.Fatalf("expected ClearPendingCrashes to remove all pending files, left %d", len(entries))
	}
}

func TestFilterExceptionBatchEventPrivacy(t *testing.T) {
	raw := json.RawMessage(`{
		"type": "capture",
		"event": "$exception",
		"uuid": "11111111-1111-4111-8111-111111111111",
		"timestamp": "2026-12-03T12:00:00Z",
		"properties": {
			"distinct_id": "wrong-id",
			"$lib": "posthog-go",
			"$lib_version": "1.42.0",
			"$os": "Darwin",
			"$process_person_profile": true,
			"$geoip_disable": false,
			"product": "desktop",
			"process_role": "gui",
			"$exception_fingerprint": "desktop.gui.panic",
			"$exception_list": [{
				"type": "runtime.Panic",
				"value": "secret-clipboard-content",
				"mechanism": {"handled": true, "synthetic": false},
				"stacktrace": {
					"type": "raw",
					"frames": [{
						"filename": "/Users/mark/github.com/uniclipboard/unic/app/desktop/cmd/unic-desktop/main.go",
						"lineno": 42,
						"function": "main.runDesktop",
						"in_app": true,
						"platform": "go",
						"lang": "go",
						"instruction_addr": "0xdeadbeef"
					}]
				}
			}]
		}
	}`)
	filtered, err := filterExceptionBatchEvent(raw, "anon-id-1234567890abcdef12345678")
	if err != nil {
		t.Fatalf("filterExceptionBatchEvent failed: %v", err)
	}
	s := string(filtered)
	for _, forbidden := range []string{"secret-clipboard-content", "/Users/mark", "$lib", "$os", "0xdeadbeef", "wrong-id"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("filtered exception event leaked %q: %s", forbidden, s)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(filtered, &out); err != nil {
		t.Fatal(err)
	}
	props := out["properties"].(map[string]any)
	if props["$process_person_profile"] != false || props["$geoip_disable"] != true {
		t.Fatalf("expected personless/no-geoip enforced: %+v", props)
	}
	if props["distinct_id"] != "anon-id-1234567890abcdef12345678" {
		t.Fatalf("expected identity enforced: %v", props["distinct_id"])
	}
	_ = context.Background()
}
