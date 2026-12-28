package desktopui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func mapTestView(t *testing.T, d *viewState, w, h int) *ui.Tester {
	t.Helper()
	d.setWorkspace("devices")
	d.peers.ResetNavigation()
	tt := ui.NewTesterWith(func() { d.view() }, float32(w), float32(h), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	return tt
}

func hoverMapNode(t *testing.T, tt *ui.Tester, d *viewState, name string) {
	t.Helper()
	if err := tt.Hover(d.tr("配置设备") + " · " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func mapTestShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("UNIC_DEVICE_MAP_SHOT_DIR"); dir != "" {
		proof.SavePNG(t, filepath.Join(dir, name+".png"), tt.Image())
	}
}

func TestDeviceMapCanvas(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	mapTestShot(t, tt, "native")
	stage, ok := tt.Find("连接地图")
	if !ok || stage.W < 800 || stage.H < 500 {
		t.Fatalf("missing canvas %v / %v", stage, tt.Texts())
	}
	name := "工作电脑"
	hoverMapNode(t, tt, d, name)
	if err := tt.Click("本机 → " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RolePopup, "本机 → "+name); !ok || !tt.HasText("本机自动发送") {
		t.Fatal("send gear did not open send options")
	}
	mapTestShot(t, tt, "native-policy")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RolePopup, "本机 → "+name); open || d.page != "devices" {
		t.Fatalf("escape left map: %s", d.page)
	}
	if err := tt.Click("配置设备 · " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleButton, name); !ok || !row.Selected {
		t.Fatal("device did not open details")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open {
		t.Fatal("did not return to map")
	}
}

func TestDeviceMapDragAllPaths(t *testing.T) {
	const (
		both = engineapi.SyncDirectionBidirectional
		off  = engineapi.SyncDirectionDisabled
	)
	for _, tc := range []struct {
		name, arrow string
		stop, keep  engineapi.SyncDirection
	}{
		{"send", "本机 → Linux 工作站", engineapi.SyncDirectionSendOnly, engineapi.SyncDirectionReceiveOnly},
		{"receive", "Linux 工作站 → 本机", engineapi.SyncDirectionReceiveOnly, engineapi.SyncDirectionSendOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fixtures.Desktop("light")
			data.Config.Sync.Files = true
			data.Config.Sync.LanDirect.Enabled = true
			paths := data.Status.Peers[1].Bindings
			paths[0].Policy = engineapi.BindingSyncPolicy{Text: tc.stop, Images: both, Files: both}
			paths[1].InstanceID = engineapi.LANInstance
			paths[1].Policy = engineapi.BindingSyncPolicy{Text: both, Images: tc.keep, Files: tc.stop}
			d := openFixtureDesktop(t, "devices", data).d
			tt := mapTestView(t, d, 1190, 780)
			hoverMapNode(t, tt, d, "Linux 工作站")
			gear, ok := tt.Find(tc.arrow)
			if !ok {
				t.Fatalf("missing active arrow %q", tc.arrow)
			}
			stage, ok := tt.Find("连接地图")
			if !ok {
				t.Fatal("missing canvas")
			}
			drop := ui.Point{X: stage.X + stage.W - 105, Y: stage.Y + 90}
			start := gear.Center()
			if tc.stop == engineapi.SyncDirectionReceiveOnly {
				// This peer is to the right. Exercise the inbound line itself
				// as well as the gear on the outbound line.
				start.X -= 24
			}
			tt.Press(start, 0)
			tt.MoveTo(drop)
			tt.Frame()
			if _, open := tt.AccessByRole(ui.RolePopup, tc.arrow); d.live.Busy || open {
				t.Fatal("a drag must not edit a path before release")
			}
			mapTestShot(t, tt, tc.name+"-drag")
			tt.Release(drop)
			tt.Frame()
			if _, open := tt.AccessByRole(ui.RolePopup, tc.arrow); open || d.peers.SheetOpen() {
				t.Fatal("dropping an arrow must apply all paths without prompting")
			}
			settleFixtureHistory(t, tt, d)
			hoverMapNode(t, tt, d, "Linux 工作站")
			mapTestShot(t, tt, tc.name+"-dropped")
			if _, ok := tt.Find(tc.arrow + " · 恢复此方向"); !ok {
				t.Fatal("the dropped direction is still active")
			}
			binding := func(peerID, id string) *engineapi.DeviceBinding {
				peer, _ := d.live.Devices.Peer(peerID)
				for i := range peer.Bindings {
					if peer.Bindings[i].ID == id {
						return &peer.Bindings[i]
					}
				}
				return nil
			}
			for id, want := range map[string]engineapi.BindingSyncPolicy{
				"b3": {Text: off, Images: tc.keep, Files: tc.keep},
				"b4": {Text: tc.keep, Images: tc.keep, Files: off},
			} {
				b := binding("linux", id)
				if b == nil || !b.SyncEnabled || b.Revision != 2 {
					t.Fatalf("expected exactly one policy update on enabled path %s", id)
				}
				if b.Policy != want {
					t.Fatalf("%s should retain only the reverse policy %+v, got %+v", id, want, b.Policy)
				}
			}
			if other := binding("windows", "b1"); other == nil || other.Revision != 1 {
				t.Fatal("drag changed a different peer")
			}
		})
	}
}

func TestDeviceMapSearch(t *testing.T) {
	for _, width := range []int{1176, 640} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", "light")
			tt := mapTestView(t, d, width, 752)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatalf("%s: %v", label, err)
				}
				tt.Advance(400 * time.Millisecond)
			}
			if d.compact {
				click("切换侧栏")
			}
			click("查找设备")
			tt.Type("Linux")
			tt.Frame()
			checkFilter := func() {
				t.Helper()
				if _, ok := tt.AccessByRole(ui.RoleButton, "Linux 工作站"); !ok {
					t.Fatal("matching peer disappeared")
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, "工作电脑"); ok {
					t.Fatal("unrelated peer in search results")
				}
			}
			checkFilter()
			click("Linux 工作站")
			if _, ok := tt.AccessByRole(ui.RoleButton, "安全核对（设备指纹）"); !ok || !tt.HasText("Linux 工作站") {
				t.Fatal("matching result did not open the peer controls")
			}
			if d.compact && !d.sidebarHidden {
				t.Fatal("drawer covered the panel")
			}
			click("关闭")
			if d.compact {
				click("切换侧栏")
			}
			checkFilter()
			click("查找设备")
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			tt.Type("书房")
			click("书房 iMac")
			if _, visible := tt.Find("配置设备 · 书房 iMac"); !visible || !tt.HasText("发起连接") {
				t.Fatal("search did not reveal the selected suggestion")
			}
		})
	}
}

