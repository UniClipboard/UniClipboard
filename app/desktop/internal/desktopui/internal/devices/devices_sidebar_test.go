package devices

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func deviceSidebarButton(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	row, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok || row.Offscreen || row.Disabled {
		t.Fatalf("sidebar button %q not reachable: %+v", name, row)
	}
	return row
}

func TestDeviceSidebarSelectionAcrossRefresh(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	tt := mapTestView(t, d, 1176, 752)
	peer := d.deviceByID("windows")
	name := peer.displayName()
	before := deviceSidebarButton(t, tt, name)
	stage := deviceSidebarButton(t, tt, "配置设备 · "+name)
	if before.Bounds.W < 160 || before.Bounds.H < 42 || before.Bounds.X+before.Bounds.W >= stage.Bounds.X {
		t.Fatalf("expected a full-width row inside the sidebar: %v", before.Bounds)
	}
	if err := tt.Hover(name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceMap.activeNode() != peer.id || d.deviceList.Value != deviceMapOverview {
		t.Fatal("hover should highlight the peer without selecting it")
	}
	if got := deviceSidebarButton(t, tt, "配置设备 · "+name); got.Bounds != stage.Bounds {
		t.Fatal("hover shifted the map")
	}
	deviceSidebarButton(t, tt, "本机 → "+name)
	pt := before.Bounds.Center()
	pt.X = before.Bounds.X + 16 // The avatar is part of the same click target.
	tt.Press(pt, 0)
	peer.bindings[0].connection = "disconnected"
	d.publish()
	tt.Frame()
	after := deviceSidebarButton(t, tt, name)
	if after.Bounds != before.Bounds || after.Description == before.Description {
		t.Fatalf("status refresh should update the existing row in place: %v -> %v", before, after)
	}
	tt.Release(pt)
	tt.Frame()
	if !deviceSidebarButton(t, tt, name).Selected || d.deviceList.Value != peer.id {
		t.Fatal("status refresh dropped the click or selected a different device")
	}
	mapTestShot(t, tt, "roster-selected")
	home := d.deviceByID("local").displayName()
	if err := tt.Click("配置设备 · " + home); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if deviceSidebarButton(t, tt, name).Selected || !deviceSidebarButton(t, tt, home).Selected {
		t.Fatal("sidebar selection did not follow the card")
	}
}

func TestDeviceSidebarSearchKeepsMap(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	d.deviceMap.hideChannels = true
	tt := mapTestView(t, d, 1176, 752)
	peer := deviceSidebarButton(t, tt, "配置设备 · 工作电脑")
	if _, ok := tt.AccessByRole(ui.RoleButton, d.candidates[0].Name); ok {
		t.Fatal("suggestions should stay off the default list")
	}
	if err := tt.Click("查找设备"); err != nil {
		t.Fatal(err)
	}
	tt.Type(" 本机 ")
	tt.Frame()
	home := deviceSidebarButton(t, tt, d.deviceByID("local").displayName())
	if !strings.HasSuffix(home.Description, " · 本机") {
		t.Fatalf("local identity missing from %q", home.Description)
	}
	if got := deviceSidebarButton(t, tt, "配置设备 · 工作电脑"); got.Bounds != peer.Bounds {
		t.Fatal("filtering moved the map")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("not-a-matching-name")
	tt.Frame()
	if !tt.HasText("未找到设备") {
		t.Fatal("empty results missing")
	}
	tt.Key(0, ui.KeyEscape)
	ch := d.actions.Channels()[0]
	tt.Type(ch.Name)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "配置设备 · "+ch.Name); ok {
		t.Fatal("filtering should not reveal hidden layers")
	}
	if err := tt.Click(ch.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !deviceSidebarButton(t, tt, ch.Name).Selected || d.deviceMap.query.Peek() != ch.Name || d.deviceList.Value != "channel:"+ch.ID {
		t.Fatal("channel selection should preserve the search")
	}
	deviceSidebarButton(t, tt, "配置设备 · "+ch.Name)
}

func TestDeviceSidebarCatAndBadge(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDeviceSurface(t, theme, nil)
			tt := mapTestView(t, d, 1176, 752)
			peer := d.deviceByID("windows")
			b := deviceSidebarButton(t, tt, peer.displayName()).Bounds
			face := ui.Rect{X: b.X + 13, Y: b.Y + 14, W: 18, H: 10}
			badge := ui.Rect{X: b.X + 5, Y: b.Y + 25, W: 15, H: 15}
			dot := ui.Rect{X: b.X + 27, Y: b.Y + 28, W: 10, H: 10}
			connected := tt.Image()
			peer.bindings[0].connection = "connecting"
			d.publish()
			tt.Frame()
			pc := tt.Image()
			if regionPixelsEqual(connected, pc, dot) || !regionPixelsEqual(connected, pc, face) || !regionPixelsEqual(connected, pc, badge) {
				t.Fatal("connection refresh should repaint only the status dot on the avatar")
			}
			peer.deviceInfo.Kind = engineapi.DeviceKindPhone
			d.publish()
			tt.Frame()
			phone := tt.Image()
			if !regionPixelsEqual(pc, phone, face) || regionPixelsEqual(pc, phone, badge) {
				t.Fatal("hardware change should repaint only the avatar badge")
			}
			peer.fingerprint = d.deviceByID("linux").fingerprint
			d.publish()
			tt.Frame()
			if regionPixelsEqual(phone, tt.Image(), face) {
				t.Fatal("cat did not follow the new fingerprint")
			}
		})
	}
}

func TestDeviceSidebarScroll(t *testing.T) {
	d := newDeviceSurface(t, "dark", nil)
	d.language = "de"
	sample := *d.deviceByID("windows")
	d.devices = []device{*d.deviceByID("local")}
	for i := range 20 {
		v := sample
		v.id, v.name = fmt.Sprintf("peer-%d", i), fmt.Sprintf("Arbeitsplatzrechner %02d", i+1)
		d.devices = append(d.devices, v)
	}
	tt := mapTestView(t, d, 960, 560)
	last := d.devices[len(d.devices)-1]
	search, ok := tt.AccessByRole(ui.RoleTextField, d.tr("查找设备"))
	if !ok || search.Offscreen {
		t.Fatal("missing search field")
	}
	if row, ok := tt.AccessByRole(ui.RoleButton, last.name); ok && !row.Offscreen {
		t.Fatal("twenty full-height rows should require scrolling")
	}
	tt.Scroll(deviceSidebarButton(t, tt, d.devices[1].name).Bounds.Center(), 0, 10000)
	tt.Frame()
	tt.Frame()
	deviceSidebarButton(t, tt, d.actions.Channels()[0].Name)
	deviceSidebarButton(t, tt, last.name)
	if err := tt.Click(last.name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceList.Value != last.id || !deviceSidebarButton(t, tt, last.name).Selected {
		t.Fatal("selecting the last peer reset the scroll position")
	}
	if field, ok := tt.AccessByRole(ui.RoleTextField, d.tr("查找设备")); !ok || field.Bounds != search.Bounds {
		t.Fatal("the filter must remain pinned above the scrolling rows")
	}
	mapTestShot(t, tt, "roster-20-de")
	if err := tt.Click(d.tr("查找设备")); err != nil {
		t.Fatal(err)
	}
	tt.Type("arbeitsplatz")
	tt.Frame()
	deviceSidebarButton(t, tt, d.devices[1].name)
}
