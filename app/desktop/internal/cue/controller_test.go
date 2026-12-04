package cue

import (
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/quickopen"
)

func TestControllerCountdownHoverAndInPlaceRefresh(t *testing.T) {
	var keepAlives []string
	ctrl := NewController(5*time.Second, "Space", func(id string) {
		keepAlives = append(keepAlives, id)
	})
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	slot1 := api.CueSlot{
		CueID:       "cue-1",
		HistoryID:   "hist-1",
		Actions:     []api.CueActionItem{{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: "打开网页", Icon: "globe"}},
		ExpiresAtMs: t0.Add(5 * time.Second).UnixMilli(),
	}
	ctrl.Update(slot1, t0)

	// Advance 2s -> 3s remaining, not expired.
	if ctrl.Tick(t0.Add(2 * time.Second)) {
		t.Fatal("should not expire after 2s")
	}
	snap := ctrl.Snapshot()
	if snap.Progress < 0.55 || snap.Progress > 0.65 {
		t.Fatalf("unexpected progress after 2s: %v", snap.Progress)
	}

	// Hover pauses countdown and triggers one keepalive.
	ctrl.SetHovered(true, t0.Add(2*time.Second))
	if len(keepAlives) != 1 || keepAlives[0] != "cue-1" {
		t.Fatalf("expected 1 keepalive for cue-1, got %v", keepAlives)
	}
	if ctrl.Tick(t0.Add(10 * time.Second)) {
		t.Fatal("countdown must stay paused while hovered")
	}
	// Leaving resumes countdown with remaining 3s.
	ctrl.SetHovered(false, t0.Add(10*time.Second))
	if ctrl.Tick(t0.Add(12 * time.Second)) {
		t.Fatal("should still have 1s remaining after leaving hover")
	}
	if !ctrl.Tick(t0.Add(13*time.Second + 10*time.Millisecond)) {
		t.Fatal("should expire after remaining 3s elapse")
	}

	// In-place refresh replaces slot, resets countdown, increments PulseSeq.
	slot2 := api.CueSlot{
		CueID:       "cue-2",
		HistoryID:   "hist-2",
		Actions:     []api.CueActionItem{{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: "打开网页"}},
		ExpiresAtMs: t0.Add(20 * time.Second).UnixMilli(),
	}
	ctrl.Update(slot2, t0.Add(15*time.Second))
	snap2 := ctrl.Snapshot()
	if snap2.Slot == nil || snap2.Slot.CueID != "cue-2" || snap2.PulseSeq != 2 {
		t.Fatalf("unexpected refreshed snapshot: %+v", snap2)
	}
}

func TestExecuteOpenEffectValidation(t *testing.T) {
	var gotTarget, gotValue string
	restore := SetOpenEffectForTest(func(target, val string) error {
		gotTarget, gotValue = target, val
		return nil
	})
	defer restore()

	if err := ExecuteOpenEffect(quickopen.TargetURI, "https://uniclipboard.app/docs"); err != nil {
		t.Fatalf("valid https rejected: %v", err)
	}
	if gotTarget != "uri" || gotValue != "https://uniclipboard.app/docs" {
		t.Fatalf("got = (%q, %q)", gotTarget, gotValue)
	}

	if err := ExecuteOpenEffect(quickopen.TargetURI, "vscode://file/tmp/a.go"); err != nil {
		t.Fatalf("valid allowlisted app scheme rejected: %v", err)
	}

	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "ftp://example.com", "https://example.com/a\nb"} {
		gotValue = ""
		if err := ExecuteOpenEffect(quickopen.TargetURI, bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
		if gotValue != "" {
			t.Errorf("opener invoked for invalid URI %q", bad)
		}
	}
}
