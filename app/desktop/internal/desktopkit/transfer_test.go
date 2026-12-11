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
		filter := ui.NewSignal("all")
		cancelledID := ""
		retriedID := ""
		cleared := 0

		props := func() TransferCenterProps {
			return TransferCenterProps{
				Visible:            true,
				Open:               open,
				Filter:             filter,
				TriggerLabel:       "Transfers",
				Title:              "Transfer Tasks",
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
				ClearFinishedLabel: "Clear finished",
				CloseLabel:         "Close",
				TabAllLabel:        "All",
				TabActiveLabel:     "Active",
				TabDoneLabel:       "Done",
				FooterLeft:         "1 receiving · 1 sending",
				FooterRight:        "Closing keeps transfers running",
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
						ID:         "tx-1",
						Direction:  TransferDirSend,
						Kind:       TransferKindFile,
						State:      TransferStateFailed,
						Title:      "release.dmg",
						StatusText: "Failed",
						StatusTone: StatusCritical,
						Subtitle:   "Delivered 0/1",
						Targets: []TransferTargetRow{
							{ID: "t1", Name: "Workstation", Status: "Failed", Tone: StatusCritical, Progress: 30, Reason: "Connection timed out"},
						},
						CanRetry:    true,
						RetryLabel:  "Retry",
						CanRemove:   true,
						RemoveLabel: "Remove",
					},
				},
				OnCancelTask:    func(id string) { cancelledID = id },
				OnRetryTask:     func(id string) { retriedID = id },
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
		for _, s := range []string{"Transfer Tasks", "Design Assets", "5 MB / 10 MB", "release.dmg", "Connection timed out"} {
			if !tt.HasText(s) {
				t.Fatalf("popover missing %q: %v", s, tt.Texts())
			}
		}
		if err := tt.Click("Discard receive"); err != nil || cancelledID != "rx-1" {
			t.Fatalf("cancel click: err=%v id=%q", err, cancelledID)
		}
		if err := tt.Click("Retry"); err != nil || retriedID != "tx-1" {
			t.Fatalf("retry click: err=%v id=%q", err, retriedID)
		}
		if err := tt.Click("Clear finished"); err != nil || cleared != 1 {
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
