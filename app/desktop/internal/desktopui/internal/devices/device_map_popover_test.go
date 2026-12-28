package devices

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDeviceMapPopoverManyPaths(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	v := d.deviceByID("windows")
	for _, name := range []string{"路径 2", "路径 3", "路径 4", "路径 5", "路径 6"} {
		b := v.bindings[0]
		b.id, b.instanceID = name, name
		v.bindings = append(v.bindings, b)
	}
	tt := mapTestView(t, d, 900, 650)
	hoverMapNode(t, tt, d, "工作电脑")
	const label = "本机 → 工作电脑"
	gear, _ := tt.Find(label)
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	box := assertMapPopover(t, tt, label, gear)
	tt.Scroll(box.Center(), 0, 500)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	last := func() ui.Rect {
		t.Helper()
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "路径 6 · 文本")
		if !ok || sw.Offscreen || !box.Contains(sw.Bounds.Center()) {
			t.Fatalf("last path not visible after scrolling: %v in %v", sw.Bounds, box)
		}
		return sw.Bounds
	}
	before := last()
	mapTestShot(t, tt, "policy-scroll")
	d.publish()
	tt.Frame()
	if after := last(); before != after {
		t.Fatalf("status refresh moved the current path from %v to %v", before, after)
	}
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

func TestDeviceMapPopoverSurvivesDenseHover(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	for _, id := range []string{"extra-1", "extra-2", "extra-3", "extra-4", "extra-5"} {
		v := *d.deviceByID("windows")
		v.id, v.name = id, id
		d.devices = append(d.devices, v)
	}
	tt := mapTestView(t, d, 1190, 780)
	card, _ := tt.Find("配置设备 · 工作电脑")
	tt.MoveTo(card.Center())
	tt.Frame()
	label := "本机 → 工作电脑"
	gear, ok := tt.Find(label)
	if !ok {
		t.Fatal("dense mode did not expand")
	}
	tt.ClickAt(gear.Center())
	tt.Frame()
	box := assertMapPopover(t, tt, label, gear)
	tt.MoveTo(box.Center())
	d.publish()
	tt.Frame()
	if after := assertMapPopover(t, tt, label, gear); after != box {
		t.Fatal("hover or status refresh moved popup")
	}
	mapTestShot(t, tt, "dense-policy")
	stage, _ := tt.Find("连接地图")
	tt.Scroll(stage.Center(), 0, -72)
	tt.Frame()
	if d.deviceMap.activeGear().id != "" || d.deviceMap.pose.Peek().zoom <= 1 {
		t.Fatal("zoom did not dismiss the old popover")
	}
}

func TestDeviceMapGearCompactLocales(t *testing.T) {
	for _, language := range []string{"ru", "pt-BR", "de"} {
		t.Run(language, func(t *testing.T) {
			d := newDeviceSurface(t, "light", nil)
			d.language = language
			tt := mapTestView(t, d, 600, 480)
			hoverMapNode(t, tt, d, d.deviceByID("windows").displayName())
			label := d.tr("本机") + " → " + d.deviceByID("windows").displayName()
			gear, _ := tt.Find(label)
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			box := assertMapPopover(t, tt, label, gear)
			mapTestShot(t, tt, "policy-compact-"+language)
			for _, kind := range mapPolicyKinds {
				name, _ := d.mapKindLabel(kind.bit)
				node, ok := tt.AccessByRole(ui.RoleSwitch, name)
				if !ok || node.Offscreen || !box.Contains(node.Bounds.Center()) || node.Bounds.W < 60 {
					t.Fatalf("type %q clipped in %v: %+v", name, box, node)
				}
			}
			control, ok := tt.AccessByRole(ui.RoleButton, d.tr("关闭此方向"))
			if !ok || control.Offscreen || control.Bounds.X+control.Bounds.W > box.X+box.W || box.X+box.W > 600 || box.Y+box.H > 480 {
				t.Fatalf("direction action out of view in %v: %+v", box, control)
			}
		})
	}
}
