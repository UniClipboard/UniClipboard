package cue

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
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
	snap, ok := SendSnapshotFromOperation(opSending, resolve, cuehelper.SendNotice{OperationID: "op-send-1"})
	if !ok || snap.Phase != SendPhaseSending || snap.TargetName != "工作电脑" || snap.TargetCount != 1 || snap.Indeterminate || snap.Fraction != 0.5 {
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
	snap, ok = SendSnapshotFromOperation(opShortDone, resolve, cuehelper.SendNotice{})
	if !ok || snap.Phase != SendPhaseCompleted || snap.TargetName != "我的手机" || snap.Fraction != 1 || snap.Indeterminate {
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
	snap, ok = SendSnapshotFromOperation(opPartial, resolve, cuehelper.SendNotice{})
	if !ok || snap.Phase != SendPhasePartial || snap.TargetCount != 2 || snap.SentCount != 1 || snap.FailedCount != 1 {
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
	if _, ok := SendSnapshotFromOperation(opCancelled, resolve, cuehelper.SendNotice{}); ok {
		t.Fatal("cancelled send must not display a failed cue")
	}
}

func TestControllerSendLifecycleAndExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	ctrl := NewController(5*time.Second, "Space", nil)

	// Active large-file send stays alive and requests fast ticks.
	ctrl.UpdateSend(SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       SendPhaseSending,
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
	ctrl.UpdateSend(SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       SendPhaseCompleted,
		TargetName:  "工作电脑",
		TargetCount: 1,
		SentCount:   1,
		BytesSent:   100 << 20,
		TotalBytes:  100 << 20,
		Fraction:    1,
	}, tDone)
	ctrl.UpdateSend(SendSnapshot{
		OperationID: "op-big",
		RequestID:   "req-big",
		Phase:       SendPhaseSending,
		TargetName:  "工作电脑",
		TargetCount: 1,
		Fraction:    0.8,
	}, tDone.Add(10*time.Millisecond))
	if snap := ctrl.Snapshot(); snap.Send == nil || snap.Send.Phase != SendPhaseCompleted {
		t.Fatalf("stale sending update regressed completed send: %+v", snap)
	}

	// Short completed send without follow-up holds for sendCompletedHoldDuration then expires.
	ctrlShort := NewController(5*time.Second, "Space", nil)
	ctrlShort.UpdateSend(SendSnapshot{
		OperationID: "op-short",
		RequestID:   "req-short",
		Phase:       SendPhaseCompleted,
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
	ctrlFail.UpdateSend(SendSnapshot{
		OperationID: "op-fail",
		Phase:       SendPhaseFailed,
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

func TestRenderLivePillSendProgressAndCancel(t *testing.T) {
	const lang = "en"
	send := SendSnapshot{
		OperationID: "op-live",
		RequestID:   "req-live",
		Phase:       SendPhaseSending,
		TargetName:  "Work PC",
		TargetCount: 1,
		BytesSent:   25 << 20,
		TotalBytes:  100 << 20,
		Fraction:    0.25,
	}
	state := ui.NewSignal(PillState{Send: &send, Language: lang})
	var cancelOp, cancelReq string
	tt := ui.NewTester(func() {
		RenderLivePill(state, PillCallbacks{
			OnCancelSend: func(opID, reqID string) {
				cancelOp, cancelReq = opID, reqID
			},
		})
	}, 520, 100)
	t.Cleanup(tt.Close)

	if _, ok := tt.Find("Sending to Work PC"); !ok {
		t.Fatalf("missing send title, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("25%"); !ok {
		t.Fatalf("missing initial progress, texts=%v", tt.Texts())
	}

	next := send
	next.BytesSent = 80 << 20
	next.Fraction = 0.8
	state.Set(PillState{Send: &next, Language: lang})
	tt.Frame()
	if _, ok := tt.Find("80%"); !ok {
		t.Fatalf("send progress did not update, texts=%v", tt.Texts())
	}

	if err := tt.Click(i18n.Translate(lang, "取消发送")); err != nil {
		t.Fatalf("click cancel send: %v", err)
	}
	if cancelOp != "op-live" || cancelReq != "req-live" {
		t.Fatalf("OnCancelSend got (%q, %q), want (op-live, req-live)", cancelOp, cancelReq)
	}

	// Short completed send pill displays completion title and close button.
	done := SendSnapshot{
		OperationID: "op-short",
		Phase:       SendPhaseCompleted,
		TargetName:  "Work PC",
		TargetCount: 1,
		SentCount:   1,
		Fraction:    1,
	}
	state.Set(PillState{Send: &done, Language: lang})
	tt.Frame()
	if _, ok := tt.Find("Sent to Work PC"); !ok {
		t.Fatalf("missing completed title, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, i18n.Translate(lang, "关闭")); !ok {
		t.Fatalf("missing close button on completed send pill")
	}
}

func TestSendCueScreenshots(t *testing.T) {
	outDir := os.Getenv("UNIC_SEND_CUE_ARTIFACTS")
	if outDir == "" {
		t.Skip("set UNIC_SEND_CUE_ARTIFACTS to export Send Cue screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scenarios := []struct {
		name  string
		state PillState
	}{
		{
			name: "send-cue-progress",
			state: PillState{
				AnimTime: 0.4,
				Send: &SendSnapshot{
					OperationID: "op-prog",
					RequestID:   "req-prog",
					Phase:       SendPhaseSending,
					TargetName:  "工作电脑",
					TargetCount: 1,
					BytesSent:   30 << 20,
					TotalBytes:  48 << 20,
					Fraction:    0.625,
				},
			},
		},
		{
			name: "send-cue-completed-short",
			state: PillState{
				Send: &SendSnapshot{
					OperationID: "op-done",
					Phase:       SendPhaseCompleted,
					TargetName:  "工作电脑",
					TargetCount: 1,
					SentCount:   1,
					Fraction:    1,
				},
			},
		},
		{
			name: "send-cue-completed-multi",
			state: PillState{
				Send: &SendSnapshot{
					OperationID: "op-done-all",
					Phase:       SendPhaseCompleted,
					TargetCount: 3,
					SentCount:   3,
					Fraction:    1,
				},
			},
		},
		{
			name: "send-cue-failed",
			state: PillState{
				Send: &SendSnapshot{
					OperationID: "op-fail",
					Phase:       SendPhaseFailed,
					TargetName:  "工作电脑",
					TargetCount: 1,
					FailedCount: 1,
					BytesSent:   20 << 20,
					TotalBytes:  48 << 20,
					Fraction:    0.42,
				},
			},
		},
	}
	for _, sc := range scenarios {
		for _, dark := range []bool{false, true} {
			w, h := WindowSize(sc.state)
			bgCol := s.RGB(0xe3, 0xe8, 0xf2)
			theme := "light"
			if dark {
				bgCol = s.RGB(0x16, 0x19, 0x22)
				theme = "dark"
			}
			img := ui.Render(func() {
				c := ui.Current()
				th := *c.Theme()
				th.Dark = dark
				c.SetTheme(&th)
				ui.Box().Key("shot-bg").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bgCol)).Children(func() {
					RenderPill(sc.state, PillCallbacks{})
				})
			}, w, h, 2)
			p := filepath.Join(outDir, sc.name+"-"+theme+".png")
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
