package cue

import (
	"testing"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestSendSnapshotFromOperation(t *testing.T) {
	resolve := func(id engineapi.DeviceID) string {
		switch id {
		case "dev-win":
			return "工作电脑"
		case "dev-phone":
			return "我的手机"
		default:
			return ""
		}
	}

	// Single-device large-file send in progress.
	opSending := engine.Operation{
		ID:        "op-send-1",
		RequestID: "req-1",
		Kind:      engineapi.OperationSend,
		Phase:     engineapi.PhaseSending,
		Targets: []engine.TargetStatus{{
			PeerID:   "dev-win",
			TargetID: "dev-win",
			State:    engineapi.TargetSending,
			Progress: &engineapi.TransferProgress{BytesSent: 24 << 20, TotalBytes: 48 << 20},
		}},
	}
	snap, ok := SendSnapshotFromOperation(opSending, resolve, model.SendNotice{OperationID: "op-send-1"})
	if !ok || snap.Phase != model.SendPhaseSending || snap.TargetName != "工作电脑" || snap.TargetCount != 1 || snap.Indeterminate || snap.Fraction != 0.5 {
		t.Fatalf("unexpected sending snapshot: ok=%v snap=%+v", ok, snap)
	}

	// Short-content send already completed without byte progress.
	opShortDone := engine.Operation{
		ID:        "op-short",
		RequestID: "req-short",
		Kind:      engineapi.OperationSend,
		Phase:     engineapi.PhaseCompleted,
		Outcome:   engineapi.OutcomeSuccess,
		Targets: []engine.TargetStatus{{
			PeerID:   "dev-phone",
			TargetID: "dev-phone",
			State:    engineapi.TargetSent,
		}},
	}
	snap, ok = SendSnapshotFromOperation(opShortDone, resolve, model.SendNotice{})
	if !ok || snap.Phase != model.SendPhaseCompleted || snap.TargetName != "我的手机" || snap.Fraction != 1 || snap.Indeterminate {
		t.Fatalf("unexpected short completed snapshot: ok=%v snap=%+v", ok, snap)
	}

	// Multi-device partial send.
	opPartial := engine.Operation{
		ID:        "op-partial",
		RequestID: "req-partial",
		Kind:      engineapi.OperationSend,
		Phase:     engineapi.PhaseCompleted,
		Outcome:   engineapi.OutcomePartial,
		Targets: []engine.TargetStatus{
			{PeerID: "dev-win", State: engineapi.TargetSent, Progress: &engineapi.TransferProgress{BytesSent: 10 << 20, TotalBytes: 10 << 20}},
			{PeerID: "dev-phone", State: engineapi.TargetFailed, Progress: &engineapi.TransferProgress{BytesSent: 4 << 20, TotalBytes: 10 << 20}},
		},
	}
	snap, ok = SendSnapshotFromOperation(opPartial, resolve, model.SendNotice{})
	if !ok || snap.Phase != model.SendPhasePartial || snap.TargetCount != 2 || snap.SentCount != 1 || snap.FailedCount != 1 {
		t.Fatalf("unexpected partial snapshot: ok=%v snap=%+v", ok, snap)
	}

	// Cancelled send returns ok=false so the pill closes cleanly.
	opCancelled := engine.Operation{
		ID:      "op-cancel",
		Kind:    engineapi.OperationSend,
		Phase:   engineapi.PhaseCompleted,
		Outcome: engineapi.OutcomeFailed,
		Error:   &engine.Error{Code: engineapi.CodeCancelled},
	}
	if _, ok := SendSnapshotFromOperation(opCancelled, resolve, model.SendNotice{}); ok {
		t.Fatal("cancelled send must not display a failed cue")
	}
}

func TestControllerSendLifecycleAndExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	ctrl := NewController(5*time.Second, "Space", nil)

	// Active large-file send stays alive and requests fast ticks.
	ctrl.UpdateSend(model.SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       model.SendPhaseSending,
		TargetName:  "工作电脑",
		TargetCount: 1,
		BytesSent:   10 << 20,
		TotalBytes:  100 << 20,
		Fraction:    0.1,
	}, t0)
	if !ctrl.NeedsFastTick() {
		t.Fatal("expected NeedsFastTick=true during active send")
	}
	if ctrl.Tick(t0.Add(5 * time.Second)) {
		t.Fatal("active send must not expire")
	}

	// Incoming Action Cue during active send is deferred instead of interrupting progress.
	ctrl.Update(api.CueSlot{
		CueID:       "cue-defer",
		HistoryID:   "h-defer",
		Actions:     []api.CueActionItem{{Key: "host.open/url", Title: "打开链接"}},
		ExpiresAtMs: t0.Add(30 * time.Second).UnixMilli(),
	}, t0.Add(5*time.Second))
	if snap := ctrl.Snapshot(); !snap.IsSendMode() || snap.Slot != nil {
		t.Fatalf("expected active send to remain visible while Action Cue is deferred: %+v", snap)
	}

	// Complete the send -> no regression if a stale sending update arrives.
	tDone := t0.Add(6 * time.Second)
	ctrl.UpdateSend(model.SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       model.SendPhaseCompleted,
		TargetName:  "工作电脑",
		TargetCount: 1,
		SentCount:   1,
		BytesSent:   100 << 20,
		TotalBytes:  100 << 20,
		Fraction:    1,
	}, tDone)
	ctrl.UpdateSend(model.SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       model.SendPhaseSending,
		TargetName:  "工作电脑",
		TargetCount: 1,
		Fraction:    0.8,
	}, tDone.Add(10*time.Millisecond))
	if snap := ctrl.Snapshot(); snap.Send == nil || snap.Send.Phase != model.SendPhaseCompleted {
		t.Fatalf("stale sending update regressed completed send: %+v", snap)
	}

	// Short completed send without follow-up holds for sendCompletedHoldDuration then expires.
	ctrlShort := NewController(5*time.Second, "Space", nil)
	ctrlShort.UpdateSend(model.SendSnapshot{
		OperationID: "op-short",
		RequestID:   "req-short",
		Phase:       model.SendPhaseCompleted,
		TargetName:  "我的手机",
		TargetCount: 1,
		SentCount:   1,
		Fraction:    1,
	}, t0)
	if ctrlShort.Tick(t0.Add(sendCompletedHoldDuration - 100*time.Millisecond)) {
		t.Fatal("completed send expired too early")
	}
	if !ctrlShort.Tick(t0.Add(sendCompletedHoldDuration + 10*time.Millisecond)) {
		t.Fatal("completed send did not expire after hold")
	}

	// Failed send holds for failedHoldDuration then expires.
	ctrlFail := NewController(5*time.Second, "Space", nil)
	ctrlFail.UpdateSend(model.SendSnapshot{
		OperationID: "op-fail",
		Phase:       model.SendPhaseFailed,
		TargetName:  "工作电脑",
		TargetCount: 1,
		FailedCount: 1,
	}, t0)
	if ctrlFail.Tick(t0.Add(failedHoldDuration - 100*time.Millisecond)) {
		t.Fatal("failed send expired too early")
	}
	if !ctrlFail.Tick(t0.Add(failedHoldDuration + 10*time.Millisecond)) {
		t.Fatal("failed send did not expire after hold")
	}
}