func TestDeviceMapPathPauseKeepsDirection(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1120, 688)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		settleFixtureHistory(t, tt, d)
		tt.Frame()
	}
	phone, _ := d.live.Devices.Peer("phone")
	click("配置设备 · " + phone.Name)
	const path = "同步 跨网络同步"
	if !phone.Bindings[0].SyncEnabled {
		click(path)
	}
	click("仅接收")
	before, _ := tt.AccessByRole(ui.RoleButton, "仅接收")
	click(path)
	if dir, ok := tt.AccessByRole(ui.RoleButton, "仅接收"); !ok || !dir.Disabled || !dir.Selected || dir.Bounds != before.Bounds || !tt.HasText("已暂停") {
		t.Fatal("pause should lock the saved choice in place")
	}
	checkReset := func(paused bool) {
		t.Helper()
		click("更多操作")
		if reset, ok := tt.AccessByRole(ui.RoleMenuItem, "恢复默认策略"); !ok || reset.Disabled != paused {
			t.Fatalf("reset policy present=%t disabled=%t while paused=%t", ok, reset.Disabled, paused)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
	checkReset(true)
	click(path)
	if dir, ok := tt.AccessByRole(ui.RoleButton, "仅接收"); !ok || !dir.Selected || dir.Disabled {
		t.Fatal("resume did not restore the saved direction")
	}
	checkReset(false)
}

func TestDeviceMapInlineControls(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1176, 752)
	stage, ok := tt.Find("连接地图")
	if !ok {
		t.Fatal("missing map")
	}
	for _, action := range []string{"配置设备 · 工作电脑", "批量设置", "取消", "关闭", "待批准请求", "关闭", "配置设备 · " + d.live.Devices.Channels()[0].Name, "关闭", "配置设备 · MacBook Pro"} {
		if err := tt.Click(action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		if action == "批量设置" {
			if _, ok := tt.AccessByRole(ui.RoleCheckBox, "本机自动发送 · 图片"); !ok || !d.peers.SheetOpen() {
				t.Fatal("batch settings did not open over the selected peer")
			}
			continue
		}
		if current, ok := tt.Find("连接地图"); !ok || current != stage {
			t.Fatalf("%s replaced or moved the map", action)
		}
		if _, ok := tt.AccessByRole(ui.RoleGroup, "设备设置"); ok != (action != "关闭") {
			t.Fatalf("unexpected settings visibility after %s", action)
		}
	}
	tt.ClickAt(ui.Point{X: stage.X + 40, Y: stage.Y + 105})
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open {
		t.Fatal("clicking the background did not dismiss the panel")
	}
}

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
			d := localizedFixtureDesktop(t, "devices", "light", tc.language)
			tt := mapTestView(t, d, tc.width, tc.height)
			ch := d.live.Devices.Channels()[0]
			hoverMapNode(t, tt, d, ch.Name)
			if err := tt.Click(d.tr(tc.entry) + " · " + ch.Name); err != nil {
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
			if _, open := tt.AccessByRole(ui.RolePopup, ch.Name); d.page != "plugins" || open {
				t.Fatalf("wrong target: page=%q, popover=%v", d.page, open)
			}
			proof.WaitView(t, tt, func() bool {
				return tt.HasText("Demo Channel Bridge") && tt.HasText("Connection label")
			})
			if tc.name == "popover" {
				mapTestShot(t, tt, "channel-plugin")
			}
		})
	}
}

