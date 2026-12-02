package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func qpFloat(v float64) *float64 { return &v }
func qpBool(v bool) *bool        { return &v }

func TestValidateQuickPanelSample(t *testing.T) {
	t.Parallel()

	valid := []QuickPanelSample{
		{Event: "open_attempt", Trigger: "hotkey", Warmth: "warm", Action: "toggle", Result: "succeeded"},
		{Event: "open_attempt", Trigger: "cli", Warmth: "cold", Action: "open", Result: "failed", Code: "launch_failed"},
		{Event: "open_duration", Milestone: "first_frame", Trigger: "hotkey", Warmth: "warm", DurationSeconds: qpFloat(0.08)},
		{Event: "open_stage", Stage: "placement", Warmth: "warm", PlacementMode: "caret", PlacementFallback: "caret_to_cursor", DurationSeconds: qpFloat(0.02)},
		{Event: "open_slow", Stage: "focus_wait", Warmth: "cold"},
		{Event: "action_result", Kind: "paste", Result: "dispatched"},
		{Event: "action_result", Kind: "copy", Result: "succeeded"},
		{Event: "action_result", Kind: "paste", Result: "failed", Reason: "permission"},
		{Event: "action_duration", Kind: "paste", Stage: "focus_return", Result: "dispatched", DurationSeconds: qpFloat(0.04)},
		{Event: "session", Outcome: "pasted", UsedSearch: qpBool(true), UsedFilter: qpBool(false), DurationSeconds: qpFloat(2.5)},
		{Event: "search", Mode: "remote_query", Result: "succeeded", DurationSeconds: qpFloat(0.03)},
		{Event: "preview", ContentKind: "image", Result: "succeeded", DurationSeconds: qpFloat(0.06)},
	}
	for i, s := range valid {
		cp := s
		if !ValidateQuickPanelSample(&cp) {
			t.Fatalf("case %d (%s) should be valid: %+v", i, s.Event, s)
		}
	}

	invalid := []QuickPanelSample{
		{Event: ""},
		{Event: "unknown"},
		{Event: "open_attempt", Trigger: "bad", Warmth: "warm", Action: "open", Result: "succeeded"},
		{Event: "open_attempt", Trigger: "hotkey", Warmth: "warm", Action: "open", Result: "failed", Code: "none"},
		{Event: "open_attempt", Trigger: "hotkey", Warmth: "warm", Action: "open", Result: "succeeded", Code: "timeout"},
		{Event: "open_duration", Milestone: "first_frame", Trigger: "hotkey", Warmth: "warm", DurationSeconds: qpFloat(-0.1)},
		{Event: "open_stage", Stage: "placement", Warmth: "warm", PlacementMode: "top", DurationSeconds: qpFloat(0.01)},
		{Event: "action_result", Kind: "paste", Result: "succeeded"},
		{Event: "action_result", Kind: "copy", Result: "dispatched"},
		{Event: "action_result", Kind: "paste", Result: "failed", Reason: "none"},
		{Event: "action_duration", Kind: "paste", Stage: "unknown", Result: "dispatched", DurationSeconds: qpFloat(0.01)},
		{Event: "session", Outcome: "pasted", UsedSearch: qpBool(true), DurationSeconds: qpFloat(1.0)},
		{Event: "search", Mode: "unknown", Result: "succeeded", DurationSeconds: qpFloat(0.01)},
		{Event: "preview", ContentKind: "video", Result: "succeeded", DurationSeconds: qpFloat(0.01)},
	}
	for i, s := range invalid {
		cp := s
		if ValidateQuickPanelSample(&cp) {
			t.Fatalf("case %d (%s) should be invalid: %+v", i, s.Event, s)
		}
	}
}

func TestRecordDesktopQuickPanelSampleLocalDebugLogAndCLITemporary(t *testing.T) {
	t.Parallel()

	var logged [][]byte
	cfg := Config{Logging: Logging{Level: "debug"}}

	c := New(Options{
		Dir:          t.TempDir(),
		Config:       cfg,
		ServiceName:  "unicd",
		Version:      "dev",
		CLITemporary: true,
		LocalOutput: func(b []byte) {
			logged = append(logged, append([]byte(nil), b...))
		},
	})
	defer c.Close(context.Background())

	if err := c.RecordDesktopQuickPanelSample(QuickPanelSample{
		Event:           "open_stage",
		Stage:           "placement",
		Warmth:          "warm",
		PlacementMode:   "caret",
		DurationSeconds: qpFloat(0.015),
	}); err != nil {
		t.Fatalf("RecordDesktopQuickPanelSample failed: %v", err)
	}

	// Invalid sample increments dropped invalid_record counter and returns error.
	if err := c.RecordDesktopQuickPanelSample(QuickPanelSample{Event: "bad"}); err == nil {
		t.Fatal("expected error for invalid sample")
	}

	c.Close(context.Background())

	var found bool
	for _, line := range logged {
		if !bytes.Contains(line, []byte(`"desktop.quick_panel"`)) {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			t.Fatalf("invalid json log: %v", err)
		}
		if obj["msg"] == "desktop.quick_panel" && obj["stage"] == "placement" && obj["placement_mode"] == "caret" && obj["duration_ms"] == float64(15) {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected desktop.quick_panel local DEBUG log, got %d lines", len(logged))
	}
}
