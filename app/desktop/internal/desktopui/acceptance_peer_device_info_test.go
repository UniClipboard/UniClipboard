package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/e2e/testderp"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// The map stays visible behind the settings card. OS labels on an unrelated
// node must neither satisfy a device assertion nor fail a pending request.
func mapSettingsNodes(t *testing.T, tt *ui.Tester) []ui.AccessInfo {
	t.Helper()
	if canvas, ok := tt.AccessByRole(ui.RoleRegion, "连接地图"); !ok || canvas.Offscreen {
		t.Fatal("device settings replaced the connection map")
	}
	all := tt.AccessAll()
	byID := proof.AccessByID(all)
	var nodes []ui.AccessInfo
	for _, node := range all {
		if node.Offscreen {
			continue
		}
		for p := byID[node.ParentID]; p != nil; p = byID[p.ParentID] {
			if p.Role == ui.RoleGroup && p.Name == "设备设置" {
				nodes = append(nodes, node)
				break
			}
		}
	}
	if len(nodes) == 0 {
		t.Fatal("missing visible on-map settings")
	}
	return nodes
}

func TestMapSettingsNodes(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.Box().Role(ui.RoleRegion).Label("连接地图").Style(s.Width(120), s.Height(40))
			ui.Box().Role(ui.RoleText).Label("other peer").Style(s.Width(120), s.Height(20))
			ui.Column().Role(ui.RoleGroup).Label("设备设置").Children(func() {
				ui.Column().Role(ui.RoleGroup).Label("details").Style(s.Height(20), s.Overflow(s.Clip)).Children(func() {
					for _, name := range []string{"selected peer", "hidden"} {
						ui.Box().Role(ui.RoleText).Label(name).Style(s.Width(120), s.Height(20), s.NoShrink(true))
					}
				})
			})
		})
	}, 240, 200)
	defer tt.Close()
	checkMapSettings(t, mapSettingsNodes(t, tt), []string{"details", "selected peer"}, []string{"设备设置", "other peer", "hidden"})
}

func checkMapSettings(t *testing.T, nodes []ui.AccessInfo, want, forbidden []string) {
	t.Helper()
	var names []string
	for _, node := range nodes {
		names = append(names, node.Name)
		// Category and OS can share a single line with the status.
		if node.Role == ui.RoleText && strings.Contains(node.Name, " · ") {
			names = append(names, strings.Split(node.Name, " · ")...)
		}
	}
	for _, name := range want {
		if !slices.Contains(names, name) {
			t.Fatalf("missing %q in map settings", name)
		}
	}
	for _, name := range forbidden {
		if slices.Contains(names, name) {
			t.Fatalf("unexpected %q in map settings", name)
		}
	}
}

func clickMapSetting(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func checkMapOS(t *testing.T, tt *ui.Tester, name, system string) {
	t.Helper()
	card, ok := tt.AccessByRole(ui.RoleButton, "配置设备 · "+name)
	prefix := system + " · "
	if !ok || card.Offscreen || !strings.HasPrefix(strings.TrimPrefix(card.Description, name+" · "), prefix) ||
		!slices.ContainsFunc(tt.Texts(), func(label string) bool { return strings.HasPrefix(label, prefix) }) {
		t.Fatalf("missing %s on the map card for %s", system, name)
	}
}

// Check the same synthetic peer through both entry points, including the
// fingerprint avatar that identifies it in the list and the settings card.
func checkMapDeviceList(t *testing.T, tt *ui.Tester, compact bool) {
	t.Helper()
	const name = "Linux 工作站"
	if compact {
		clickMapSetting(t, tt, "切换侧栏")
		tt.Advance(400 * time.Millisecond)
	}
	sidebar, ok := tt.AccessByRole(ui.RoleNavigation, "设备管理")
	if !ok || sidebar.Offscreen || !tt.HasText("查找设备") {
		t.Fatal("device list missing its search field")
	}
	row, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok || row.Offscreen || !sidebar.Bounds.Contains(row.Bounds.Center()) || !strings.HasPrefix(row.Description, "Linux · ") {
		t.Fatal("missing Linux peer or OS in the device list")
	}
	var cat string
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "配对小猫：") {
			if avatar, ok := tt.Find(text); ok && row.Bounds.Contains(avatar.Center()) {
				cat = text
				break
			}
		}
	}
	if cat == "" {
		t.Fatal("the Linux peer has no pairing avatar in the device list")
	}
	t.Run("device-list", func(t *testing.T) { proof.Capture(t, tt) })
	tt.ClickAt(row.Bounds.Center())
	tt.Advance(400 * time.Millisecond)
	sidebar, ok = tt.AccessByRole(ui.RoleNavigation, "设备管理")
	if visible := ok && !sidebar.Offscreen; visible == compact {
		t.Fatalf("device list visible after selection: %t, compact: %t", visible, compact)
	}
	want := []string{name, "Linux", "电脑", cat, "安全核对（设备指纹）"}
	checkMapSettings(t, mapSettingsNodes(t, tt), want, nil)
	t.Run("selected-peer", func(t *testing.T) { proof.Capture(t, tt) })
	clickMapSetting(t, tt, "关闭")
	clickMapSetting(t, tt, "配置设备 · "+name)
	checkMapSettings(t, mapSettingsNodes(t, tt), want, nil)
	if !compact {
		selected, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok || !selected.Selected || selected.Bounds != row.Bounds {
			t.Fatal("selecting the map node failed to highlight the same row in place")
		}
	}
	clickMapSetting(t, tt, "关闭")
}

