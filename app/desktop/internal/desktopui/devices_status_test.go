package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestDeviceAggregateStatusDetailedStates(t *testing.T) {
	d := fixtureView(&viewState{language: "zh-CN", live: fixtureBinding(&fixtureOptions{})})

	cases := []struct {
		name       string
		bindings   []deviceBinding
		wantText   string
		wantTone   desktopkit.StatusTone
		wantOnline bool
	}{
		{
			name: "connected direct",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "direct", latencyMs: 4,
			}},
			wantText: "在线 · 直连", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connected derp",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "derp", latencyMs: 42,
			}},
			wantText: "在线 · 中继", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connected unknown path",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connected", connectionPath: "unknown",
			}},
			wantText: "在线", wantTone: desktopkit.StatusPositive, wantOnline: true,
		},
		{
			name: "connecting",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "connecting",
			}},
			wantText: "重连中", wantTone: desktopkit.StatusWarning, wantOnline: false,
		},
		{
			name: "disconnected",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: true, connection: "disconnected",
			}},
			wantText: "离线", wantTone: desktopkit.StatusNeutral, wantOnline: false,
		},
		{
			name: "paused",
			bindings: []deviceBinding{{
				state: "authorized", syncEnabled: false, connection: "connecting",
			}},
			wantText: "已暂停", wantTone: desktopkit.StatusNeutral, wantOnline: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotTone, gotOnline := d.deviceAggregateStatus(device{id: "dev-1", bindings: tc.bindings})
			if gotText != tc.wantText || gotTone != tc.wantTone || gotOnline != tc.wantOnline {
				t.Fatalf("got (%q, %v, %v), want (%q, %v, %v)", gotText, gotTone, gotOnline, tc.wantText, tc.wantTone, tc.wantOnline)
			}
		})
	}
}

// The Tailcat detail may retain the retired plugin limit, show the wrong cap,
// or send the user to a settings page without the current control.
func TestTrustedDeviceShowsConnectionAndCrossNetworkLimit(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	d.deviceList.Value = "linux"
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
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
	if d.page != "settings" || d.settings.Value != "sync" {
		t.Fatalf("file limit settings opened %s / %s", d.page, d.settings.Value)
	}
}
