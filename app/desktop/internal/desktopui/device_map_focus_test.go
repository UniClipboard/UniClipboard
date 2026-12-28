package desktopui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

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
	ch := d.channels[0]
	channel := "外部渠道设置 · " + ch.name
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
	hoverMapNode(t, tt, d, ch.name)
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
	if err := tt.Hover("配置设备 · " + ch.name); err != nil {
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

func TestDeviceMapLeaveConnection(t *testing.T) {
	d := newFixtureDesktop(t, "devices", "light")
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
	tt.Drag(gear.Center(), ui.Point{X: gear.X, Y: 15})
	tt.Frame()
	if id := d.deviceMap.focus.Peek(); id != "" || d.live.busy {
		t.Errorf("invalid drop left focus=%q busy=%v", id, d.live.busy)
	}
}
