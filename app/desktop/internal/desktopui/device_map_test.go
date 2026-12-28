package desktopui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func mapTestView(t *testing.T, d *viewState, w, h int) *ui.Tester {
	t.Helper()
	d.setWorkspace("devices")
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
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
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
	name := d.deviceByID("windows").displayName()
	hoverMapNode(t, tt, d, name)
	if err := tt.Click("本机 → " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceMap.activeGear().id == "" || !d.deviceMap.activeGear().send {
		t.Fatal("send gear did not open send options")
	}
	mapTestShot(t, tt, "native-policy")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if d.deviceMap.activeGear().id != "" || d.page != "devices" {
		t.Fatalf("escape left map: %s", d.page)
	}
	if err := tt.Click("配置设备 · " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceList.Value != "windows" {
		t.Fatal("device did not open details")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceList.Value != deviceMapOverview {
		t.Fatal("did not return to map")
	}
}

func TestDeviceMapDrag(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1190, 780)
	stage, ok := tt.Find("连接地图")
	if !ok {
		t.Fatal("missing canvas")
	}
	name := d.deviceByID("windows").displayName()
	hoverMapNode(t, tt, d, name)
	gear, ok := tt.Find("本机 → " + name)
	if !ok {
		t.Fatalf("no gear %v", tt.Texts())
	}
	peer, ok := tt.Find("配置设备 · " + name)
	if !ok {
		t.Fatal("no peer")
	}
	point := gear.Center()
	point.Y -= 24
	tt.Drag(point, peer.Center())
	if d.live.busy || d.deviceMap.activeGear().id != "" {
		t.Fatal("dropping on a card should cancel")
	}
	tt.Drag(point, ui.Point{X: stage.X + 28, Y: stage.Y + 72})
	settleFixtureHistory(t, tt, d)
	v := *d.deviceByID("windows")
	if on, _ := d.mapDirection(v, true); on {
		t.Fatalf("drag at %v from %v did not stop send, pose %+v", point, gear, d.deviceMap.pose.Peek())
	}
	if on, _ := d.mapDirection(v, false); !on {
		t.Fatal("drag changed receive")
	}
	mapTestShot(t, tt, "native-paused")
	hoverMapNode(t, tt, d, name)
	if err := tt.Click("本机 → " + name + " · 恢复此方向"); err != nil {
		t.Fatal(err)
	}
	settleFixtureHistory(t, tt, d)
	if on, _ := d.mapDirection(*d.deviceByID("windows"), true); !on {
		t.Fatal("plus did not restore send")
	}
	tt.Drag(gear.Center(), ui.Point{X: gear.Center().X + 13, Y: gear.Center().Y - 35})
	if d.live.busy || d.deviceMap.activeGear().id != "" {
		t.Fatal("moving close to the arrow should not change it")
	}
	tt.Drag(gear.Center(), ui.Point{X: stage.X + 46, Y: stage.Y + 100})
	settleFixtureHistory(t, tt, d)
	if on, _ := d.mapDirection(*d.deviceByID("windows"), true); on || d.deviceMap.activeGear().id != "" {
		t.Fatal("dragging the gear did not stop its direction")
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
			if d.live.busy || d.deviceMap.activeGear().id != "" {
				t.Fatal("a drag must not edit a path before release")
			}
			mapTestShot(t, tt, tc.name+"-drag")
			tt.Release(drop)
			tt.Frame()
			if d.deviceMap.activeGear().id != "" || d.mapPolicy.batch != nil {
				t.Fatal("dropping an arrow must apply all paths without prompting")
			}
			settleFixtureHistory(t, tt, d)
			hoverMapNode(t, tt, d, "Linux 工作站")
			mapTestShot(t, tt, tc.name+"-dropped")
			if _, ok := tt.Find(tc.arrow + " · 恢复此方向"); !ok {
				t.Fatal("the dropped direction is still active")
			}
			for id, want := range map[string]engineapi.BindingSyncPolicy{
				"b3": {Text: off, Images: tc.keep, Files: tc.keep},
				"b4": {Text: tc.keep, Images: tc.keep, Files: off},
			} {
				_, b := d.findDeviceBinding(id)
				if b == nil || !b.syncEnabled || b.revision != 2 {
					t.Fatalf("expected exactly one policy update on enabled path %s", id)
				}
				if b.policy != want {
					t.Fatalf("%s should retain only the reverse policy %+v, got %+v", id, want, b.policy)
				}
			}
			if _, other := d.findDeviceBinding("b1"); other == nil || other.revision != 1 {
				t.Fatal("drag changed a different peer")
			}
		})
	}
}

