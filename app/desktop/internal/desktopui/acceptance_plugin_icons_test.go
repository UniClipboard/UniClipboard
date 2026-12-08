package desktopui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/engine"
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
		d.live.opsByHistory = map[string]engine.Operation{recordID: {ID: "fixture-send", Targets: []engine.TargetStatus{target}}}
	}

	for _, sample := range []struct {
		name          string
		label         string
		inMarket      bool
		wantIcon      bool
		expandSummary string
		draw          func(*viewState, *ui.Context, desktopkit.Kit)
	}{
		{"market-card", pluginName, true, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.marketplaceCard(c, k, d.live.marketplace.Plugins[0], true)
		}},
		{"market-detail", pluginName, true, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.marketplaceDetailInspector(c, k, d.live.marketplace.Plugins[0], cfg)
		}},
		{"sidebar-external-plugin-enabled", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.live.externalPlugins[0].Configured = true
			ws := d.pluginsWorkspace(c, k)
			ws.props.Sidebar()
		}},
		{"sidebar-external-plugin-disabled", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			ws := d.pluginsWorkspace(c, k)
			ws.props.Sidebar()
		}},
		{"order-stage-row", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.live.externalPlugins[0].Configured = true
			d.pluginsOrderView(c, k, cfg)
		}},
		{"installed-detail", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.externalPluginDetail(c, k, d.live.externalPlugins[0], cfg)
		}},
		{"missing-image-fallback", pluginName, false, false, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.externalPluginDetail(c, k, d.live.externalPlugins[0], cfg)
		}},
		{"channel-detail", channelName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.externalChannelDetail(c, k, channelID)
		}},
		{"history-list-source", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.layout = "list"
			d.historyList(c, k, []entry{projectHistory(source)})
		}},
		{"history-grid-source", pluginName, false, true, "", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			d.layout = "grid"
			d.historyList(c, k, []entry{projectHistory(source)})
		}},
		{"external-sync-result", channelName, false, true, "正在传输…", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			liveResult(d, engine.TargetStatus{BackendID: instanceID, TargetID: channelID, TargetKind: engine.TargetGroup, State: engine.TargetSending})
			d.renderDeliverySection(c, k, &entry{id: recordID}, false)
		}},
		{"native-device-result", deviceName, false, false, "正在传输到 1 台设备", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			liveResult(d, engine.TargetStatus{BackendID: instanceID, TargetID: deviceID, TargetKind: engine.TargetDevice, State: engine.TargetSending})
			d.renderDeliverySection(c, k, &entry{id: recordID}, false)
		}},
		{"stored-sync-result", "已发送", false, true, "同步状态：已发送", func(d *viewState, c *ui.Context, k desktopkit.Kit) {
			stored := source
			stored.SyncState = string(engine.HistorySyncSent)
			stored.Backends = []api.HistoryBackendSync{{BackendID: instanceID, State: stored.SyncState, Disposition: string(engine.BackendQueued)}}
			v := projectHistory(stored)
			d.renderDeliverySection(c, k, &v, true)
		}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			d.language = "zh-CN"
			d.devices = []device{{id: deviceID, deviceID: deviceID, name: deviceName}}
			d.channels = []externalChannel{{id: channelID, name: channelName, backendID: instanceID, enabled: true}}
			d.live = &liveState{
				ctx: context.Background(), loaded: true, config: config.State{Config: cfg}, marketplaceLoaded: true,
				syncBackends: []api.SyncBackendInfo{{ID: instanceID, ImplementationID: pluginID, State: "running", ExternalChannels: true}},
			}
			marketEntry, item := market, installed
			if sample.inMarket {
				marketEntry.IconPNG = fixtureIcon
			} else {
				if sample.name != "missing-image-fallback" {
					item.IconPNG = fixtureIcon
				}
				d.live.externalPlugins = []api.PluginInfo{item}
			}
			d.live.marketplace = api.PluginMarketplace{Version: 1, Plugins: []api.MarketplaceEntry{marketEntry}}
			d.projectLiveSyncChannels()
			k := desktopkit.Kit{}
			view := ui.NewTester(func(c *ui.Context) {
				k.Apply(c)
				ui.Column(c).Fill().Padding(12).Background(ui.RGB(255, 255, 255)).
					Children(func() { sample.draw(d, c, k) })
			}, 800, 640)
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
