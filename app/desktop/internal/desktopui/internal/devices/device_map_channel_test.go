package devices

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestDeviceMapChannelPopover(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDeviceSurface(t, theme, nil)
			tt := mapTestView(t, d, 1190, 780)
			d.openMapChannel("ch-wx")
			baseline := designspec.SettleIdleFrame(tt)
			control := func(label string) ui.AccessInfo {
				t.Helper()
				node, ok := tt.AccessByRole(ui.RoleSwitch, label)
				if !ok || node.Offscreen {
					t.Fatalf("missing switch %q in %v", label, tt.Texts())
				}
				return node
			}
			enabled := control("启用此渠道同步")
			auto := control("收到时自动写入剪贴板")
			settings, ok := tt.AccessByRole(ui.RoleButton, "插件设置")
			if !ok || settings.Disabled {
				t.Fatal("missing plugin settings action")
			}
			tt.ClickAt(auto.Bounds.Center())
			tt.Frame()
			if !d.busy || control(auto.Name).Checked || d.channelByID("ch-wx").AutoApply {
				t.Fatal("automatic apply did not update immediately")
			}
			if n := control(enabled.Name); n.Disabled || n.Bounds != enabled.Bounds || !regionPixelsEqual(baseline, tt.Image(), n.Bounds) {
				t.Fatal("channel switch flickered or moved during fast update")
			}
			if n, found := tt.AccessByRole(ui.RoleButton, settings.Name); !found || n.Disabled || n.Bounds != settings.Bounds || !regionPixelsEqual(baseline, tt.Image(), n.Bounds) {
				t.Fatal("plugin settings action flickered or moved during fast update")
			}
			tt.ClickAt(enabled.Bounds.Center())
			if !control(enabled.Name).Checked || d.writes != 1 {
				t.Fatal("a concurrent click edited channel state while busy")
			}
			// Apply the real PATCH response before permitting any status refresh.
			d.settle(t, tt, nil)
			if d.busy || control(auto.Name).Checked || d.channelByID("ch-wx").Revision != 2 {
				t.Fatal("stale channel state after PATCH")
			}
			// A conflicting revision must restore both the switch and its dependent.
			d.actions.Channels()[0].Revision++
			tt.ClickAt(enabled.Bounds.Center())
			tt.Frame()
			if control(enabled.Name).Checked || !control(auto.Name).Disabled {
				t.Fatal("auto-apply is editable on a disabled channel")
			}
			d.settle(t, tt, nil)
			if !control(enabled.Name).Checked || control(auto.Name).Disabled || control(auto.Name).Checked {
				t.Fatal("channel state was not restored on conflict")
			}
			d.app.Devices.Accept(api.Status{}, false)
			d.Observe("")
			d.publish()
			tt.Advance(time.Second)
			if d.deviceMap.activeGear().id != "" {
				t.Fatal("removed channel kept a popover open")
			}
		})
	}
}
