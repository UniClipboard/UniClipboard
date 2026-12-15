package cue

import (
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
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

func TestControllerReceiveToActionMorph(t *testing.T) {
	ctrl := NewController(5*time.Second, "Space", nil)
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	ctrl.UpdateReceive(ReceiveSnapshot{
		OperationID:   "op-1",
		Phase:         ReceivePhaseReceiving,
		PeerName:      "MacBook Pro",
		ContentKind:   "file",
		FileCount:     1,
		BytesReceived: 24 << 20,
		TotalBytes:    48 << 20,
		Fraction:      0.5,
	}, t0)

	if !ctrl.NeedsFastTick() {
		t.Fatal("expected NeedsFastTick=true while receiving")
	}
	if ctrl.Tick(t0.Add(2 * time.Second)) {
		t.Fatal("active receive must not expire")
	}

	// Receive finishes and a follow-up Action Cue arrives immediately.
	tDone := t0.Add(2 * time.Second)
	ctrl.UpdateReceive(ReceiveSnapshot{
		OperationID:   "op-1",
		Phase:         ReceivePhaseCompleted,
		PeerName:      "MacBook Pro",
		ContentKind:   "file",
		FileCount:     1,
		BytesReceived: 48 << 20,
		TotalBytes:    48 << 20,
		Fraction:      1,
	}, tDone)
	ctrl.Update(api.CueSlot{
		CueID:       "cue-follow",
		HistoryID:   "hist-follow",
		Actions:     []api.CueActionItem{{Key: "host.open/file", Title: "打开文件", Icon: "file"}},
		ExpiresAtMs: tDone.Add(5 * time.Second).UnixMilli(),
	}, tDone.Add(20*time.Millisecond))

	// During the 300ms green completion beat, the pill stays in completed receive mode.
	if ctrl.Tick(tDone.Add(200 * time.Millisecond)) {
		t.Fatal("should not expire during completion beat")
	}
	snap := ctrl.Snapshot()
	if !snap.IsReceiveMode() || snap.Receive.Phase != ReceivePhaseCompleted {
		t.Fatalf("expected completed receive during 300ms beat, got %+v", snap)
	}

	// At 300ms, the morph begins.
	if ctrl.Tick(tDone.Add(completedMorphDelay)) {
		t.Fatal("should not expire at morph start")
	}
	snap = ctrl.Snapshot()
	if !snap.IsMorphing() || snap.Slot == nil || snap.Slot.CueID != "cue-follow" || snap.PrevRecv == nil {
		t.Fatalf("expected active morph at 300ms, got %+v", snap)
	}
	if !ctrl.NeedsFastTick() {
		t.Fatal("expected NeedsFastTick=true during morph")
	}

	// Mid-morph (halfway through 360ms).
	ctrl.Tick(tDone.Add(completedMorphDelay + morphDuration/2))
	snap = ctrl.Snapshot()
	if !snap.IsMorphing() || snap.MorphT <= 0.4 || snap.MorphT >= 0.6 {
		t.Fatalf("expected MorphT around 0.5, got %v", snap.MorphT)
	}

	// Settled in Action Cue mode after morphDuration.
	ctrl.Tick(tDone.Add(completedMorphDelay + morphDuration + 10*time.Millisecond))
	snap = ctrl.Snapshot()
	if snap.IsMorphing() || snap.MorphT != 1 || snap.PrevRecv != nil || snap.Slot == nil {
		t.Fatalf("expected settled Action Cue after morph, got %+v", snap)
	}
	if ctrl.NeedsFastTick() {
		t.Fatal("expected NeedsFastTick=false once settled in Action Cue")
	}
}

func TestControllerReceiveOnlyAndFailedExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	ctrl := NewController(5*time.Second, "Space", nil)
	ctrl.UpdateReceive(ReceiveSnapshot{
		OperationID: "op-only",
		Phase:       ReceivePhaseCompleted,
		PeerName:    "iPhone",
		ContentKind: "image",
		TotalBytes:  12 << 20,
		Fraction:    1,
	}, t0)
	if ctrl.Tick(t0.Add(900 * time.Millisecond)) {
		t.Fatal("completed receive should hold for 1150ms")
	}
	if !ctrl.Tick(t0.Add(completedHoldDuration + 10*time.Millisecond)) {
		t.Fatal("completed receive without follow-up should expire after hold")
	}

	ctrlFail := NewController(5*time.Second, "Space", nil)
	ctrlFail.UpdateReceive(ReceiveSnapshot{
		OperationID: "op-fail",
		Phase:       ReceivePhaseFailed,
		PeerName:    "MacBook Pro",
		ContentKind: "directory",
		TotalBytes:  100 << 20,
		Fraction:    0.45,
	}, t0)
	if ctrlFail.Tick(t0.Add(1500 * time.Millisecond)) {
		t.Fatal("failed receive should hold for 2000ms")
	}
	if !ctrlFail.Tick(t0.Add(failedHoldDuration + 10*time.Millisecond)) {
		t.Fatal("failed receive should expire after hold")
	}
}

func TestShouldShowReceiveCueThreshold(t *testing.T) {
	if ShouldShowReceiveCue(nil) {
		t.Fatal("nil receive should not show")
	}
	if ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveCommitted,
		ContentKind: "file",
		FileCount:   1,
	}) {
		t.Fatal("non-receiving op should not trigger initial cue")
	}
	if ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "text",
		Progress:    engineapi.ReceiveProgress{TotalBytes: ReceiveCueMinBytes - 1},
	}) {
		t.Fatal("small text payload below threshold should not show")
	}
	if !ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "image",
		Progress:    engineapi.ReceiveProgress{TotalBytes: ReceiveCueMinBytes},
	}) {
		t.Fatal("image payload at threshold should show")
	}
	if !ShouldShowReceiveCue(&engineapi.ReceiveOperation{
		State:       engineapi.ReceiveReceiving,
		ContentKind: "file",
		FileCount:   1,
		Progress:    engineapi.ReceiveProgress{TotalBytes: 1024},
	}) {
		t.Fatal("file transfer should always show regardless of size")
	}
}
