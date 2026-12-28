package devices

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDeviceMapLeaveConnection(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	tt := mapTestView(t, d, 1190, 780)
	for _, name := range []string{"配置设备 · 工作电脑", "配置设备 · Linux 工作站"} {
		if err := tt.Focus(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if name == "配置设备 · 工作电脑" {
			if err := tt.Focus("工作电脑 → 本机"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if err := tt.Focus("缩小地图"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if id := d.deviceMap.focus.Peek(); id != "" {
			t.Errorf("focus kept %q after leaving %q", id, name)
		}
	}
	hoverMapNode(t, tt, d, "工作电脑")
	gear, ok := tt.Find("本机 → 工作电脑")
	if !ok {
		t.Fatal("missing send gear")
	}
	tt.Drag(gear.Center(), ui.Point{X: gear.X, Y: -15})
	tt.Frame()
	if id := d.deviceMap.focus.Peek(); id != "" || d.busy {
		t.Errorf("invalid drop left focus=%q busy=%v", id, d.busy)
	}
}
