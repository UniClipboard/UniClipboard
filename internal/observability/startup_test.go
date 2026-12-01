package observability

import (
	"fmt"
	"testing"

	"github.com/uniclipboard/unic/engine"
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
			err:        &engine.Error{Code: engine.CodeIdentityMismatch, Message: "mismatch"},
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
