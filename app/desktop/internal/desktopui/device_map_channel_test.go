package desktopui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestDeviceMapChannelPluginSettings(t *testing.T) {
	for _, tc := range []struct {
		name, entry, language string
		width, height         int
	}{
		{"popover", "外部渠道设置", "zh-CN", 1190, 780},
		{"detail", "配置设备", "zh-CN", 1190, 780},
		{"compact", "外部渠道设置", "pt-BR", 600, 480},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", "light")
			setFixtureLanguage(d, tc.language)
			tt := mapTestView(t, d, tc.width, tc.height)
			ch := d.channelByID("ch-wx")
			hoverMapNode(t, tt, d, ch.name)
			if err := tt.Click(d.tr(tc.entry) + " · " + ch.name); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			button, ok := tt.AccessByRole(ui.RoleButton, d.tr("插件设置"))
			if !ok || button.Offscreen || button.Disabled || button.Bounds.X+button.Bounds.W > float32(tc.width) || button.Bounds.Y+button.Bounds.H > float32(tc.height) {
				t.Fatalf("plugin settings action unavailable: %+v", button)
			}
			mapTestShot(t, tt, "channel-settings-"+tc.name)
			tt.ClickAt(button.Bounds.Center())
			tt.Frame()
			// The demo channel belongs to wx.bridge, an instance of community.wechat-ime.
			if d.page != "plugins" || d.pluginSettings.id != "wx.bridge" || d.deviceMap.activeGear().id != "" {
				t.Fatalf("wrong target: page=%q, instance=%q, popover=%v", d.page, d.pluginSettings.id, d.deviceMap.activeGear())
			}
			waitFixtureView(t, tt, func() bool { return d.pluginSettings.form != nil && d.pluginSettings.form.ready })
			if tc.name == "popover" {
				mapTestShot(t, tt, "channel-plugin")
			}
		})
	}
}

func TestDeviceMapChannelMissingPlugin(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	d.openMapChannel("ch-wx")
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, "插件设置")
	if !ok || button.Disabled {
		t.Fatal("expected the installed plugin's settings action")
	}
	d.live.externalPlugins = nil
	d.publishView()
	tt.Frame()
	if node, ok := tt.AccessByRole(ui.RoleButton, "插件设置"); !ok || !node.Disabled || node.Bounds != button.Bounds {
		t.Fatal("plugin removal must disable the settings action in place")
	}
	tt.ClickAt(button.Bounds.Center())
	tt.Frame()
	if d.page != "devices" || d.deviceMap.activeGear().id != "ch-wx" {
		t.Fatal("unavailable settings must not open the marketplace")
	}
}

func TestDeviceMapChannelPopover(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", theme)
			d.deviceList.Value = deviceMapOverview
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			live := newMockLiveState(ctx, cancel, d)
			live.results = make(chan func(), 2)
			live.client, live.config = d.live.client, d.live.config
			live.externalPlugins = d.live.externalPlugins
			d.live = live
			defer live.stopWake()
			tt := ui.NewTesterWith(func() {
				k := desktopkit.For(theme == "dark")
				k.Apply()
				d.deviceMapBody(k)
			}, 920, 620, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			defer tt.Close()
			tt.Frame()
			tt.Frame()
			d.openMapChannel("ch-wx")
			baseline := settleIdleFrame(tt)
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
			live.busySince = time.Now().Add(5 * time.Second)
			tt.Frame()
			if !live.busy || control(auto.Name).Checked || d.channelByID("ch-wx").autoApply {
				t.Fatal("automatic apply did not update immediately")
			}
			if n := control(enabled.Name); n.Disabled || n.Bounds != enabled.Bounds || !regionPixelsEqual(baseline, tt.Image(), n.Bounds) {
				t.Fatal("channel switch flickered or moved during fast update")
			}
			if n, found := tt.AccessByRole(ui.RoleButton, settings.Name); !found || n.Disabled || n.Bounds != settings.Bounds || !regionPixelsEqual(baseline, tt.Image(), n.Bounds) {
				t.Fatal("plugin settings action flickered or moved during fast update")
			}
			tt.ClickAt(enabled.Bounds.Center())
			if !control(enabled.Name).Checked || len(live.jobs) != 1 {
				t.Fatal("a concurrent click edited channel state while busy")
			}
			// Apply the real PATCH response before permitting any status refresh.
			resolve := func() {
				t.Helper()
				if len(live.jobs) != 1 {
					t.Fatal("expected a single channel update")
				}
				apply := (<-live.jobs)(ctx)
				select {
				case result := <-live.results:
					result()
				default:
					t.Fatal("missing channel update result")
				}
				apply()
				d.publishView()
				tt.Frame()
			}
			resolve()
			if live.busy || control(auto.Name).Checked || d.channelByID("ch-wx").revision != 2 {
				t.Fatal("stale channel state after PATCH")
			}
			// A conflicting revision must restore both the switch and its dependent.
			d.channelByID("ch-wx").revision++
			tt.ClickAt(enabled.Bounds.Center())
			tt.Frame()
			if control(enabled.Name).Checked || !control(auto.Name).Disabled {
				t.Fatal("auto-apply is editable on a disabled channel")
			}
			resolve()
			if !control(enabled.Name).Checked || control(auto.Name).Disabled || control(auto.Name).Checked {
				t.Fatal("channel state was not restored on conflict")
			}
			d.channels = nil
			d.publishView()
			tt.Advance(time.Second)
			if d.deviceMap.activeGear().id != "" {
				t.Fatal("removed channel kept a popover open")
			}
		})
	}
}
