package desktopui

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestPairingNearbyModalAndOutcomes(t *testing.T) {
	evidenceDir := os.Getenv("UNIC_PAIRING_NEARBY_EVIDENCE_DIR")
	if evidenceDir != "" {
		if err := os.MkdirAll(evidenceDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", theme)
			d.live.Browse.Language = "zh-CN"
			// Freeze service refreshes while stepping through the rendered snapshots.
			d.live.Events.Close()
			ready := desktopmodel.Nearby{
				Status:  "ready",
				Label:   "4821",
				Expires: time.Now().Add(2 * time.Minute),
				Peers: []engineapi.NearbyPeer{
					{Handle: "peer-1", Instance: "0123456789abcdef0123456789abcdef", Label: "9263"},
					{Handle: "peer-2", Instance: "fedcba9876543210fedcba9876543210", Label: "7352"},
				},
			}

			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
			if evidenceDir != "" {
				tt.SetScale(2)
			}
			// Compare the same empty part of the toolbar before and after the sheet settles.
			toolbarFill := func(img *image.RGBA) int {
				p := img.RGBAAt(img.Bounds().Dx()/2, 8)
				return int(p.R) + int(p.G) + int(p.B)
			}
			uncovered := toolbarFill(tt.Image())
			save := func(name string) {
				if evidenceDir == "" {
					return
				}
				f, err := os.Create(filepath.Join(evidenceDir, name))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
			}

			// Opening must not flash the empty search state. A slow open must
			// reserve the eventual action positions without exposing a fake label.
			d.live.Devices.Discovery.State = desktopmodel.Nearby{Status: "scanning"}
			// 1. Open Add Device -> 640px Nearby Devices modal (no top 3-tab switcher).
			if err := tt.Click("添加设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(60 * time.Millisecond)
			if _, ok := tt.AccessByRole(ui.RoleStatus, "正在生成…"); ok || tt.HasText("正在查找附近的设备…") {
				t.Fatal("opening flashed a skeleton or active search before discovery started")
			}
			tt.Advance(350 * time.Millisecond)
			if _, ok := tt.AccessByRole(ui.RoleStatus, "正在生成…"); !ok || tt.HasText("正在查找附近的设备…") {
				t.Fatal("slow discovery did not show the loading skeleton")
			}
			save(fmt.Sprintf("desktop-opening-%s.png", theme))
			action, ok := tt.AccessByRole(ui.RoleButton, "显示本机配对码")
			if !ok || action.Disabled {
				t.Fatal("alternate pairing should remain available during discovery")
			}
			d.live.Devices.Discovery.State.Label, d.live.Devices.Discovery.State.Expires = ready.Label, ready.Expires
			d.publishView()
			tt.Advance(350 * time.Millisecond)
			if !tt.HasText("正在查找附近的设备…") {
				t.Fatal("missing active search")
			}
			save(fmt.Sprintf("desktop-scanning-%s.png", theme))
			first := tt.Image()
			// Keep the workspace recognizable while still dimming inactive controls.
			minFill, maxFill := 65, 85
			if theme == "dark" {
				minFill, maxFill = 40, 65
			}
			if covered := toolbarFill(first); uncovered == 0 || 100*covered < minFill*uncovered || 100*covered > maxFill*uncovered {
				t.Errorf("sheet backdrop left toolbar RGB sum %d of %d, want %d–%d%%", covered, uncovered, minFill, maxFill)
			}
			tt.Advance(300 * time.Millisecond)
			if bytes.Equal(first.Pix, tt.Image().Pix) {
				t.Fatal("search animation did not advance")
			}
			if scan, ok := tt.AccessByRole(ui.RoleButton, "显示本机配对码"); !ok || scan.Bounds != action.Bounds {
				t.Fatal("alternate pairing moved when the search started")
			}
			d.live.Devices.Discovery.State = ready
			d.publishView()
			tt.Advance(350 * time.Millisecond)
			if found, ok := tt.AccessByRole(ui.RoleButton, "显示本机配对码"); !ok || found.Bounds != action.Bounds || tt.HasText("正在查找附近的设备…") {
				t.Fatal("results retained search or moved alternate pairing")
			}
			if !tt.HasText("附近的设备") || !tt.HasText("本机临时标识") || !tt.HasText("显示本机配对码") || !tt.HasText("输入对方配对码") {
				t.Fatalf("missing nearby pairing sections: %v", tt.Texts())
			}
			dlgNearby, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok {
				t.Fatal("missing nearby pairing dialog")
			}
			if dlgNearby.Bounds.W < 600 {
				t.Fatalf("nearby modal width = %v, want ~640", dlgNearby.Bounds.W)
			}
			save(fmt.Sprintf("desktop-nearby-%s.png", theme))

			// 2. Duplicate temporary labels disable Connect and show collision banner.
			d.live.Devices.Discovery.State.Status = "duplicate"
			d.live.Devices.Discovery.State.Peers = []engineapi.NearbyPeer{
				{Handle: "dup-1", Instance: "00000000000000000000000000000001", Label: "9263"},
				{Handle: "dup-2", Instance: "00000000000000000000000000000002", Label: "9263"},
			}
			d.publishView()
			tt.Advance(350 * time.Millisecond)
			if !tt.HasText("附近出现重复临时标识，为防误连已暂停直接连接。") {
				t.Fatalf("missing duplicate label warning: %v", tt.Texts())
			}
			if theme == "light" {
				save("desktop-duplicate-light.png")
			}

			// 3. Connect sub-view rejects 4-digit temporary numeric labels.
			d.live.Devices.Discovery.State.Status = "ready"
			if err := tt.Click("输入对方配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(250 * time.Millisecond)
			tt.Type("4821")
			tt.Frame()
			if !tt.HasText("这是 4 位临时标识，不能作为配对码输入。请返回「附近的设备」直接点击连接。") {
				t.Fatalf("missing 4-digit temp label guard message: %v", tt.Texts())
			}

			// 4. Inline spacious 3-beat LAN approval modal.
			if err := tt.Click("附近设备"); err != nil {
				t.Fatal(err)
			}
			d.live.Devices.Discovery.State.Status, d.live.Devices.Discovery.State.PeerID = "review", "iphone-nearby"
			fixtureSession(d.live).Devices.Accept(api.Status{Pending: []api.PendingPeer{{
				ID:           "iphone-nearby",
				Name:         "Mark 的 iPhone",
				Fingerprint:  "A72C 09BF 83D1 E564 72A8 F9C0 16BE 4D35",
				Revision:     2,
				LANRequestID: "req_nearby_1",
				Paths: []engineapi.DeviceBinding{
					{ID: "b-lan-1", InstanceID: engineapi.LANInstance, State: engineapi.BindingPending, Revision: 1},
				},
			}}}, false)
			d.peers.Observe("")
			d.publishView()
			tt.Advance(250 * time.Millisecond)
			if !tt.HasText("两台设备上的小猫一致吗？") || !tt.HasText("允许局域网直连") {
				t.Fatalf("missing spacious approval modal controls: %v", tt.Texts())
			}
			save(fmt.Sprintf("desktop-verify-%s.png", theme))

			// 5. Compact 432px Outcome Modals: Cancelled, Expired, Connected.
			fixtureSession(d.live).Devices.Accept(api.Status{}, false)
			d.live.Devices.Discovery.State.Outcome = "deny"
			d.live.Devices.Discovery.State.PeerName = "Mark 的 iPhone"

			d.publishView()
			tt.Advance(350 * time.Millisecond)
			if !tt.HasText("连接已取消") || !tt.HasText("返回附近设备") {
				t.Fatalf("missing cancelled outcome controls: %v", tt.Texts())
			}
			dlgCompact, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok {
				t.Fatal("missing compact outcome dialog")
			}
			if dlgCompact.Bounds.W > 460 {
				t.Fatalf("compact outcome dialog width = %v, want ~432", dlgCompact.Bounds.W)
			}
			save(fmt.Sprintf("desktop-outcome-deny-%s.png", theme))

			d.live.Devices.Discovery.State.Outcome = "expired"
			d.publishView()
			tt.Advance(200 * time.Millisecond)
			if !tt.HasText("配对窗口已超时") || !tt.HasText("刷新并继续") {
				t.Fatalf("missing expired outcome controls: %v", tt.Texts())
			}
			if theme == "light" {
				save("desktop-outcome-expired-light.png")
			}

			d.live.Devices.Discovery.State.Outcome = "ok"
			d.publishView()
			tt.Advance(200 * time.Millisecond)
			if !tt.HasText("已连接 Mark 的 iPhone") || !tt.HasText("完成") {
				t.Fatalf("missing connected outcome controls: %v", tt.Texts())
			}
			if theme == "light" {
				save("desktop-outcome-ok-light.png")
			}
		})
	}
}
