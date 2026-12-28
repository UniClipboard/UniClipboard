package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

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
