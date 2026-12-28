package devices

import (
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func mapTestView(t *testing.T, d *deviceSurface, w, h int) *ui.Tester {
	t.Helper()
	d.width = w
	tt := ui.NewTesterWith(d.view, float32(w), float32(h), ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	return tt
}

func hoverMapNode(t *testing.T, tt *ui.Tester, d *deviceSurface, name string) {
	t.Helper()
	if err := tt.Hover(d.tr("配置设备") + " · " + name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func mapTestShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("UNIC_DEVICE_MAP_SHOT_DIR"); dir != "" {
		designspec.SaveShot(t, dir, name+".png", tt.Image())
	}
}

func regionPixelsEqual(a, b *image.RGBA, r ui.Rect) bool {
	x0, y0 := int(math.Floor(float64(r.X))), int(math.Floor(float64(r.Y)))
	bounds := image.Rect(x0, y0, int(math.Ceil(float64(r.X+r.W))), int(math.Ceil(float64(r.Y+r.H)))).Intersect(a.Bounds()).Intersect(b.Bounds())
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}

func TestDeviceMapDrag(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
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
	if d.busy || d.deviceMap.activeGear().id != "" {
		t.Fatal("dropping on a card should cancel")
	}
	tt.Drag(point, ui.Point{X: stage.X + 28, Y: stage.Y + 72})
	d.settle(t, tt, nil)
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
	d.settle(t, tt, nil)
	if on, _ := d.mapDirection(*d.deviceByID("windows"), true); !on {
		t.Fatal("plus did not restore send")
	}
	tt.Drag(gear.Center(), ui.Point{X: gear.Center().X + 13, Y: gear.Center().Y - 35})
	if d.busy || d.deviceMap.activeGear().id != "" {
		t.Fatal("moving close to the arrow should not change it")
	}
	tt.Drag(gear.Center(), ui.Point{X: stage.X + 46, Y: stage.Y + 100})
	d.settle(t, tt, nil)
	if on, _ := d.mapDirection(*d.deviceByID("windows"), true); on || d.deviceMap.activeGear().id != "" {
		t.Fatal("dragging the gear did not stop its direction")
	}
}

func TestDeviceMapLayers(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	source := d.candidates[0]
	other := source
	other.Name, other.BackendID = "另一渠道", "test.instance"
	d.candidates = append(d.candidates, other)
	tt := mapTestView(t, d, 1190, 780)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	label := "配置设备 · " + d.actions.Channels()[0].Name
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
	if _, ok := tt.Find("本机 → " + source.Name); ok {
		t.Fatal("candidate exposed an editable direction")
	}
	click("配置设备 · " + other.Name)
	if d.deviceList.Value != candidateSelectionID(other) || !tt.HasText(other.Name) || candidateSelectionID(other) == candidateSelectionID(source) {
		t.Fatal("candidate lost its sync instance")
	}
	click("关闭")
}

func TestDeviceMapRosterKeepsVisibleZoom(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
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

func TestDeviceMapChangeTargetInPlace(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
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
	d := newDeviceSurface(t, "light", nil)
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
	d.publish()
	tt.Frame()
	phone := tt.Image()
	if !regionPixelsEqual(computer, phone, face) || regionPixelsEqual(computer, phone, badge) {
		t.Fatal("device category should change only the avatar badge")
	}
	peer.fingerprint = d.deviceByID("linux").fingerprint
	d.publish()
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
			data := fixtures.Desktop(tc.theme)
			data.Config.Desktop.Language = tc.lang
			data.Candidates = nil
			v := data.Status.Peers[0]
			data.Status = api.Status{ID: data.Status.ID, Name: "DESKTOP-HI8K"}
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
				peer.ID, peer.Name, peer.DeviceInfo = fmt.Sprintf("test-%d", i), model.name, &model.info
				if i >= len(models) {
					peer.Name += fmt.Sprintf(" %d", 1+i/len(models))
				}
				peer.Fingerprint = fmt.Sprintf("%032X", i+1)
				peer.Bindings = []engineapi.DeviceBinding{v.Bindings[0]}
				peer.Bindings[0].ID = "path-" + peer.ID
				if i%2 == 1 {
					peer.Bindings[0].Connection = "disconnected"
				}
				lan := peer.Bindings[0]
				lan.ID, lan.InstanceID = "lan-"+peer.ID, engineapi.LANInstance
				switch i % 5 {
				case 1:
					peer.Bindings[0] = lan
				case 2, 3, 4:
					lan.SyncEnabled = i%5 != 3
					if i%5 == 4 {
						lan.State = "pending"
						data.Status.Pending = append(data.Status.Pending, api.PendingPeer{
							ID: peer.ID, Name: peer.Name, Fingerprint: peer.Fingerprint, Paths: []engineapi.DeviceBinding{lan},
						})
					}
					peer.Bindings = append(peer.Bindings, lan)
				}
				data.Status.Peers = append(data.Status.Peers, peer)
			}
			for i := range tc.channels {
				data.Status.Peers = append(data.Status.Peers, api.PeerStatus{Kind: "external", ID: fmt.Sprint(i), Name: []string{"微信输入法", "工作空间", "个人空间"}[i], BackendID: "wx.bridge", Enabled: true})
			}
			d := deviceSurfaceWithData(t, data, nil)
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