func checkMapSettingsScroll(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Sync.LanDirect.Enabled = true
	data.Status.Peers[1].Bindings[1].InstanceID = engineapi.LANInstance
	tt := mapTestView(t, openFixtureDesktop(t, "devices", data).d, 1120, 540)
	proof.Capture(t, tt)
	const card = "配置设备 · Linux 工作站"
	clickMapSetting(t, tt, card)
	clickMapSetting(t, tt, "展开或收起同步策略 跨网络同步")
	row, ok := tt.AccessByRole(ui.RoleButton, "图片：双向")
	if !ok || row.Offscreen {
		t.Fatal("missing visible image policy")
	}
	lanVisible := func() bool {
		lan, ok := tt.AccessByRole(ui.RoleButton, "展开或收起同步策略 局域网直连")
		return ok && !lan.Offscreen
	}
	if lanVisible() {
		t.Fatal("LAN policy must start below the viewport")
	}
	t.Run("expanded", func(t *testing.T) { proof.Capture(t, tt) })
	before, ok := tt.Find(card)
	if !ok {
		t.Fatal("missing peer card")
	}
	scroll := func(dy float32) {
		t.Helper()
		tt.Scroll(row.Bounds.Center(), 0, dy)
		if after, ok := tt.Find(card); !ok || after != before {
			t.Errorf("panel scroll moved map card from %v to %v", before, after)
		}
	}
	scroll(120)
	if !lanVisible() {
		t.Fatal("scrolling over the image policy did not reveal the LAN policy")
	}
	t.Run("scrolled", func(t *testing.T) { proof.Capture(t, tt) })
	scroll(64)
	scroll(-120)
	scroll(-64)
	if top, ok := tt.AccessByRole(ui.RoleButton, "图片：双向"); !ok || top.Bounds != row.Bounds || lanVisible() {
		t.Fatal("scrolling back did not restore the top of the panel")
	}
	stage, ok := tt.Find("连接地图")
	if !ok {
		t.Fatal("missing map")
	}
	tt.Scroll(ui.Point{X: stage.X + 24, Y: stage.Y + 80}, 0, 64)
	if after, ok := tt.Find(card); !ok || after.W >= before.W {
		t.Fatal("wheel over the canvas did not zoom out")
	}
}

