package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionAlertDialogConfirmCancel(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		open := ui.NewSignal(true)
		suppress := ui.NewSignal(false)
		field := ui.NewSignal("")
		confirmed, cancelled := false, false
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(20)).Children(func() {
				ui.Text("behind")
				k.AlertDialog(AlertDialogProps{
					Open: open, Title: "Reset?", Description: "Cannot be undone",
					ConfirmLabel: "Reset", CancelLabel: "Keep", Destructive: true,
					Suppression: &AlertSuppression{Label: "Do not ask again", Checked: suppress},
					Field:       &AlertField{Label: "Type RESET", Value: field},
					Error:       "Failed",
					OnConfirm:   func() { confirmed = true }, OnCancel: func() { cancelled = true },
				}, func() { ui.Text("Extra body") })
			})
		}
		tt := compositionTester(t, view, 700, 600)
		for _, s := range []string{"Reset?", "Cannot be undone", "Extra body", "Failed", "Keep"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		if err := tt.Click("Do not ask again"); err != nil || !suppress.Peek() {
			t.Fatalf("suppression: %v %v", err, suppress.Peek())
		}
		if err := tt.Click("Reset"); err != nil || !confirmed || open.Peek() {
			t.Fatalf("confirm: %v confirmed=%v open=%v", err, confirmed, open.Peek())
		}
		open.Set(true)
		tt.Frame()
		if err := tt.Click("Keep"); err != nil || !cancelled || open.Peek() {
			t.Fatalf("cancel: %v cancelled=%v open=%v", err, cancelled, open.Peek())
		}
	})
}

func scenarioCompositionAlertDialogEscapeAndBusy(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		open, busy := ui.NewSignal(true), ui.NewSignal("")
		var ctx *ui.Context
		view := func() {
			ctx = ui.Current()
			k.Apply()
			k.AlertDialog(AlertDialogProps{
				Open: open, Title: "T", ConfirmLabel: "OK", CancelLabel: "No", ReadBusyLabel: busy.Get,
				ConfirmDisabled: false,
			}, nil)
		}
		tt := compositionTester(t, view, 700, 600)
		busy.Set("Working")
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !open.Peek() || !tt.HasText("Working") {
			t.Fatal("busy alert was dismissed")
		}
		busy.Set("")
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		if open.Peek() {
			t.Fatal("Escape did not close the idle alert")
		}
		// A single asynchronous completion update must be able to clear both
		// BusyLabel and Open; the prior busy frame must not resurrect the dialog.
		ctx.Post(func() { open.Set(true); busy.Set("Working") })
		tt.Frame()
		ctx.Post(func() { open.Set(false); busy.Set("") })
		tt.Frame()
		if open.Peek() {
			t.Fatal("completed work reopened the idle alert")
		}

	})
}

func scenarioCompositionAlertDialogConfirmDisabled(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		open := ui.NewSignal(true)
		confirmed := false
		view := func() {
			k.Apply()
			k.AlertDialog(AlertDialogProps{Open: open, Title: "T", ConfirmLabel: "OK",
				CancelLabel: "No", ConfirmDisabled: true, OnConfirm: func() { confirmed = true }}, nil)
		}
		tt := compositionTester(t, view, 700, 600)
		_ = tt.Click("OK")
		if confirmed || !open.Peek() {
			t.Fatal("disabled confirm acted")
		}
	})
}
