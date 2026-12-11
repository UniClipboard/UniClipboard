package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionTransfer(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		half := 50.0
		open := ui.NewSignal(false)
		cancelledID := ""
		retriedID := ""
		retriedTarget := ""
		cleared := 0

		props := func() TransferCenterProps {
			return TransferCenterProps{
				Visible:            true,
				Open:               open,
				TriggerLabel:       "Transfers",
				Title:              "Transfer Activity",
				CountLabel:         "Active 1",
				ActiveCount:        1,
				TotalCount:         2,
				DoneCount:          1,
				FailedCount:        1,
				Direction:          TransferDirBoth,
				Tone:               StatusInfo,
				Progress:           &half,
				Badge:              "2",
				BadgeTone:          StatusInfo,
				ClearFinishedLabel: "Clear",
				CloseLabel:         "Close",
				SectionActiveLabel: "Active",
				SectionRecentLabel: "Recent",
				Tasks: []TransferTaskItem{
					{
						ID:          "rx-1",
						Direction:   TransferDirReceive,
						Kind:        TransferKindFolder,
						State:       TransferStateActive,
						Title:       "Design Assets",
						StatusText:  "50%",
						StatusTone:  StatusInfo,
						Subtitle:    "From MacBook · Direct",
						Progress:    &half,
						MetaLeft:    "5 MB / 10 MB",
						MetaRight:   "4.2 MB/s",
						CanCancel:   true,
						CancelLabel: "Discard receive",
					},
					{
						ID:                   "tx-1",
						Direction:            TransferDirSend,
						Kind:                 TransferKindFile,
						State:                TransferStateFailed,
						Title:                "release.dmg",
						TimeText:             "2m ago",
						SummaryPrefix:        "1/2 delivered · ",
						SummaryHighlight:     "Workstation No response",
						SummaryHighlightTone: StatusWarning,
						Targets: []TransferTargetRow{
							{ID: "t0", Name: "MacBook Air", Status: "Received", Tone: StatusPositive, Muted: true},
							{ID: "t1", Name: "Workstation", Status: "No response", Tone: StatusWarning, RetryTarget: "dev-ws", RetryLabel: "Resend target"},
						},
						CanRetry:    true,
						RetryLabel:  "Resend",
						CanRemove:   true,
						RemoveLabel: "Remove",
						ExpandLabel: "Toggle details",
					},
				},
				OnCancelTask:    func(id string) { cancelledID = id },
				OnRetryTask:     func(id string) { retriedID = id },
				OnRetryTarget:   func(id, target string) { retriedTarget = id + ":" + target },
				OnClearFinished: func() { cleared++ },
			}
		}

		view := func() {
			k.Apply()
			ui.Row().Style(style.Padding(40)).Children(func() {
				k.TransferCenter(props())
			})
		}

		tt := compositionTester(t, view, 800, 600)
		// Closed by default during active transfers.
		if tt.HasText("Design Assets") {
			t.Fatal("transfer popover should be closed by default")
		}
		if err := tt.Click("Transfers"); err != nil {
			t.Fatalf("click transfer trigger: %v", err)
		}
		tt.Frame()
		for _, s := range []string{"Transfer Activity", "Active", "Recent", "Design Assets", "5 MB / 10 MB · 4.2 MB/s", "release.dmg", "Workstation No response"} {
			if !tt.HasText(s) {
				t.Fatalf("popover missing %q: %v", s, tt.Texts())
			}
		}
		// Per-device breakdown is collapsed by default.
		if tt.HasText("MacBook Air") {
			t.Fatalf("device breakdown should be collapsed by default: %v", tt.Texts())
		}
		// Clicking expand reveals per-device breakdown and per-device retry.
		if err := tt.Click("Toggle details"); err != nil {
			t.Fatalf("expand click: %v", err)
		}
		tt.Frame()
		if !tt.HasText("MacBook Air") || !tt.HasText("Received") {
			t.Fatalf("expanded breakdown missing device rows: %v", tt.Texts())
		}
		if err := tt.Click("Resend target"); err != nil || retriedTarget != "tx-1:dev-ws" {
			t.Fatalf("per-target retry click: err=%v target=%q", err, retriedTarget)
		}
		if err := tt.Click("Discard receive"); err != nil || cancelledID != "rx-1" {
			t.Fatalf("cancel click: err=%v id=%q", err, cancelledID)
		}
		if err := tt.Click("Resend"); err != nil || retriedID != "tx-1" {
			t.Fatalf("retry click: err=%v id=%q", err, retriedID)
		}
		if err := tt.Click("Clear"); err != nil || cleared != 1 {
			t.Fatalf("clear finished click: err=%v cleared=%d", err, cleared)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if tt.HasText("Design Assets") {
			t.Fatal("Escape did not close the transfer popover")
		}

		// Hidden state renders nothing.
		hidden := ui.NewSignal(false)
		compositionTester(t, func() {
			k.Apply()
			k.TransferCenter(TransferCenterProps{Visible: false, Open: hidden, TriggerLabel: "Transfers"})
		}, 200, 200).Frame()
	})
}
