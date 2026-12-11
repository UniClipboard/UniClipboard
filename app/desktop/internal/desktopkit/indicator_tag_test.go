package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionTagNoticeDisclosure(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var removed, acted, toastActed, dismissed int
		open := ui.NewSignal(false)
		var toasts ToastStore
		toasts.Warning("Restart needed", ToastOptions{
			ID:       "restart",
			Duration: ToastPersistent,
			Actions: []ToastAction{
				{Label: "Restart now", KeepOpen: true, OnClick: func() { toastActed++ }},
				{Label: "Busy restart", Busy: true, Disabled: true, OnClick: func() { toastActed++ }},
			},
			OnDismiss: func() { dismissed++ },
		})
		toasts.Error("Sync failed", ToastOptions{
			ID:          "err",
			Description: "Please retry",
			Duration:    ToastPersistent,
		})
		view := func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(8)).Children(func() {
				k.Tag("fin", TagProps{Color: "blue", RemoveLabel: "Remove fin", OnRemove: func() { removed++ }})
				k.Tag("dock", TagProps{Color: "green", Partial: true, Detail: "2/3", ActionLabel: "Add dock", OnActivate: func() { acted++ }})
				k.Disclosure("More", open, func() { ui.Text("Hidden body") })
			})
			k.Toaster(&toasts, ToasterProps{CloseLabel: "Close"})
		}
		tt := compositionTester(t, view, 600, 700)
		if err := tt.Click("Remove fin"); err != nil || removed != 1 {
			t.Fatalf("remove: %v %d", err, removed)
		}
		if err := tt.Click("Add dock"); err != nil || acted != 1 {
			t.Fatalf("action: %v %d", err, acted)
		}
		if tt.HasText("Hidden body") {
			t.Fatal("disclosure open initially")
		}
		if err := tt.Click("More"); err != nil || !open.Peek() {
			t.Fatalf("expand: %v %v", err, open.Peek())
		}
		tt.Frame()
		if !tt.HasText("Hidden body") {
			t.Fatal("body not shown")
		}
		if !tt.HasText("Restart needed") || !tt.HasText("Sync failed") {
			t.Fatalf("toasts not shown: %v", tt.Texts())
		}
		if err := tt.Click("Restart now"); err != nil || toastActed != 1 {
			t.Fatalf("toast action: %v %d", err, toastActed)
		}
		_ = tt.Click("Busy restart")
		if toastActed != 1 {
			t.Fatalf("disabled/busy toast action fired: %d", toastActed)
		}
		if err := tt.Click("Close"); err != nil || dismissed != 1 {
			t.Fatalf("toast close: %v %d", err, dismissed)
		}
	})
}