func TestDeviceMapChannelMissingPlugin(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	name := d.live.Devices.Channels()[0].Name
	hoverMapNode(t, tt, d, name)
	if err := tt.Click("外部渠道设置 · " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	button, ok := tt.AccessByRole(ui.RoleButton, "插件设置")
	if !ok || button.Disabled {
		t.Fatal("expected the installed plugin's settings action")
	}
	d.live.Market.Installed = nil
	d.publishView()
	tt.Frame()
	if node, ok := tt.AccessByRole(ui.RoleButton, "插件设置"); !ok || !node.Disabled || node.Bounds != button.Bounds {
		t.Fatal("plugin removal must disable the settings action in place")
	}
	tt.ClickAt(button.Bounds.Center())
	tt.Frame()
	if _, open := tt.AccessByRole(ui.RolePopup, name); d.page != "devices" || !open {
		t.Fatal("unavailable settings must not open the marketplace")
	}
}

func assertMapActions(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	visible := map[string]bool{}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && !n.Offscreen && (strings.Contains(n.Name, " → ") || strings.HasPrefix(n.Name, "外部渠道设置 · ") || strings.HasPrefix(n.Name, "设备外观 · ")) {
			visible[n.Name] = true
		}
	}
	for _, label := range want {
		if !visible[label] {
			t.Fatalf("missing %q, visible actions %v", label, visible)
		}
	}
	if len(visible) != len(want) {
		t.Fatalf("visible actions %v, want %v", visible, want)
	}
}

func TestDeviceMapContextualControls(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	const send, receive, edit = "本机 → 工作电脑", "工作电脑 → 本机", "设备外观 · 工作电脑"
	ch := d.live.Devices.Channels()[0]
	channel := "外部渠道设置 · " + ch.Name
	stage, _ := tt.Find("连接地图")
	blank := ui.Point{X: stage.X + 20, Y: stage.Y + 20}
	assertMapActions(t, tt)
	hoverMapNode(t, tt, d, "工作电脑")
	assertMapActions(t, tt, send, receive, edit)
	card, _ := tt.Find("配置设备 · 工作电脑")
	a, _ := tt.Find(send)
	b, _ := tt.Find(receive)
	// Moving off the card toward either gear crosses the gap between wires.
	for i := 1; i <= 10; i++ {
		p := card.Center()
		p.Y += (a.Center().Y - p.Y) * float32(i) / 10
		tt.MoveTo(p)
		assertMapActions(t, tt, send, receive, edit)
	}
	tt.MoveTo(blank)
	assertMapActions(t, tt)
	// A press on the wire itself is still a single click, including away
	// from the center where the gear is mounted.
	p := a.Center()
	p.Y += 32
	tt.ClickAt(p)
	tt.Frame()
	box := assertMapPopover(t, tt, send, a)
	tt.MoveTo(box.Center())
	assertMapActions(t, tt, send, receive, edit)
	tt.ClickAt(b.Center())
	tt.Frame()
	assertMapPopover(t, tt, receive, b)
	tt.ClickAt(blank)
	tt.Frame()
	assertMapActions(t, tt)
	hoverMapNode(t, tt, d, ch.Name)
	assertMapActions(t, tt, channel)
	gear, _ := tt.Find(channel)
	tt.MoveTo(blank)
	assertMapActions(t, tt)
	tt.MoveTo(gear.Center())
	assertMapActions(t, tt, channel)
	tt.MoveTo(blank)
	if err := tt.Hover("配置设备 · 工作电脑"); err != nil {
		t.Fatal(err)
	}
	assertMapActions(t, tt, send, receive, edit)
	if err := tt.Hover("配置设备 · " + ch.Name); err != nil {
		t.Fatal(err)
	}
	assertMapActions(t, tt, channel)
	tt.MoveTo(blank)
	assertMapActions(t, tt)
}

