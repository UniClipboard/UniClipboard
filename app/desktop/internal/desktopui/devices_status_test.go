package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func TestDeviceMapReconnectShortcut(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 760, 600)
	mapTestShot(t, tt, "reconnect")
	if _, ok := tt.AccessByRole(ui.RoleButton, "重连 · MacBook Pro"); ok {
		t.Fatal("local device exposes reconnect")
	}
	hoverMapNode(t, tt, d, "工作电脑")
	clickReconnect(t, d, tt, "windows", "重连 · 工作电脑")
	if tt.HasText("核对指纹") {
		t.Fatal("reconnect opened device settings")
	}
}

func TestDeviceReconnectImmediate(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.peers.Select("linux")
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	t.Cleanup(tt.Close)
	tt.Frame()
	clickReconnect(t, d, tt, "linux", "重连")
}

func clickReconnect(t *testing.T, d *viewState, tt *ui.Tester, id, label string) {
	t.Helper()
	before, ok := d.live.Devices.Peer(id)
	if !ok {
		t.Fatal("missing peer")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, tt, func() bool {
		peer, ok := d.live.Devices.Peer(id)
		return ok && !d.live.Busy && peer.Revision == before.Revision+1
	})
}

// The Tailcat detail may retain the retired plugin limit, show the wrong cap,
// or send the user to a settings page without the current control.
func TestTrustedDeviceShowsConnectionAndCrossNetworkLimit(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.peers.Select("linux")
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	tt.Frame()
	if !tt.HasText("中继 · 42 ms · 检测于 刚刚") {
		t.Fatalf("trusted hero is missing the connection path, latency or check time: %v", tt.Texts())
	}
	if err := tt.Click("展开或收起同步策略 跨网络同步"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("跨网文件同步上限 · 100 MiB") {
		t.Fatal("expanded Tailcat path did not show the cross-network file limit")
	}
	if err := tt.Click("前往同步"); err != nil {
		t.Fatal(err)
	}
	if d.page != "settings" || d.settings.Section() != "sync" {
		t.Fatalf("file limit settings opened %s / %s", d.page, d.settings.Section())
	}
}
