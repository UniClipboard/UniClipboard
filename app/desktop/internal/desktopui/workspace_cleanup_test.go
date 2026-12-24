package desktopui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
)

func TestSwitchWorkspaceReleasesTransientState(t *testing.T) {
	origPic := &historyImage{bitmap: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8))), edge: 0}
	thumbPic := &historyImage{bitmap: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 4, 4))), edge: 256}
	canceledOrig := false
	canceledThumb := false

	d := newFixtureDesktop(t, "history", "light")
	d.selected = "orig-1"
	d.dockPickerOpen = true
	d.historySendMenu = true
	d.historyActionsMenu = true
	d.quickLook = true
	d.entries = []entry{
		{id: "orig-1", picture: origPic, image: origPic.bitmap},
		{id: "thumb-1", picture: thumbPic, image: thumbPic.bitmap},
	}
	d.live.media = map[string]detailMedia{"orig-1": {picture: origPic}, "thumb-1": {picture: thumbPic}}
	d.live.Details = &historyapp.Details{Content: map[string]historyapp.Detail{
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
	if _, ok := d.live.Details.Cached("orig-1"); ok {
		t.Fatal("expected full-resolution original preview to be dropped when leaving history")
	}
	if _, ok := d.live.Details.Cached("thumb-1"); !ok {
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
	waitFixtureView(t, tt, func() bool {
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

	// Leaving Plugins clears transient plugin settings form and pairing state.
	d.pluginSettings.form = &plugins.Form{}
	d.pluginSettings.channelPair = weTypePairing{code: "1234"}
	d.switchWorkspace("settings")
	if d.pluginSettings.form != nil || d.pluginSettings.channelPair.code != "" {
		t.Fatalf("expected plugin transient state cleared when leaving plugins, got form=%v pair=%+v",
			d.pluginSettings.form, d.pluginSettings.channelPair)
	}
}
