package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLightweightCloseDialogAndServiceStopper(t *testing.T) {
	t.Run("confirm without suppression keeps prompt enabled", func(t *testing.T) {
		desktop, d := newTestAboutLive(t)
		snapshot := *fixtureSession(d.live).Settings.Current()
		snapshot.Config.Desktop.Mode = "lightweight"
		fixtureSession(d.live).Settings.Observe(snapshot)
		var calls []bool
		desktop.SetLightweightCloseHandler(false, func(dontAskAgain bool) {
			calls = append(calls, dontAskAgain)
		})
		if desktop.RequestLightweightClose() {
			t.Fatal("expected RequestLightweightClose to open dialog")
		}
		tt := ui.NewTesterWith(desktop.View, 1100, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		if _, ok := tt.AccessByRole(ui.RoleDialog, "轻量模式已开启"); !ok {
			t.Fatal("expected lightweight close dialog to be open")
		}
		if err := tt.Click("知道了"); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || calls[0] {
			t.Fatalf("calls = %v, want [false]", calls)
		}
		if desktop.RequestLightweightClose() {
			t.Fatal("expected prompt to remain active when suppression was not checked")
		}
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleDialog, "轻量模式已开启"); !ok {
			t.Fatal("second close request did not reopen the dialog")
		}
	})

	t.Run("confirm with suppression disables future prompts", func(t *testing.T) {
		desktop, d := newTestAboutLive(t)
		snapshot := *fixtureSession(d.live).Settings.Current()
		snapshot.Config.Desktop.Mode = "lightweight"
		fixtureSession(d.live).Settings.Observe(snapshot)
		var calls []bool
		desktop.SetLightweightCloseHandler(false, func(dontAskAgain bool) {
			calls = append(calls, dontAskAgain)
		})
		if desktop.RequestLightweightClose() {
			t.Fatal("expected RequestLightweightClose to open dialog")
		}
		tt := ui.NewTesterWith(desktop.View, 1100, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		if err := tt.Click("不再提示"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("知道了"); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 || !calls[0] {
			t.Fatalf("calls = %v, want [true]", calls)
		}
		if !desktop.RequestLightweightClose() {
			t.Fatal("expected future RequestLightweightClose calls to proceed without prompting")
		}
	})

	t.Run("switch back to normal mode updates config and keeps window open", func(t *testing.T) {
		desktop, d := newTestAboutLive(t)
		snapshot := *fixtureSession(d.live).Settings.Current()
		snapshot.Config.Desktop.Mode = "lightweight"
		fixtureSession(d.live).Settings.Observe(snapshot)
		confirmCalls := 0
		desktop.SetLightweightCloseHandler(false, func(bool) {
			confirmCalls++
		})
		if desktop.RequestLightweightClose() {
			t.Fatal("expected RequestLightweightClose to open dialog")
		}
		tt := ui.NewTesterWith(desktop.View, 1100, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		if err := tt.Click("不再提示"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("回到正常模式"); err != nil {
			t.Fatal(err)
		}
		if confirmCalls != 0 {
			t.Fatalf("confirmCalls = %d, want 0", confirmCalls)
		}
		if fixtureSession(d.live).Settings.Current().Config.Desktop.Mode != "normal" {
			t.Fatalf("mode = %q, want normal", fixtureSession(d.live).Settings.Current().Config.Desktop.Mode)
		}
		if _, ok := tt.AccessByRole(ui.RoleDialog, "轻量模式已开启"); ok {
			t.Fatal("expected dialog to close after switching back to normal mode")
		}
		if desktop.RequestLightweightClose() {
			t.Fatal("switching back to normal mode must not persist suppression")
		}
	})

	t.Run("stop background service button invokes stopper", func(t *testing.T) {
		desktop, d := newTestAboutLive(t)
		d.page = "settings"
		d.settings.Value = "general"
		stopped := 0
		desktop.SetServiceStopper(func(func(error)) {
			stopped++
		})
		tt := ui.NewTesterWith(desktop.View, 1100, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		t.Cleanup(tt.Close)
		if err := tt.Click("停止服务并退出"); err != nil {
			t.Fatal(err)
		}
		if stopped != 1 {
			t.Fatalf("stopped = %d, want 1", stopped)
		}
	})
}
