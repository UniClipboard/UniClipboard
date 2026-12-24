package desktopui

import (
	"sync"
	"testing"
	"time"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/internal/observability"
)

func TestQPTelemetryMilestonesSearchPreviewAndSession(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var samples []observability.QuickPanelSample
	emit := func(s observability.QuickPanelSample) {
		mu.Lock()
		samples = append(samples, s)
		mu.Unlock()
	}

	recvAt := time.Now().Add(-5 * time.Millisecond)
	qt := newQPTelemetry(emit, OpenTelemetryMeta{
		Trigger:         "hotkey",
		Warmth:          "cold",
		Action:          "toggle",
		PreIPCNs:        int64(20 * time.Millisecond),
		TargetCaptureNs: int64(4 * time.Millisecond),
		ProcessLaunchNs: int64(14 * time.Millisecond),
		IPCReceivedAt:   recvAt,
	})
	qt.recordPlacement(3*time.Millisecond, "caret")
	qt.markHistoryLoadStart()
	qt.recordWindowCreate(8 * time.Millisecond)
	// First frame without focus yet -> first_frame milestone only.
	qt.onFrame(false, false, false)
	// Next frame with focus -> input_ready milestone + focus_wait stage.
	qt.onFrame(true, true, false)
	qt.onHistoryReady(false)

	qt.onSearchStart("remote_query")
	qt.onSearchEnd("succeeded")
	qt.onPreviewStart("h1", panelmodel.Image)
	qt.onPreviewReady("h1")

	qt.setOutcome("pasted")
	qt.closeSession("dismissed_escape")

	mu.Lock()
	defer mu.Unlock()

	milestones := map[string]bool{}
	stages := map[string]bool{}
	var sawOpenAttempt, sawSearch, sawPreview, sawSession bool
	for _, s := range samples {
		cp := s
		if !observability.ValidateQuickPanelSample(&cp) {
			t.Fatalf("emitted invalid sample: %+v", s)
		}
		switch s.Event {
		case "open_duration":
			milestones[s.Milestone] = true
			if *s.DurationSeconds < 0.02 {
				t.Fatalf("expected stitched duration >= 20ms preIPC, got %v", *s.DurationSeconds)
			}
		case "open_stage":
			stages[s.Stage] = true
		case "open_attempt":
			if s.Result == "succeeded" && s.Trigger == "hotkey" && s.Warmth == "cold" {
				sawOpenAttempt = true
			}
		case "search":
			if s.Mode == "remote_query" && s.Result == "succeeded" {
				sawSearch = true
			}
		case "preview":
			if s.ContentKind == "image" && s.Result == "succeeded" {
				sawPreview = true
			}
		case "session":
			if s.Outcome == "pasted" && s.UsedSearch != nil && *s.UsedSearch && s.UsedFilter != nil && !*s.UsedFilter {
				sawSession = true
			}
		}
	}
	for _, m := range []string{"first_frame", "input_ready", "history_ready"} {
		if !milestones[m] {
			t.Fatalf("missing milestone %s", m)
		}
	}
	for _, st := range []string{"target_capture", "process_launch", "main_dispatch", "placement", "window_create", "first_frame", "focus_wait", "history_load"} {
		if !stages[st] {
			t.Fatalf("missing stage %s", st)
		}
	}
	if !sawOpenAttempt || !sawSearch || !sawPreview || !sawSession {
		t.Fatalf("missing events: open=%v search=%v preview=%v session=%v", sawOpenAttempt, sawSearch, sawPreview, sawSession)
	}
}
