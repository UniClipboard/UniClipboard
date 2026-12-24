package desktopui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestSwitchWorkspaceReleasesTransientState(t *testing.T) {
	origPic := &browse.Image{Bitmap: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8))), Edge: 0}
	thumbPic := &browse.Image{Bitmap: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 4, 4))), Edge: 256}
	canceledOrig := false
	canceledThumb := false

	d := newFixtureDesktop(t, "history", "light")
	d.live.Browse.Selected = "orig-1"
	d.dockPickerOpen = true
	d.historySendMenu = true
	d.historyActionsMenu = true
	d.quickLook = true
	d.live.Browse.Rows = []browse.Entry{
		{ID: "orig-1", Picture: origPic, Image: origPic.Bitmap},
		{ID: "thumb-1", Picture: thumbPic, Image: thumbPic.Bitmap},
	}
	d.live.Browse.InstallMedia("orig-1", browse.Media{Picture: origPic})
	d.live.Browse.InstallMedia("thumb-1", browse.Media{Picture: thumbPic})
	d.live.Browse.Details = &historyapp.Details{Content: map[string]historyapp.Detail{
		"orig-1":  {ID: "orig-1", Picture: &history.Picture{}},
		"thumb-1": {ID: "thumb-1", Picture: &history.Picture{Edge: 256}},
	}, Reads: map[string]*historyapp.DetailRead{
		"orig-1":  {Edge: 0, Cancel: func() { canceledOrig = true }},
		"thumb-1": {Edge: 256, Cancel: func() { canceledThumb = true }},
	}}
	// Leaving History clears dock/menu/quickLook state and releases full-res original only.
	d.switchWorkspace("devices")
	if d.dockPickerOpen || d.historySendMenu || d.historyActionsMenu || d.quickLook {
		t.Fatalf("expected history transient overlays cleared: picker=%v send=%v actions=%v ql=%v",
			d.dockPickerOpen, d.historySendMenu, d.historyActionsMenu, d.quickLook)
	}
	if _, ok := d.live.Browse.Details.Cached("orig-1"); ok {
		t.Fatal("expected full-resolution original preview to be dropped when leaving history")
	}
	if _, ok := d.live.Browse.Details.Cached("thumb-1"); !ok {
		t.Fatal("expected thumbnail preview to remain cached when leaving history")
	}
	if !canceledOrig || canceledThumb {
		t.Fatalf("unexpected read cancellations: canceledOrig=%v canceledThumb=%v", canceledOrig, canceledThumb)
	}

	// Leave the actual invitation through the shell. The device package also
	// checks that the bitmap and secret are discarded by Leave.
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	defer tt.Close()
	if err := tt.Click("添加设备"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(350 * time.Millisecond)
	if err := tt.Click("显示本机配对码"); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, tt, func() bool {
		d.live.advance(d)
		_, ok := tt.AccessByRole(ui.RoleImage, "配对二维码")
		return ok
	})
	if _, ok := tt.AccessByRole(ui.RoleImage, "配对二维码"); !ok {
		t.Fatal("missing invitation QR before leaving")
	}
	d.switchWorkspace("plugins")
	tt.Advance(350 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleImage, "配对二维码"); ok || d.peers.SheetOpen() || d.live.Devices.Pairing.Code != "" {
		t.Fatal("invitation remained after leaving Devices")
	}

	d.switchWorkspace("settings")
	tt.Advance(350 * time.Millisecond)
	if d.page != "settings" || d.live.Plugins.Active() || d.live.Plugins.Managing() {
		t.Fatal("leaving Plugins retained a visit")
	}
}
