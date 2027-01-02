package devices

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func TestDeviceMapPathStates(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	v := *d.deviceByID("windows")
	v.id = "example"
	cross := v.bindings[0]
	lan := cross
	lan.id, lan.instanceID = "local-path", engineapi.LANInstance
	lan.connection = "disconnected"
	check := func(a, b desktopkit.IconName, first, second string) {
		t.Helper()
		paths := d.mapDevicePaths(v)
		if len(paths) != 2 || paths[0].label != "跨网" || paths[1].label != "局域网" ||
			paths[0].icon != a || paths[1].icon != b ||
			paths[0].detail != "跨网络同步 · "+first || paths[1].detail != "局域网直连 · "+second {
			t.Fatalf("want %s / %s, got %+v", first, second, paths)
		}
	}
	const on, absent, pending, locked = desktopkit.IconCheck, desktopkit.IconRemove, desktopkit.IconHistory, desktopkit.IconLock
	// A "direct" cross-network connection must not create a LAN badge.
	cross.connectionPath, cross.connection = "", "connected"
	v.bindings = []deviceBinding{cross}
	check(on, absent, "已启用 · 在线", "未添加")
	cross.connectionPath = "direct"
	v.bindings = []deviceBinding{lan}
	check(absent, on, "未添加", "已启用 · 离线")
	v.bindings = []deviceBinding{lan, cross}
	check(on, on, "已启用 · 在线 · 直连", "已启用 · 离线")
	v.bindings[0].syncEnabled = false
	check(on, "", "已启用 · 在线 · 直连", "已暂停")
	v.bindings[0].syncEnabled = true
	d.pending = append(d.pending, pendingDevice{ID: v.id, LANRequestRestore: true})
	check(on, pending, "已启用 · 在线 · 直连", "待批准")
	d.pending = d.pending[:len(d.pending)-1]
	d.host.Sync().LanDirect.Enabled = false
	check(on, locked, "已启用 · 在线 · 直连", "渠道已关闭")
	d.host.Sync().LanDirect.Enabled = true
	d.actions.Pairing.Channel(cross.instanceID).State = "disabled"
	check(locked, on, "已停用", "已启用 · 离线")
	d.host.Sync().Enabled = false
	check(locked, locked, "全局同步已关闭", "全局同步已关闭")
}

func TestDeviceMapPathRefresh(t *testing.T) {
	d := newDeviceSurface(t, "light", nil)
	tt := mapTestView(t, d, 1190, 780)
	card := func(want ...string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleButton, "配置设备 · 工作电脑")
		if !ok || info.Offscreen {
			t.Fatal("no visible card")
		}
		for _, part := range want {
			if !strings.Contains(info.Description, part) {
				t.Fatalf("%q absent from %q", part, info.Description)
			}
		}
		return info.Bounds
	}
	before := card("跨网络同步 · 已启用", "局域网直连 · 未添加", "e2e.work · 待批准")
	v := d.deviceByID("windows")
	lan := v.bindings[0]
	lan.id, lan.instanceID, lan.state = "new", engineapi.LANInstance, "pending"
	v.bindings = append(v.bindings, lan)
	d.publish()
	tt.Frame()
	if card("局域网直连 · 待批准") != before {
		t.Fatal("review request moved the card")
	}
	d.openMapDirection(v.id, true)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleSwitch, "局域网直连 · 文本"); ok {
		t.Fatal("pending path exposed policy controls")
	}
	v.bindings[len(v.bindings)-1].state = "authorized"
	d.publish()
	tt.Frame()
	if card("局域网直连 · 已启用") != before {
		t.Fatal("approval moved the card")
	}
	for _, label := range []string{"局域网直连 · 文本", "跨网络同步 · 文本"} {
		if sw, ok := tt.AccessByRole(ui.RoleSwitch, label); !ok || sw.Disabled || sw.Offscreen {
			t.Fatalf("missing %q", label)
		}
	}
}