func TestDeviceMapLayers(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	source := d.candidates[0]
	other := source
	other.name, other.backendID = "另一渠道", "test.instance"
	d.candidates = append(d.candidates, other)
	tt := mapTestView(t, d, 1190, 780)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	label := "配置设备 · " + d.channels[0].name
	click("外部渠道")
	if _, ok := tt.Find(label); ok {
		t.Fatal("hidden channel left a card on the map")
	}
	click("外部渠道")
	if _, ok := tt.Find(label); !ok {
		t.Fatal("channel did not return")
	}
	click("可能认识")
	mapTestShot(t, tt, "native-candidates")
	if _, ok := tt.Find("本机 → " + source.name); ok {
		t.Fatal("candidate exposed an editable direction")
	}
	click("配置设备 · " + other.name)
	if d.deviceList.Value != other.selectionID() || !tt.HasText(other.name) || other.selectionID() == source.selectionID() {
		t.Fatal("candidate lost its sync instance")
	}
	click("关闭")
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
			if _, ok := tt.AccessByRole(ui.RoleButton, "安全核对（设备指纹）"); !ok || d.deviceList.Value != "linux" {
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
			d.deviceMap.query.Set("")
			tt.Frame()
			click("查找设备")
			tt.Type("书房")
			click("书房 iMac")
			if !tt.HasText("发起连接") || !d.deviceMap.showCandidates {
				t.Fatal("search did not reveal the selected suggestion")
			}
		})
	}
}

func TestDeviceMapRosterKeepsVisibleZoom(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1176, 752)
	focus := func(zoom float32, name string) mapPose {
		t.Helper()
		d.deviceMap.pose.Set(mapPose{zoom: zoom})
		tt.Frame()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		return d.deviceMap.pose.Peek()
	}
	if got := focus(1.25, d.deviceByID("local").displayName()); got.zoom != 1.25 {
		t.Fatalf("selecting the centered card reset zoom: %+v", got)
	}
	if got := focus(5, "工作电脑"); got != (mapPose{zoom: 1}) {
		t.Fatalf("offscreen selection did not fit the map: %+v", got)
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
	click("配置设备 · " + d.deviceByID("phone").displayName())
	const path = "同步 跨网络同步"
	if !d.deviceByID("phone").bindings[0].syncEnabled {
		click(path)
	}
	click("仅接收")
	before, _ := tt.AccessByRole(ui.RoleButton, "仅接收")
	click(path)
	if dir, ok := tt.AccessByRole(ui.RoleButton, "仅接收"); !ok || !dir.Disabled || !dir.Selected || dir.Bounds != before.Bounds || !tt.HasText("已暂停") {
		t.Fatal("pause should lock the saved choice in place")
	}
	click(path)
	if dir, ok := tt.AccessByRole(ui.RoleButton, "仅接收"); !ok || !dir.Selected || dir.Disabled {
		t.Fatal("resume did not restore the saved direction")
	}
}

