package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/startuptrace"
)

type testStartupCodeError string

func (e testStartupCodeError) Error() string            { return string(e) }
func (e testStartupCodeError) StartupErrorCode() string { return string(e) }

func TestStartupOutcomeCategorizesPluginAndIdentityErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantResult string
		wantCode   string
	}{
		{
			name:       "wrapped plugin platform mismatch",
			err:        fmt.Errorf("host open: %w", testStartupCodeError("plugin_platform_mismatch")),
			wantResult: "failed",
			wantCode:   "plugin_platform_mismatch",
		},
		{
			name:       "plugin unavailable",
			err:        testStartupCodeError("plugin_unavailable"),
			wantResult: "failed",
			wantCode:   "plugin_unavailable",
		},
		{
			name:       "unlisted custom startup code falls back to unavailable",
			err:        testStartupCodeError("raw_secret_code"),
			wantResult: "failed",
			wantCode:   "unavailable",
		},
		{
			name:       "engine identity mismatch",
			err:        &engine.Error{Code: engineapi.CodeIdentityMismatch, Message: "mismatch"},
			wantResult: "failed",
			wantCode:   "identity_mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, code := startupOutcome(tc.err)
			if res != tc.wantResult || code != tc.wantCode {
				t.Fatalf("startupOutcome(%v) = (%q, %q), want (%q, %q)", tc.err, res, code, tc.wantResult, tc.wantCode)
			}
		})
	}
}

func TestWithStartupLogRecordsSubPhasesViaStartupTrace(t *testing.T) {
	dir := t.TempDir()
	ctx, closeLog := WithStartupLog(context.Background(), dir, StartupDaemon)

	phases := []string{
		"cli_login_check",
		"host_plugins_discover",
		"store_open",
		"history_open",
		"identity_open",
		"plugins_load",
		"cache_open",
		"startup_cleanup",
	}
	for _, phase := range phases {
		end := startuptrace.Phase(ctx, phase)
		end(nil)
	}
	// Unknown phases must be dropped by the allowlist.
	endUnknown := startuptrace.Phase(ctx, "unlisted_phase")
	endUnknown(nil)
	closeLog()

	entries, err := filepath.Glob(filepath.Join(dir, "logs", "segment-*.jsonl"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected startup log segment in %s, err=%v", dir, err)
	}
	seen := map[string]int{}
	for _, path := range entries {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec struct {
				Message string `json:"msg"`
				Phase   string `json:"phase"`
				Result  string `json:"result"`
			}
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("unmarshal %q: %v", line, err)
			}
			if rec.Message == "desktop.startup" {
				seen[rec.Phase+":"+rec.Result]++
			}
		}
	}
	for _, phase := range phases {
		if seen[phase+":started"] != 1 || seen[phase+":succeeded"] != 1 {
			t.Fatalf("phase %q missing started/succeeded records: %v", phase, seen)
		}
	}
	if seen["unlisted_phase:started"] != 0 {
		t.Fatalf("unlisted phase must not be recorded: %v", seen)
	}
}
