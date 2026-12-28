package desktopui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	catalog "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func scenarioSharedPluginIcons(t *testing.T) {
	const pluginID, instanceID = "example.icon", "example.icon.office"
	const pluginName, channelName = "Fixture sync provider", "Fixture shared channel"
	const recordID, channelID, deviceID = "fixture-history", "fixture-channel", "fixture-device"
	const deviceName = "Fixture native device"
	marker := color.NRGBA{R: 233, G: 17, B: 196, A: 255}
	// The disabled sidebar icon uses 55% opacity over the white test surface.
	blendOnWhite := func(channel uint8) uint8 {
		return uint8((55*int(channel) + 45*255 + 50) / 100)
	}
	mutedMarker := color.NRGBA{R: blendOnWhite(marker.R), G: blendOnWhite(marker.G), B: blendOnWhite(marker.B), A: 255}
	bitmap := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(marker), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, bitmap); err != nil {
		t.Fatal(err)
	}
	fixtureIcon := encoded.Bytes()
	cfg := config.Default()
	cfg.Desktop.Language = "zh-CN"
	market := api.MarketplaceEntry{ID: pluginID, Name: pluginName, Category: "sync", Version: "1.0.0", Icon: "text"}
	installed := api.PluginInfo{
		ID: pluginID, ImplementationID: pluginID, Name: pluginName, Version: "1.0.0", Kind: "go",
		Capabilities: []string{"sync_backend"}, ExternalChannels: true, Icon: "text",
	}
	source := api.HistoryItem{ID: recordID, Kind: "text", Origin: "external", PluginID: instanceID, CreatedAt: 1796025600000}
	liveResult := func(d *viewState, target engine.TargetStatus) {
		fixtureDelivery(d.live).Observe([]engine.Operation{{ID: "fixture-send", Kind: engineapi.OperationSend, HistoryID: recordID, Targets: []engine.TargetStatus{target}}})
	}

	for _, sample := range []struct {
		name          string
		label         string
		inMarket      bool
		wantIcon      bool
		expandSummary string
		draw          func(*viewState, desktopkit.Kit)
	}{
		{"market-card", pluginName, true, true, "", func(d *viewState, k desktopkit.Kit) {
			d.plugins.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"market-detail", pluginName, true, true, "", func(d *viewState, k desktopkit.Kit) {
			d.plugins.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"sidebar-external-plugin-enabled", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.live.Market.Installed[0].Configured = true
			ws := d.plugins.Workspace(k, d.pageLayout(nil, nil))
			ws.Props.Sidebar()
		}},
		{"sidebar-external-plugin-disabled", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			ws := d.plugins.Workspace(k, d.pageLayout(nil, nil))
			ws.Props.Sidebar()
		}},
		{"order-stage-row", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.live.Market.Installed[0].Configured = true
			d.plugins.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"installed-detail", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.plugins.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"missing-image-fallback", pluginName, false, false, "", func(d *viewState, k desktopkit.Kit) {
			d.plugins.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"channel-detail", channelName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.peers.Workspace(k, d.pageLayout(nil, nil)).Body()
		}},
		{"history-list-source", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.live.Browse.Layout = "list"
			d.history.List(k, []browse.Entry{browse.ProjectHistory(source)}, 0)
		}},
		{"history-grid-source", pluginName, false, true, "", func(d *viewState, k desktopkit.Kit) {
			d.live.Browse.Layout = "grid"
			d.history.List(k, []browse.Entry{browse.ProjectHistory(source)}, 0)
		}},
		{"external-sync-result", channelName, false, true, "正在传输…", func(d *viewState, k desktopkit.Kit) {
			liveResult(d, engine.TargetStatus{BackendID: instanceID, TargetID: channelID, TargetKind: engineapi.TargetGroup, State: engineapi.TargetSending})
			d.history.DeliveryCard(k, &browse.Entry{ID: recordID}, false, nil)
		}},
		{"native-device-result", deviceName, false, false, "正在传输到 1 台设备", func(d *viewState, k desktopkit.Kit) {
			liveResult(d, engine.TargetStatus{BackendID: instanceID, TargetID: deviceID, TargetKind: engineapi.TargetDevice, State: engineapi.TargetSending})
			d.history.DeliveryCard(k, &browse.Entry{ID: recordID}, false, nil)
		}},
		{"stored-sync-result", "已发送", false, true, "同步状态：已发送", func(d *viewState, k desktopkit.Kit) {
			stored := source
			stored.SyncState = string(engineapi.HistorySyncSent)
			stored.Backends = []api.HistoryBackendSync{{BackendID: instanceID, State: stored.SyncState, Disposition: string(engineapi.BackendQueued)}}
			v := browse.ProjectHistory(stored)
			d.history.DeliveryCard(k, &v, true, nil)
		}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			d.live.Browse.Language = "zh-CN"
			d.live.Browse.Sources = []browse.Source{{ID: deviceID, DeviceID: deviceID, Name: deviceName}}

			d.attachFixture(fixtureBinding(&fixtureOptions{
				ctx: context.Background(), loaded: true, config: settings.New(config.State{Config: cfg}), market: marketplace.Session{SessionState: catalog.SessionState{Loaded: true}},
				syncBackends: []api.SyncBackendInfo{{ID: instanceID, ImplementationID: pluginID, State: "running", ExternalChannels: true}},
			}))
			fixtureSession(d.live).Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: channelID, Kind: "external", Name: channelName, BackendID: instanceID, Enabled: true}}}, false)
			d.bindPlugins()
			d.bindDevices()
			marketEntry, item := market, installed
			if sample.inMarket {
				marketEntry.IconPNG = fixtureIcon
			} else {
				if sample.name != "missing-image-fallback" {
					item.IconPNG = fixtureIcon
				}
				d.live.Market.Installed = []api.PluginInfo{item}
			}
			d.live.Market.Catalog = api.PluginMarketplace{Version: 1, Plugins: []api.MarketplaceEntry{marketEntry}}
			d.projectLiveSyncChannels()
			k := desktopkit.Kit{}
			switch sample.name {
			case "channel-detail":
				d.page = "devices"
				d.peers.Observe("")
				d.peers.Select("channel:" + channelID)
			case "market-card", "market-detail":
				d.page = "plugins"
			case "order-stage-row":
				d.page = "plugins"
				sidebar := ui.NewTester(func() { k.Apply(); d.plugins.Workspace(k, d.pageLayout(nil, nil)).Props.Sidebar() }, 320, 800)
				if err := sidebar.Click("执行顺序"); err != nil {
					t.Fatal(err)
				}
				sidebar.Frame()
				if !pluginRowSelected(sidebar, "执行顺序") {
					t.Fatal("expected the order view")
				}
				sidebar.Close()
			case "installed-detail", "missing-image-fallback":
				d.page = "plugins"
				d.plugins.Open(pluginID)
			}
			view := ui.NewTester(func() {
				k.Apply()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(s.RGB(255, 255, 255))).
					Children(func() { sample.draw(d, k) })
			}, 800, 640)
			if sample.name == "channel-detail" {
				// The fitted map and its settings need the measured canvas size.
				proof.WaitView(t, view, func() bool {
					panel, ok := view.AccessByRole(ui.RoleGroup, "设备设置")
					return ok && !panel.Offscreen
				})
				checkMapSettings(t, mapSettingsNodes(t, view), []string{channelName}, nil)
			}
			if sample.name == "market-detail" {
				if err := view.Click(pluginName); err != nil {
					t.Fatal(err)
				}
				view.Frame()
				if _, ok := view.AccessByRole(ui.RoleRegion, pluginName); !ok {
					t.Fatal("plugin detail is not visible")
				}
			}
			if sample.name == "order-stage-row" {
				// SettingsContent scrolls the sync stage below the overview and processors.
				view.Scroll(ui.Point{X: 400, Y: 320}, 0, 640)
				view.Advance(350 * time.Millisecond)
			}
			proof.Capture(t, view)
			view.Frame()
			if sample.expandSummary != "" {
				if !view.HasText("明细") {
					t.Fatal("delivery card must start collapsed")
				}
				if err := view.Click(sample.expandSummary); err != nil {
					t.Fatal(err)
				}
				view.Frame()
				if !view.HasText("收起") {
					t.Fatal("delivery details did not open")
				}
			}
			if !view.HasText(sample.label) {
				t.Fatalf("missing surface label %q: %v", sample.label, view.Texts())
			}
			if sample.name == "stored-sync-result" && view.HasText("对端已接收") {
				t.Fatal("stored backend summary implies a remote acknowledgment")
			}
			img := view.Image()
			if sample.name == "sidebar-external-plugin-disabled" {
				if hasFixturePluginPixels(img, marker, 24) || !hasFixturePluginPixels(img, mutedMarker, 24) {
					t.Fatal("a disabled sidebar plugin must show its muted PNG")
				}
				return
			}
			if got := hasFixturePluginPixels(img, marker, 24); got != sample.wantIcon {
				t.Fatalf("fixture plugin image present = %t, want %t", got, sample.wantIcon)
			}
			if sample.name == "missing-image-fallback" {
				glyph := k.Color("status-cyan-text")
				if !hasFixturePluginPixels(img, color.NRGBA{R: glyph.R, G: glyph.G, B: glyph.B, A: glyph.A}, 4) {
					t.Fatal("plugin glyph missing when the manifest has no PNG")
				}
			}
		})
	}
}

func hasFixturePluginPixels(img image.Image, marker color.NRGBA, minimum int) bool {
	bounds := img.Bounds()
	matches := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA) != marker {
				continue
			}
			matches++
			if matches >= minimum {
				return true
			}
		}
	}
	return false
}