// Failure inventory:
//   - Scrolling inside device settings zooms or pans the map, including at a scroll limit.
//   - The device list and map open different settings or navigate away from the map.
//   - Selecting a row hides the docked list or leaves the narrow drawer covering the map.
//   - Local device lacks a pixel-cat avatar or computer badge, or labels its avatar as a pairing fingerprint.
//   - A pairing command can be refused before enqueue, fail at the local API,
//     or succeed without publishing the pending review.
//   - Local avatar seed reuses a pairing fingerprint or ignores DeviceID domain separation.
//   - Paired devices miss category badges, OS chips, or inspector specs, or guess from device names.
//   - Unknown or omitted device_info fails to fall back to unknown category/OS labels.
//   - Pending requests or external channels render category badges or OS labels.
//   - Fingerprints with the same original five traits render identical coats, omit the coat name, or lose the complete fingerprint.
//   - Live "peers" events fail to update a paired device's device_info in place.
//   - Independent demo/preview fixtures fail to render cleanly in light/dark themes.
func scenarioPeerDeviceInfo(t *testing.T) {
	if err := boardui.LoadFonts(); err != nil {
		t.Fatal(err)
	}
	t.Run("settings-scroll", checkMapSettingsScroll)

	t.Run("production-isolated-real-service", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		root, err := filepath.Abs("../../../..")
		if err != nil {
			t.Fatal(err)
		}
		private, err := os.MkdirTemp("/tmp", "unic-pdi-real-")
		if err != nil {
			t.Fatal(err)
		}
		// Run after the daemon cleanups so Windows can release the executable.
		t.Cleanup(func() {
			if err := os.RemoveAll(private); err != nil {
				t.Error(err)
			}
		})

		exe := filepath.Join(private, "unicd.exe")
		build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
		build.Dir = root
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build unicd: %v\n%s", err, out)
		}

		// Ticket pairing still starts the transport with automatic sync off.
		// Serve both its region map and its relay inside the isolated lab.
		relay, err := testderp.Start()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(relay.Close)

		var env []string
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "UNIC_") {
				env = append(env, v)
			}
		}

		startDaemon := func(name string) (*exec.Cmd, *api.Client, *bytes.Buffer) {
			t.Helper()
			home := filepath.Join(private, name)
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := fmt.Appendf(nil, "device_name = %q\n[telemetry]\nenabled=false\n[sync]\nenabled=false\nderp_map_url = %q\n[desktop]\nlanguage=\"zh-CN\"\n", name, relay.URL())
			if err := os.WriteFile(filepath.Join(home, "config.toml"), cfg, 0o600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			cmd := exec.CommandContext(ctx, exe)
			cmd.Env = append(slices.Clone(env), "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
			cmd.Stdout = &logs
			cmd.Stderr = &logs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				if t.Failed() {
					t.Logf("%s logs:\n%s", name, logs.String())
				}
			})
			client := api.NewClient(filepath.Join(home, "unic.sock"))
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := client.Status(ctx); err == nil {
					return cmd, client, &logs
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Fatalf("%s daemon did not become ready", name)
			return nil, nil, nil
		}

		_, client, _ := startDaemon("local-host")
		_, remote, _ := startDaemon("peer-host")

		var submitted, status atomic.Int32
		client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
			return historySendTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/peers" {
					return next.RoundTrip(r)
				}
				submitted.Add(1)
				res, err := next.RoundTrip(r)
				if res != nil {
					status.Store(int32(res.StatusCode))
				}
				return res, err
			})
		})
		desktop := fixtureDesktop(ctx, client)
		defer desktop.Close()
		d := desktop.d
		d.setWorkspace("devices")

		tt := ui.NewTesterWith(desktop.View, 1120, 760, ui.TesterOptions{})
		t.Cleanup(tt.Close)
		proof.Capture(t, tt)

		spin := func(label string, cond func() bool) {
			t.Helper()
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				// The host wake callback also publishes the view revision. Draining
				// results alone can leave the pairing sheet on the prior frame.
				d.applyLive()
				tt.Advance(20 * time.Millisecond)
				if cond() {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("timed out waiting for %s (submitted=%d HTTP=%d busy=%t service reviews=%d sheet=%t)",
				label, submitted.Load(), status.Load(), d.live.Busy, len(d.live.Devices.Reviews()), d.peers.SheetOpen())
		}

		// A visible accessibility node can precede pointer readiness. A failed
		// hit test sends no input, so stop at the first accepted press.
		spin("clickable local map node", func() bool {
			home, ok := tt.AccessByRole(ui.RoleButton, "配置设备 · local-host")
			return d.live.Browse.Loaded && len(d.live.Browse.Sources) == 1 && d.live.Browse.Sources[0].DeviceID != "" && ok && !home.Offscreen &&
				tt.Click("配置设备 · local-host") == nil
		})
		tt.Frame()
		settings := mapSettingsNodes(t, tt)
		if !slices.ContainsFunc(settings, func(node ui.AccessInfo) bool { return node.Role == ui.RoleImage && node.Name == "本机头像" }) {
			t.Fatalf("local device missing pixel-cat avatar with label 本机头像")
		}
		if slices.ContainsFunc(settings, func(node ui.AccessInfo) bool { return strings.Contains(node.Name, "配对小猫") }) {
			t.Fatal("local device settings must not label local avatar as 配对小猫")
		}
		f1, ok1 := fingerprint.LocalAvatarCatFeatures(d.live.Browse.Sources[0].DeviceID)
		f1Again, ok1Again := fingerprint.LocalAvatarCatFeatures(d.live.Browse.Sources[0].DeviceID)
		if !ok1 || !ok1Again || f1 != f1Again {
			t.Fatalf("localAvatarCatFeatures not deterministic for DeviceID %q", d.live.Browse.Sources[0].DeviceID)
		}
		wantOS := desktopkit.DeviceOSLabel(d.tr, devmodel.LocalInfo().OS)
		checkMapSettings(t, settings, []string{"电脑", wantOS}, nil)
		clickMapSetting(t, tt, "关闭")

		// Only the remote service issues an invitation. Desktop submits it once.
		var ticket string
		var exportErr error
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			ticket, exportErr = remote.ExportTicket(ctx)
			if exportErr == nil {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if ticket == "" {
			t.Fatalf("remote service did not export a ticket (reason %q, error type %T)", api.ReasonOf(exportErr), exportErr)
		}
		backendSelected := d.live.Devices.Pairing.Backend != ""
		d.peers.Connect(ticket, "")
		if !d.live.Busy {
			t.Fatal("Desktop refused the pairing request before admission")
		}
		spin("visible pending approval", func() bool {
			if !d.live.Busy && d.live.Message != "" {
				t.Fatalf("pairing failed before approval (submitted=%d HTTP=%d backend selected=%t)", submitted.Load(), status.Load(), backendSelected)
			}
			dialog, ok := tt.AccessByRole(ui.RoleDialog, "")
			return !d.live.Busy && len(d.live.Devices.Reviews()) == 1 && ok && !dialog.Offscreen && tt.HasText("核对身份")
		})
		if submitted.Load() != 1 || status.Load() < 200 || status.Load() >= 300 {
			t.Fatalf("expected one successful pairing request (submitted=%d HTTP=%d)", submitted.Load(), status.Load())
		}
		pend := d.live.Devices.Reviews()[0]
		tt.Advance(350 * time.Millisecond)
		t.Run("approval", func(t *testing.T) { proof.Capture(t, tt) })
		dialog, ok := tt.AccessByRole(ui.RoleDialog, "")
		if !ok || dialog.Offscreen || !tt.HasText("核对身份") {
			t.Fatal("pairing approval dialog is missing")
		}
		var dialogText []string
		for _, node := range tt.AccessAll() {
			if node.Role == ui.RoleText && !node.Offscreen && dialog.Bounds.Contains(node.Bounds.Center()) {
				dialogText = append(dialogText, node.Name)
			}
		}
		if !slices.Contains(dialogText, "自动同步") || !slices.Contains(dialogText, "两台设备上的小猫一致吗？") ||
			!slices.Contains(dialogText, "peer-host") {
			t.Fatalf("pending approval dialog missing the peer or fingerprint prompt: %v", dialogText)
		}
		for _, forbidden := range []string{"类别", "电脑", "未知设备", "系统", "未知系统", wantOS} {
			if slices.Contains(dialogText, forbidden) {
				t.Fatalf("pending approval dialog must omit %q", forbidden)
			}
		}
		if d.live.deviceByID(pend.ID) != nil {
			t.Fatal("peer was trusted before explicit approval")
		}

		if err := tt.Click("确认并连接"); err != nil {
			t.Fatal(err)
		}
		spin("local approval", func() bool { return !d.live.Busy })
		if len(d.live.Devices.Reviews()) != 0 || d.live.deviceByID(pend.ID) == nil || d.peers.SheetOpen() {
			t.Fatal("local approval did not replace the pending request with the trusted device")
		}
		// The closing sheet still owns accessibility during its exit. Advance
		// only the software animation clock before inspecting the roster.
		tt.Advance(350 * time.Millisecond)
		if _, modal := tt.AccessByRole(ui.RoleDialog, ""); modal || !selectedDeviceRow(tt, pend.Name) {
			t.Fatal("the roster did not select the newly approved device after the dialog closed")
		}
		checkMapSettings(t, mapSettingsNodes(t, tt), []string{"安全核对（设备指纹）"}, nil)
		t.Run("approved", func(t *testing.T) { proof.Capture(t, tt) })

		var requests []api.PendingPeer
		deadline = time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			requests, err = remote.Pending(ctx)
			if err == nil && len(requests) == 1 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if len(requests) != 1 {
			t.Fatalf("remote pending requests = %d, want 1", len(requests))
		}
		r := requests[0]
		if _, err := remote.Approve(ctx, r.ID, api.Approval{Fingerprint: r.Fingerprint, Revision: r.Revision, Bindings: r.Bindings}); err != nil {
			t.Fatal(err)
		}

		spin("real peer device_info received", func() bool {
			dev := d.live.deviceByID(pend.ID)
			return dev != nil && dev.DeviceInfo != nil && dev.DeviceInfo.Kind == engineapi.DeviceKindComputer && dev.DeviceInfo.OS == devmodel.LocalInfo().OS
		})
		tt.Frame()
		checkMapOS(t, tt, "peer-host", wantOS)
		checkMapSettings(t, mapSettingsNodes(t, tt), []string{"peer-host", "电脑", wantOS}, nil)
	})

	t.Run("production-synthetic-service-matrix", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				dark := theme == "dark"
				var mu sync.Mutex
				peers := []api.PeerStatus{
					{
						ID:           "peer-win",
						Name:         "My Phone", // Intentionally misleading name to prove zero name-guessing.
						ReportedName: "My Phone",
						Connected:    true,
						LastSeen:     time.Now().Add(-2 * time.Minute).Unix(),
						Fingerprint:  "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSWindows},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-win", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-phone",
						Name:         "Workstation",
						ReportedName: "Workstation",
						Connected:    true,
						LastSeen:     time.Now().Add(-5 * time.Minute).Unix(),
						Fingerprint:  "5D08 AA13 7E42 9B6C F1D4 30E7 82A5 C619",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindPhone, OS: engineapi.DeviceOSAndroid},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-phone", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-tablet",
						Name:         "Studio Pad",
						ReportedName: "Studio Pad",
						Connected:    true,
						LastSeen:     time.Now().Add(-8 * time.Minute).Unix(),
						Fingerprint:  "7F21 B8C4 3E90 61A5 D402 9C18 4A6E 0B73",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindTablet, OS: engineapi.DeviceOSiOS},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-tab", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "connected"}},
					},
					{
						ID:           "peer-linux",
						Name:         "Build Box",
						ReportedName: "Build Box",
						Connected:    false,
						LastSeen:     time.Now().Add(-20 * time.Minute).Unix(),
						Fingerprint:  "1C77 90AE 5B24 E6F1 03D9 A78B 4C52 8E10",
						DeviceInfo:   &engineapi.DeviceInfo{Kind: engineapi.DeviceKindComputer, OS: engineapi.DeviceOSLinux},
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-lin", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "disconnected"}},
					},
					{
						ID:           "peer-legacy",
						Name:         "Legacy Node",
						ReportedName: "Legacy Node",
						Connected:    false,
						LastSeen:     time.Now().Add(-2 * time.Hour).Unix(),
						Fingerprint:  "E310 4B6A 92CF 7D05 18A3 CC42 6F9B 20D7",
						DeviceInfo:   nil, // Omitted -> unknown fallback.
						Revision:     1,
						Bindings:     []engineapi.DeviceBinding{{ID: "b-leg", InstanceID: "builtin.tailcat", State: "authorized", SyncEnabled: true, Connection: "disconnected"}},
					},
					{
						ID:        "ch-wetype",
						Name:      "微信输入法 · 个人组",
						Kind:      "external",
						BackendID: "unic.wxime",
						Enabled:   true,
						AutoApply: true,
						Revision:  1,
					},
				}
				// These eight synthetic fingerprints select the same ears, eyes, mouth, tail and accessory.
				coats := []struct{ id, suffix, label string }{
					{"solid-black", "003B", "纯黑"},
					{"orange-tabby", "00B3", "橘虎斑"},
					{"black-and-white", "1793", "黑白"},
					{"calico", "0CD3", "三花"},
					{"silver-tabby", "5BC8", "银虎斑"},
					{"cream", "067B", "奶油白"},
					{"tortoiseshell", "002D", "玳瑁"},
					{"colorpoint", "026C", "重点色"},
				}
				pending := make([]api.PendingPeer, 0, len(coats))
				for _, coat := range coats {
					pending = append(pending, api.PendingPeer{
						ID:          coat.id,
						Name:        "Incoming " + coat.id,
						ByCode:      true,
						Fingerprint: strings.Repeat("0000 ", 7) + coat.suffix,
						Revision:    1,
						Paths:       []engineapi.DeviceBinding{{ID: "bp1", InstanceID: "builtin.tailcat", State: "pending", Revision: 1}},
						Bindings:    []api.BindingApproval{{ID: "bp1", Revision: 1}},
					})
				}

				eventNotify := make(chan api.Event, 8)
				reply := func(v any) http.HandlerFunc {
					return func(w http.ResponseWriter, _ *http.Request) {
						_ = json.NewEncoder(w).Encode(v)
					}
				}
				mux := http.NewServeMux()
				mux.HandleFunc("GET /v1/history", reply(api.HistoryPage{}))
				mux.HandleFunc("GET /v1/history/tags", reply([]string{}))
				mux.HandleFunc("GET /v1/operations", reply([]engine.Operation{}))
				mux.HandleFunc("GET /v1/candidates", reply([]api.Candidate{}))
				mux.HandleFunc("POST /v1/history/search", reply(api.HistorySearchPage{}))
				cfg := config.Default()
				cfg.Desktop.Language = "zh-CN"
				mux.HandleFunc("GET /v1/config", reply(config.State{Revision: "rev-1", Config: cfg}))
				mux.HandleFunc("GET /v1/actions", reply(map[string]any{"actions": []api.Action{}}))
				mux.HandleFunc("GET /v1/plugins", reply([]api.PluginInfo{}))
				mux.HandleFunc("GET /v1/sync-backends", reply([]api.SyncBackendInfo{
					{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", TransportKind: "peer_sessions", State: "running", Pairing: true},
					{ID: "unic.wxime", ImplementationID: "unic.wxime", TransportKind: "external", ExternalChannels: true, State: "running"},
				}))
				mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) {
					mu.Lock()
					st := api.Status{
						ID:      "local-device-stable-id",
						Name:    "Local Desktop",
						Peers:   slices.Clone(peers),
						Pending: slices.Clone(pending),
					}
					mu.Unlock()
					_ = json.NewEncoder(w).Encode(st)
				})
				mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					flusher, _ := w.(http.Flusher)
					if flusher != nil {
						flusher.Flush()
					}
					for {
						select {
						case <-r.Context().Done():
							return
						case ev := <-eventNotify:
							b, _ := json.Marshal(ev)
							_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Kind, b)
							if flusher != nil {
								flusher.Flush()
							}
						}
					}
				})

				sockDir, err := os.MkdirTemp("/tmp", "unic-pdi-syn-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
				sock := filepath.Join(sockDir, "unic.sock")
				ln, err := net.Listen("unix", sock)
				if err != nil {
					t.Fatal(err)
				}
				srv := &http.Server{Handler: mux}
				go func() { _ = srv.Serve(ln) }()
				t.Cleanup(func() { _ = srv.Close() })

				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				desktop := fixtureDesktop(ctx, api.NewClient(sock))
				defer desktop.Close()
				d := desktop.d
				d.setWorkspace("devices")
				d.theme = theme

				tt := ui.NewTesterWith(desktop.View, 1120, 760, ui.TesterOptions{Dark: dark})
				t.Cleanup(tt.Close)
				proof.Capture(t, tt)

				waitUI := func(label string, cond func() bool) {
					t.Helper()
					deadline := time.Now().Add(8 * time.Second)
					for time.Now().Before(deadline) {
						d.applyLive()
						tt.Advance(20 * time.Millisecond)
						if cond() {
							return
						}
						time.Sleep(15 * time.Millisecond)
					}
					t.Fatalf("timed out waiting for %s", label)
				}

				waitUI("initial device and operation reads", func() bool {
					return d.live.Browse.Loaded && !d.live.Browse.Loading && !fixtureDelivery(d.live).Busy() &&
						len(d.live.Browse.Sources) == 6 && len(d.live.Devices.Reviews()) == len(coats) && len(d.live.Devices.Channels()) == 1
				})

				// 1. Check each node separately. "My Phone" identifies a Windows computer.
				checkMapOS(t, tt, "My Phone", "Windows")
				checkMapOS(t, tt, "Workstation", "Android")
				checkMapOS(t, tt, "Studio Pad", "iOS")
				checkMapOS(t, tt, "Build Box", "Linux")
				checkMapOS(t, tt, "Legacy Node", "未知系统")
				clickMapSetting(t, tt, "配置设备 · My Phone")
				peer := mapSettingsNodes(t, tt)
				checkMapSettings(t, peer, []string{"My Phone", "电脑", "Windows"}, []string{"手机", "类别", "系统"})
				if !slices.ContainsFunc(peer, func(n ui.AccessInfo) bool {
					return n.Role == ui.RoleImage && strings.HasPrefix(n.Name, "配对小猫：")
				}) {
					t.Fatal("paired device settings missing fingerprint avatar")
				}
				clickMapSetting(t, tt, "安全核对（设备指纹）")
				checkMapSettings(t, mapSettingsNodes(t, tt), []string{"完整指纹"}, nil)
				t.Run("computer", func(t *testing.T) { proof.Capture(t, tt) })
				clickMapSetting(t, tt, "关闭")
				// Delivery icons must follow DeviceInfo even when a name suggests a different device.
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-win", PeerID: "peer-win"}); ic != desktopkit.IconDesktop {
					t.Fatalf("peer-win delivery icon = %q, want desktop (must not guess from 'My Phone')", ic)
				}
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-phone", PeerID: "peer-phone"}); ic != desktopkit.IconPhone {
					t.Fatalf("peer-phone delivery icon = %q, want phone (must not guess from 'Workstation')", ic)
				}
				if _, ic, _, _ := d.history.TargetMeta(delivery.Target{TargetKind: engineapi.TargetDevice, TargetID: "peer-tablet", PeerID: "peer-tablet"}); ic != desktopkit.IconTablet {
					t.Fatalf("peer-tablet delivery icon = %q, want tablet", ic)
				}

				// 2. Legacy omitted device_info -> unknown fallback on its own card.
				clickMapSetting(t, tt, "配置设备 · Legacy Node")
				checkMapSettings(t, mapSettingsNodes(t, tt), []string{"未知设备", "未知系统"}, nil)
				clickMapSetting(t, tt, "关闭")

				// 3. Pending fingerprints distinguish coats in the image, label and full fingerprint.
				noDeviceInfo := []string{"类别", "系统", "电脑", "手机", "平板", "未知设备", "未知系统", "Windows", "Android", "iOS", "Linux", "macOS"}
				var coatImages [][]byte
				for _, coat := range coats {
					t.Run(coat.id, func(t *testing.T) {
						d.openPendingDevice(coat.id)
						tt.Frame()
						proof.Capture(t, tt)
						request := mapSettingsNodes(t, tt)
						checkMapSettings(t, request, []string{"新设备请求加入", coat.label}, noDeviceInfo)
						catName := "配对小猫：折耳 · 眯眼 · 直线嘴 · 短尾 · 无配饰 · " + coat.label
						var catBounds ui.Rect
						for _, node := range request {
							if node.Role == ui.RoleImage && node.Name == catName && node.Bounds.W > 50 {
								catBounds = node.Bounds
								break
							}
						}
						if catBounds.W == 0 {
							t.Fatalf("missing accessible pairing image %q", catName)
						}
						view := tt.Image()
						scale := float32(view.Bounds().Dx()) / 1120
						bounds := image.Rect(int(catBounds.X*scale), int(catBounds.Y*scale), int((catBounds.X+catBounds.W)*scale), int((catBounds.Y+catBounds.H)*scale))
						if bounds.Empty() || !bounds.In(view.Bounds()) {
							t.Fatalf("invalid pairing image bounds %v", bounds)
						}
						gray := image.NewGray(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
						draw.Draw(gray, gray.Bounds(), view, bounds.Min, draw.Src)
						for _, earlier := range coatImages {
							if bytes.Equal(earlier, gray.Pix) {
								t.Fatal("different coats rendered identical grayscale pixels")
							}
						}
						coatImages = append(coatImages, gray.Pix)
						clickMapSetting(t, tt, "完整指纹")
						zeroGroups, suffixGroups := 0, 0
						for _, node := range mapSettingsNodes(t, tt) {
							if node.Role != ui.RoleButton {
								continue
							}
							switch node.Name {
							case "0000":
								zeroGroups++
							case coat.suffix:
								suffixGroups++
							}
						}
						if zeroGroups != 7 || suffixGroups != 1 {
							t.Fatalf("expected seven clickable 0000 groups and one %s, got %d and %d", coat.suffix, zeroGroups, suffixGroups)
						}
					})
				}

				// 4. Channel settings leave the map mounted and omit peer identity.
				clickMapSetting(t, tt, "关闭")
				clickMapSetting(t, tt, "配置设备 · 微信输入法 · 个人组")
				channel := mapSettingsNodes(t, tt)
				checkMapSettings(t, channel, []string{"微信输入法 · 个人组", "收到时自动写入剪贴板"}, noDeviceInfo)
				if slices.ContainsFunc(channel, func(n ui.AccessInfo) bool {
					return strings.HasPrefix(n.Name, "配对小猫") || n.Name == "本机头像"
				}) {
					t.Fatal("external channel must not show a device avatar")
				}
				if local, ok := tt.AccessByRole(ui.RoleButton, "配置设备 · Local Desktop"); !ok || local.Offscreen {
					t.Fatal("the local device disappeared from the map")
				}
				clickMapSetting(t, tt, "关闭")

				// 5. Live "peers" SSE event upgrades Legacy Node with tablet/ios and updates UI in place.
				clickMapSetting(t, tt, "配置设备 · Legacy Node")
				mu.Lock()
				peers[4].DeviceInfo = &engineapi.DeviceInfo{Kind: engineapi.DeviceKindTablet, OS: engineapi.DeviceOSiOS}
				mu.Unlock()
				eventNotify <- api.Event{Kind: "peers", Peer: "peer-legacy", Time: time.Now().UnixMilli()}
				waitUI("live peer device_info update", func() bool {
					dev := d.live.deviceByID("peer-legacy")
					return dev != nil && dev.DeviceInfo != nil && dev.DeviceInfo.Kind == engineapi.DeviceKindTablet && dev.DeviceInfo.OS == engineapi.DeviceOSiOS
				})
				tt.Frame()
				checkMapOS(t, tt, "Legacy Node", "iOS")
				if row, ok := tt.AccessByRole(ui.RoleButton, "Legacy Node"); !ok || !row.Selected || !strings.HasPrefix(row.Description, "iOS · ") {
					t.Fatal("live update did not refresh the selected row in the device list")
				}
				checkMapSettings(t, mapSettingsNodes(t, tt), []string{"Legacy Node", "平板", "iOS"}, []string{"未知设备", "未知系统"})
			})
		}
	})

	t.Run("independent-demo-fixtures", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			for _, width := range []int{1120, 640} {
				t.Run(fmt.Sprintf("%s-%d", theme, width), func(t *testing.T) {
					desktop := &Desktop{d: newFixtureDesktop(t, "devices", theme)}
					desktop.d.setWorkspace("devices")
					tt := ui.NewTesterWith(desktop.View, float32(width), 760, ui.TesterOptions{Dark: theme == "dark"})
					t.Cleanup(tt.Close)
					tt.Frame()
					tt.Frame()
					t.Run("map", func(t *testing.T) { proof.Capture(t, tt) })
					checkMapOS(t, tt, "工作电脑", "Windows")
					checkMapOS(t, tt, "Linux 工作站", "Linux")
					checkMapOS(t, tt, "我的手机", "Android")
					checkMapOS(t, tt, "备机 Mac mini", "未知系统")
					checkMapDeviceList(t, tt, width == 640)
					clickMapSetting(t, tt, "配置设备 · MacBook Pro")
					checkMapSettings(t, mapSettingsNodes(t, tt), []string{"本机头像", "本机设备 ID"}, nil)
					proof.Capture(t, tt)
				})
			}
		}
	})
}