func TestDeviceMapTabToDirections(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	if err := tt.Focus("配置设备 · 工作电脑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"设备外观 · 工作电脑", "本机 → 工作电脑", "工作电脑 → 本机"} {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if !tt.Focused(label) {
			t.Fatalf("Tab did not reach %q", label)
		}
	}
	gear, _ := tt.Find("工作电脑 → 本机")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	assertMapPopover(t, tt, "工作电脑 → 本机", gear)
}

func assertMapPopover(t *testing.T, tt *ui.Tester, title string, gear ui.Rect) ui.Rect {
	t.Helper()
	node, ok := tt.AccessByRole(ui.RolePopup, title)
	if !ok || node.Offscreen {
		t.Fatalf("no visible popover %q: %v", title, tt.Texts())
	}
	box := node.Bounds
	dx := max(0, box.X-gear.X-gear.W, gear.X-box.X-box.W)
	dy := max(0, box.Y-gear.Y-gear.H, gear.Y-box.Y-box.H)
	if box.Contains(gear.Center()) || max(dx, dy) > 65 || box.W > 310 || box.H < 90 {
		t.Fatalf("popover %v should sit beside gear %v", box, gear)
	}
	return box
}

func TestDeviceMapGearPopover(t *testing.T) {
	for _, tc := range []struct {
		theme string
		w, h  int
	}{{"light", 1190, 780}, {"dark", 600, 480}} {
		t.Run(tc.theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", tc.theme)
			tt := mapTestView(t, d, tc.w, tc.h)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			closed := func() {
				t.Helper()
				_, panel := tt.AccessByRole(ui.RoleGroup, "设备设置")
				open := false
				for _, item := range tt.AccessAll() {
					if item.Role == ui.RolePopup && !item.Offscreen {
						open = true
					}
				}
				if open || panel || d.page != "devices" {
					t.Fatal("expected to stay on map with popover dismissed")
				}
			}
			send, receive := "本机 → 工作电脑", "工作电脑 → 本机"
			hoverMapNode(t, tt, d, "工作电脑")
			out, ok := tt.Find(send)
			if !ok {
				t.Fatal("missing send control")
			}
			in, ok := tt.Find(receive)
			if !ok {
				t.Fatal("missing receive control")
			}
			click(send)
			first := assertMapPopover(t, tt, send, out)
			if first.Contains(in.Center()) {
				t.Fatal("reverse control is hidden")
			}
			if first.X < 0 || first.X+first.W > float32(tc.w) || first.Y < 0 || first.Y+first.H > float32(tc.h) {
				t.Fatalf("popover is clipped %+v", first)
			}
			click(receive)
			second := assertMapPopover(t, tt, receive, in)
			if second.Contains(out.Center()) || !tt.HasText("本机接收") {
				t.Fatal("reverse control was not reachable in one click")
			}
			mapTestShot(t, tt, "receive-"+tc.theme)
			click(receive)
			closed()
			hoverMapNode(t, tt, d, "工作电脑")
			click(send)
			tt.ClickAt(ui.Point{X: float32(tc.w - 12), Y: 80})
			tt.Frame()
			closed()
			ch := d.live.Devices.Channels()[0]
			hoverMapNode(t, tt, d, ch.Name)
			label := d.tr("外部渠道设置") + " · " + ch.Name
			gear, ok := tt.Find(label)
			if !ok {
				t.Fatal("missing channel gear")
			}
			click(label)
			assertMapPopover(t, tt, ch.Name, gear)
			mapTestShot(t, tt, "channel-"+tc.theme)
			click("关闭")
			closed()
			hoverMapNode(t, tt, d, "工作电脑")
			click(send)
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			closed()
		})
	}
}