func TestDeviceMapInlineControls(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1176, 752)
	stage, ok := tt.Find("连接地图")
	if !ok {
		t.Fatal("missing map")
	}
	for _, action := range []string{"配置设备 · 工作电脑", "批量设置", "取消", "关闭", "待批准请求", "关闭", "配置设备 · " + d.channels[0].name, "关闭", "配置设备 · MacBook Pro"} {
		if err := tt.Click(action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		if action == "批量设置" {
			if _, ok := tt.AccessByRole(ui.RoleCheckBox, "本机自动发送 · 图片"); !ok || d.deviceList.Value != "windows" {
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
	if d.deviceList.Value != deviceMapOverview {
		t.Fatal("clicking the background did not dismiss the panel")
	}
}

func TestDeviceMapChangeTargetInPlace(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1176, 752)
	for _, step := range []struct{ label, id string }{
		{"配置设备 · Linux 工作站", "linux"},
		{"配置设备 · 工作电脑", "windows"},
		{"配置设备 · 工作电脑", deviceMapOverview},
		{"配置设备 · 工作电脑", "windows"},
	} {
		if err := tt.Click(step.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if d.deviceList.Value != step.id {
			t.Fatalf("%s selected %s", step.label, d.deviceList.Value)
		}
	}
	hoverMapNode(t, tt, d, "工作电脑")
	if err := tt.Click("本机 → 工作电脑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleGroup, "设备设置"); ok || d.deviceMap.activeGear().id != "windows" || !tt.HasText("本机自动发送") {
		t.Fatalf("clicking an arrow should replace the device controls in one click: panel=%v selection=%s gear=%+v send=%v", ok, d.deviceList.Value, d.deviceMap.activeGear(), tt.HasText("本机自动发送"))
	}
}

func TestDeviceMapPanelAvatar(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
	tt := mapTestView(t, d, 1176, 752)
	if err := tt.Click("配置设备 · 工作电脑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	panel, ok := tt.AccessByRole(ui.RoleGroup, "设备设置")
	if !ok || !tt.HasText("配对小猫") {
		t.Fatal("missing pairing cat in settings")
	}
	// A new hardware category only repaints the badge. A new fingerprint changes the cat.
	face := ui.Rect{X: panel.Bounds.X + 20, Y: panel.Bounds.Y + 22, W: 18, H: 10}
	badge := ui.Rect{X: panel.Bounds.X + 34, Y: panel.Bounds.Y + 36, W: 16, H: 15}
	computer := tt.Image()
	peer := d.deviceByID("windows")
	peer.deviceInfo = &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid}
	d.publishView()
	tt.Frame()
	phone := tt.Image()
	if !regionPixelsEqual(computer, phone, face) || regionPixelsEqual(computer, phone, badge) {
		t.Fatal("device category should change only the avatar badge")
	}
	peer.fingerprint = d.deviceByID("linux").fingerprint
	d.publishView()
	tt.Frame()
	if regionPixelsEqual(phone, tt.Image(), face) {
		t.Fatal("pairing cat did not follow the peer fingerprint")
	}
}

func TestDeviceMapScale(t *testing.T) {
	for _, tc := range []struct {
		count, channels, w, h int
		theme, lang           string
	}{
		{0, 0, 1050, 680, "light", "zh-CN"},
		{5, 1, 1176, 752, "light", "zh-CN"},
		{10, 2, 1176, 752, "dark", "zh-CN"},
		{20, 3, 1376, 900, "light", "zh-CN"},
		{6, 1, 600, 480, "light", "de"},
	} {
		t.Run(fmt.Sprintf("%d", tc.count), func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", tc.theme)
			d.live.config.Path = ""
			setFixtureLanguage(d, tc.lang)
			v := *d.deviceByID("windows")
			home := *d.deviceByID("local")
			home.name = "DESKTOP-HI8K"
			d.devices = []device{home}
			d.pending = nil
			d.channels = nil
			d.candidates = nil
			models := []struct {
				name string
				info engineapi.DeviceInfo
			}{
				{"Mac-mini.local", engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSMacOS}},
				{"iPhone 15 Pro", engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSiOS}},
				{"ThinkPad X1", engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux}},
				{"Pixel 9", engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid}},
				{"iPad Air", engineapi.DeviceInfo{Kind: engineapi.DeviceKindTablet, OS: engineapi.DeviceOSiOS}},
			}
			for i := range tc.count {
				model := models[i%len(models)]
				peer := v
				peer.id, peer.name, peer.deviceInfo = fmt.Sprintf("test-%d", i), model.name, &model.info
				if i >= len(models) {
					peer.name += fmt.Sprintf(" %d", 1+i/len(models))
				}
				peer.fingerprint = fmt.Sprintf("%032X", i+1)
				peer.bindings = []deviceBinding{v.bindings[0]}
				peer.bindings[0].id = "path-" + peer.id
				if i%2 == 1 {
					peer.bindings[0].connection = "disconnected"
				}
				lan := peer.bindings[0]
				lan.id, lan.instanceID, lan.implementationID = "lan-"+peer.id, engineapi.LANInstance, engineapi.LANInstance
				switch i % 5 {
				case 1:
					peer.bindings[0] = lan
				case 2, 3, 4:
					lan.syncEnabled = i%5 != 3
					if i%5 == 4 {
						lan.state = "pending"
						d.pending = append(d.pending, pendingDevice{id: peer.id, name: peer.name, fingerprint: peer.fingerprint, paths: []pendingPath{{id: lan.id, instanceID: lan.instanceID, state: lan.state}}})
					}
					peer.bindings = append(peer.bindings, lan)
				}
				d.devices = append(d.devices, peer)
			}
			for i := range tc.channels {
				d.channels = append(d.channels, externalChannel{id: fmt.Sprint(i), name: []string{"微信输入法", "工作空间", "个人空间"}[i], backendID: "wx.bridge", enabled: true})
			}
			tt := mapTestView(t, d, tc.w, tc.h)
			stage, ok := tt.Find(d.tr("连接地图"))
			if !ok {
				t.Fatalf("map missing: %v", tt.Texts())
			}
			for _, peer := range d.devices {
				rect, ok := tt.Find(d.tr("配置设备") + " · " + peer.displayName())
				if !ok || rect.X < stage.X-1 || rect.Y < stage.Y-1 || rect.X+rect.W > stage.X+stage.W+1 || rect.Y+rect.H > stage.Y+stage.H+1 {
					t.Fatalf("peer %q clipped %v in %v", peer.id, rect, stage)
				}
			}
			if tc.count == 5 {
				for _, step := range []string{"设备外观 · Mac-mini.local", "迷你主机", "银白", "应用", "设备外观 · ThinkPad X1", "笔记本", "紫丁香", "应用"} {
					if name, ok := strings.CutPrefix(step, "设备外观 · "); ok {
						hoverMapNode(t, tt, d, name)
					}
					if err := tt.Click(step); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if step == "紫丁香" {
						mapTestShot(t, tt, "native-appearance")
					}
				}
				if d.mapArt.saved["test-0"].Shape != "mini" || d.mapArt.saved["test-2"].Shape != "laptop" {
					t.Fatal("card appearance was not saved for the selected device")
				}
			}
			tt.MoveTo(ui.Point{X: 1, Y: 1})
			mapTestShot(t, tt, fmt.Sprintf("idle-%d", tc.count))
			if tc.count > 7 {
				node, _ := tt.Find("配置设备 · " + models[0].name)
				tt.MoveTo(node.Center())
				tt.Frame()
				if _, ok := tt.Find("本机 → " + models[0].name); !ok {
					t.Fatal("dense hover did not expose controls")
				}
			}
			mapTestShot(t, tt, fmt.Sprintf("native-%d", tc.count))
			if tc.count == 5 {
				for _, entry := range []struct{ node, gear, shot string }{
					{"ThinkPad X1", "本机 → ThinkPad X1", "both-paths"},
					{"微信输入法", "外部渠道设置 · 微信输入法", "paths-and-plugin"},
				} {
					hoverMapNode(t, tt, d, entry.node)
					mapTestShot(t, tt, "hover-"+entry.shot)
					if err := tt.Click(entry.gear); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					mapTestShot(t, tt, entry.shot)
					tt.Key(0, ui.KeyEscape)
					tt.Frame()
				}
			}
			tt.Scroll(stage.Center(), 0, -64)
			if d.deviceMap.pose.Peek().zoom <= 1 {
				t.Fatal("wheel did not zoom")
			}
			if err := tt.Click(d.tr("适应画布")); err != nil {
				t.Fatal(err)
			}
			if d.deviceMap.pose.Peek().zoom != 1 {
				t.Fatal("fit did not reset zoom")
			}
		})
	}
}
