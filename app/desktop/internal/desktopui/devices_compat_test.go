package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func setPeerCompatibility(t *testing.T, d *viewState, compat *engineapi.SyncCompatibility) string {
	t.Helper()
	status := fixtures.Desktop("light").Status
	status.Pending = nil
	for i, p := range status.Peers {
		if p.Kind != "external" {
			status.Peers[i].SyncCompatibility = compat
			fixtureSession(d.live).Devices.Accept(status, false)
			d.applyWorkspaceDevices("")
			return p.ID
		}
	}
	t.Fatal("devices fixture has no paired peer")
	return ""
}

func selectedDeviceRow(tt *ui.Tester, name string) bool {
	row, ok := tt.AccessByRole(ui.RoleButton, name)
	return ok && row.Selected
}

func TestDevicesActivityRailUpdateIndicator(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.live.Events.Close()

	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{Status: engineapi.SyncCompatibilityMatch})
	if tone := d.peers.UpdateIndicator(); tone != nil {
		t.Fatalf("match status should not show rail dot, got %v", *tone)
	}

	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{Status: engineapi.SyncCompatibilityUnknown})
	if tone := d.peers.UpdateIndicator(); tone != nil {
		t.Fatalf("unknown status should not show rail dot, got %v", *tone)
	}

	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{Status: engineapi.SyncCompatibilityUpdatePeer})
	top, _ := d.activityRailItems()
	if top[1].Indicator == nil || *top[1].Indicator != desktopkit.StatusWarning {
		t.Fatalf("expected StatusWarning yellow dot on devices rail item, got %+v", top[1].Indicator)
	}

	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{Status: engineapi.SyncCompatibilityUpdateLocal})
	top, _ = d.activityRailItems()
	if top[1].Indicator == nil || *top[1].Indicator != desktopkit.StatusInfo {
		t.Fatalf("expected StatusInfo dot on devices rail item for local update, got %+v", top[1].Indicator)
	}

	// Pending approval badge must take precedence over update dot.
	status := fixtures.Desktop("light").Status
	status.Pending = []api.PendingPeer{{ID: "p1", Name: "New Device"}}
	status.Peers[0].SyncCompatibility = &engineapi.SyncCompatibility{Status: engineapi.SyncCompatibilityUpdateLocal}
	fixtureSession(d.live).Devices.Accept(status, false)
	d.applyWorkspaceDevices("")
	top, _ = d.activityRailItems()
	if top[1].Badge != "1" || top[1].Indicator != nil {
		t.Fatalf("expected pending badge to take precedence over indicator, got badge=%q indicator=%v", top[1].Badge, top[1].Indicator)
	}
}

func TestDevicesCompatPillPopoverZeroShift(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	setFixtureLanguage(d.live, "zh-CN")
	d.live.Events.Close()

	d.peers.Select(setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status:                engineapi.SyncCompatibilityUpdatePeer,
		PeerVersionCached:     true,
		PeerVersionObservedMS: time.Date(2026, 12, 12, 10, 52, 0, 0, time.Local).UnixMilli(),
	}))

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("安全核对（设备指纹）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	beforeCat, ok := tt.AccessByRole(ui.RoleButton, "像素猫")
	if !ok {
		t.Fatal("expected 像素猫 button before opening popover")
	}

	if err := tt.Click("建议更新对端"); err != nil {
		t.Fatalf("click compat pill: %v", err)
	}
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleDialog, "请在对端检查更新"); !ok {
		t.Fatal("expected compat popover dialog to open")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "重新检测"); !ok {
		t.Fatal("expected 重新检测 button inside popover")
	}

	afterCat, ok := tt.AccessByRole(ui.RoleButton, "像素猫")
	if !ok {
		t.Fatal("expected 像素猫 button while popover is open")
	}
	if beforeCat.Bounds.Y != afterCat.Bounds.Y {
		t.Fatalf("popover must not shift downstream controls: before Y=%.1f after Y=%.1f", beforeCat.Bounds.Y, afterCat.Bounds.Y)
	}

	// Clicking outside on the backdrop closes the popover.
	tt.ClickAt(ui.Point{X: 10, Y: 10})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, "请在对端检查更新"); ok {
		t.Fatal("expected compat popover dialog to close on backdrop click")
	}
}

func TestDevicesCompatUpdateLocalOpensAbout(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	setFixtureLanguage(d.live, "zh-CN")
	d.live.Events.Close()

	checked := false
	fixtureUpdates(d.live).Read = func() desktopmodel.UpdateStatus { return desktopmodel.UpdateStatus{Supported: true, Owner: "direct"} }
	fixtureUpdates(d.live).Check = func() { checked = true }

	d.peers.Select(setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status: engineapi.SyncCompatibilityUpdateLocal,
	}))

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("建议更新本机"); err != nil {
		t.Fatalf("click local update pill: %v", err)
	}
	tt.Frame()
	if err := tt.Click("检查本机更新"); err != nil {
		t.Fatalf("click 检查本机更新: %v", err)
	}
	tt.Frame()

	if d.page != "settings" || d.settings.Section() != "about" {
		t.Fatalf("expected navigation to settings:about, got page=%q settings=%q", d.page, d.settings.Section())
	}
	if !checked {
		t.Fatal("expected local update check callback to be triggered")
	}
}
