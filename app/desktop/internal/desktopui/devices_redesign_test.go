package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestBatchPauseButtonVisibility(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", theme)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})

			// 0 authorized paths ("spare"): no batch pause button.
			d.peers.Select("spare")
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("0-path device must not show batch pause/resume button")
			}

			// 1 authorized path ("phone"): no batch pause button.
			d.peers.Select("phone")
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("1-path device must not show batch pause/resume button")
			}

			// 1 authorized + 1 pending path ("windows"): still only 1 authorized path -> no batch button.
			d.peers.Select("windows")
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("device with 1 authorized + 1 pending path must not show batch pause/resume button")
			}

			// 2 authorized paths ("linux"): must show batch pause button and toggle cleanly.
			d.peers.Select("linux")
			tt.Frame()
			if !tt.HasText("暂停全部路径") {
				t.Fatal("2-path device missing batch pause button")
			}
			if err := tt.Click("暂停全部路径"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("恢复全部路径") {
				t.Fatal("clicking batch pause did not switch to batch resume")
			}
		})
	}
}

func TestTrustedDevicePendingPathRejectUsesRemoveBinding(t *testing.T) {
	var mu sync.Mutex
	var calls []string

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := api.NewClient("/nonexistent-in-memory.sock")
	client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
		return historySendTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			calls = append(calls, r.Method+" "+r.URL.RequestURI())
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{}`)),
				Header:     make(http.Header),
			}, nil
		})
	})
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{
		ctx: ctx,

		client:  client,
		jobs:    make(chan func(context.Context) func(), 4),
		results: make(chan func(), 8),
	})})
	fixtureSession(d.live).Devices.Accept(api.Status{Peers: []api.PeerStatus{{ID: "trusted-1", Name: "Work PC", Revision: 5}}, Pending: []api.PendingPeer{
		{
			ID: "trusted-1", Name: "Work PC", Revision: 5,
			Paths: []engineapi.DeviceBinding{
				{ID: "b-auth", InstanceID: "builtin.tailcat", State: "authorized", Revision: 2},
				{ID: "b-pend", InstanceID: "e2e.work", State: "pending", Revision: 7},
			},
		},
		{
			ID: "brand-new", Name: "New Laptop", Revision: 1,
			Paths: []engineapi.DeviceBinding{
				{ID: "b-new", InstanceID: "builtin.tailcat", State: "pending", Revision: 1},
			},
		}}}, false)
	d.peers.Observe("")
	go fixtureSession(d.live).Work()

	drain := func(label string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case f := <-fixtureSession(d.live).Results:
				f()
			default:
			}
			if !d.live.Busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", label)
	}

	// 1. Rejecting pending path on trusted device MUST call DELETE /v1/bindings/b-pend?revision=7, NEVER Reject or Unpair.
	d.peers.DecidePairing(d.live.Devices.Review("trusted-1"), desktopmodel.RejectPairing, false, "")
	drain("reject pending path")

	mu.Lock()
	gotCalls := slices.Clone(calls)
	calls = nil
	mu.Unlock()
	if !slices.Equal(gotCalls, []string{"DELETE /v1/bindings/b-pend?revision=7"}) {
		t.Fatalf("trusted pending path reject calls = %v, want [DELETE /v1/bindings/b-pend?revision=7]", gotCalls)
	}

	// 2. Rejecting brand-new pending device MUST call POST /v1/pending/brand-new/reject.
	d.peers.DecidePairing(d.live.Devices.Review("brand-new"), desktopmodel.RejectPairing, false, "")
	drain("reject brand new")

	mu.Lock()
	gotCalls = slices.Clone(calls)
	mu.Unlock()
	if !slices.Equal(gotCalls, []string{"POST /v1/pending/brand-new/reject"}) {
		t.Fatalf("brand-new pending reject calls = %v, want [POST /v1/pending/brand-new/reject]", gotCalls)
	}
}

func TestDevicesPageInteractionsLightAndDark(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", theme)
			d.setWorkspace("devices")
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			tt.Frame()

			visibleDeviceControl(t, tt, ui.RoleTextField, "查找设备")
			if _, ok := tt.AccessByRole(ui.RoleButton, "批量设置"); ok {
				t.Fatal("device map still offers bulk editing")
			}
			for _, label := range []string{"待批准请求", "外部渠道", "可能认识", "同步渠道运行状态"} {
				visibleDeviceControl(t, tt, ui.RoleButton, label)
			}
			for _, row := range []struct {
				action, selected, detail string
			}{
				{"配置设备 · MacBook Pro", "MacBook Pro", "本机设备 ID"},
				{"配置设备 · Linux 工作站", "Linux 工作站", "安全核对（设备指纹）"},
				{"可能认识", "可能认识", "书房 iMac"},
				{"配置设备 · 书房 iMac", "", "发起连接"},
				{"配置设备 · 微信输入法 · 个人组", "微信输入法 · 个人组", "收到时自动写入剪贴板"},
				{"同步渠道运行状态", "同步渠道运行状态", "同步渠道管理"},
			} {
				if err := tt.Click(row.action); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图")
				if row.selected != "" && !selectedDeviceRow(tt, row.selected) {
					t.Fatalf("click %q did not select %q", row.action, row.selected)
				}
				if row.selected == "Linux 工作站" {
					visibleDeviceControl(t, tt, ui.RoleButton, row.detail)
				} else if !tt.HasText(row.detail) {
					t.Fatalf("click %q missing %q", row.action, row.detail)
				}
				if row.action == "可能认识" {
					if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open {
						t.Fatal("showing candidate devices opened settings")
					}
					continue
				}
				visibleDeviceControl(t, tt, ui.RoleGroup, "设备设置")
				if row.action != "同步渠道运行状态" {
					if err := tt.Click("关闭"); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open || row.selected != "" && selectedDeviceRow(tt, row.selected) {
						t.Fatalf("closing %q left the settings open or the device selected", row.action)
					}
				}
			}
			if !tt.HasText("关联设备：工作电脑 · Linux 工作站 · 我的手机") || !tt.HasText("外部渠道：微信输入法 · 个人组") {
				t.Fatalf("channel overview is missing related devices or channels: %v", tt.Texts())
			}
			if err := tt.Click("插件设置"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if d.page != "plugins" || !pluginRowSelected(tt, "跨网络同步") || !tt.HasText("同步策略") {
				t.Fatalf("channel card jump failed: page=%q", d.page)
			}

			// Return to devices and check global sync disabled warning + one-click re-enable.
			d.setWorkspace("devices")
			d.live.Settings.View().Config.Sync.Enabled = false
			d.publishView()
			tt.Frame()
			if !tt.HasText("全局同步已关闭") || !tt.HasText("开启同步") {
				t.Fatal("missing global sync disabled banner")
			}
			if err := tt.Click("开启同步"); err != nil {
				t.Fatal(err)
			}
			proof.WaitView(t, tt, func() bool { return fixtureSession(d.live).Settings.Current().Config.Sync.Enabled && !d.live.Busy })
			if !fixtureSession(d.live).Settings.Current().Config.Sync.Enabled {
				t.Fatal("one-click 开启同步 did not re-enable global sync")
			}

			// External channel inspector renders without fingerprint.
			d.peers.Select("channel:ch-wx")
			tt.Frame()
			if !tt.HasText("外部渠道") || !tt.HasText("收到时自动写入剪贴板") {
				t.Fatal("external channel inspector missing expected controls")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "安全核对（设备指纹）"); ok {
				t.Fatal("external channel must not expose a device fingerprint")
			}

			// Freeze service refreshes while simulating zero running pairing channels.
			d.live.Events.Close()
			for i := range d.live.Devices.Pairing.Channels {
				d.live.Devices.Pairing.Channels[i].State = "disabled"
			}
			if err := tt.Click("添加设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("附近的设备") {
				t.Fatal("nearby pairing sheet should remain available without peer plugins")
			}
			if err := tt.Click("显示本机配对码"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("没有正在运行的可配对同步渠道") || !tt.HasText("前往插件设置") {
				t.Fatal("zero-channel pairing sheet did not show ContentUnavailable guidance")
			}
			if err := tt.Click("前往插件设置"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if d.page != "plugins" || d.peers.SheetOpen() {
				t.Fatalf("zero-channel CTA did not navigate to plugins: page=%q sheet=%v", d.page, d.peers.SheetOpen())
			}
		})
	}
}

func TestLiveErrorMessageMappingAndI18n(t *testing.T) {
	raw, err := os.ReadFile("../i18n/locales.json")
	if err != nil {
		t.Fatal(err)
	}
	var locales map[string]map[string]string
	if err := json.Unmarshal(raw, &locales); err != nil {
		t.Fatal(err)
	}

	reasons := []string{
		"invalid", "incomplete", "expired", "rate-limited",
		"unsupported", "unavailable", "identity_mismatch", "timeout", "conflict",
	}
	seen := map[string]bool{}
	for _, reason := range reasons {
		msg := fixtureErrorMessage(&api.Error{Reason: reason, Message: "raw"})
		if strings.TrimSpace(msg) == "" {
			t.Fatalf("empty message for reason %q", reason)
		}
		if seen[msg] {
			t.Fatalf("duplicate message %q for reason %q", msg, reason)
		}
		seen[msg] = true
		if locales[msg] == nil {
			t.Fatalf("error message for %q missing from locales.json: %s", reason, msg)
		}
	}
}

func TestDevicesEscapeReturnsToPreviousLayer(t *testing.T) {
	t.Run("activity rail entry without focus returns to history", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		if err := tt.Click("设备"); err != nil {
			t.Fatal(err)
		}
		if d.page != "devices" {
			t.Fatalf("page = %q, want devices", d.page)
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("Escape after entering devices did not return to history: page=%q", d.page)
		}
	})

	t.Run("keyboard shortcut entry returns to history", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		tt.Key(ui.Cmd, ui.Key2)
		if d.page != "devices" {
			t.Fatalf("Cmd+2 page = %q, want devices", d.page)
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("Escape after Cmd+2 did not return to history: page=%q", d.page)
		}
	})

	for _, width := range []float32{640, 1120} {
		t.Run(fmt.Sprintf("close settings then leave the map %g", width), func(t *testing.T) {
			d := newFixtureDesktop(t, "history", "light")
			tt := ui.NewTester(func() { d.view() }, width, 760)
			t.Cleanup(tt.Close)
			if err := tt.Click("设备"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click("配置设备 · Linux 工作站"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleButton, "安全核对（设备指纹）"); !ok || !tt.HasText("Linux 工作站") {
				t.Fatal("clicking the card did not open Linux settings")
			}
			tt.Key(0, ui.KeyEscape)
			if _, ok := tt.AccessByRole(ui.RoleRegion, "连接地图"); !ok || d.page != "devices" || selectedDeviceRow(tt, "Linux 工作站") {
				t.Fatalf("first Escape did not restore the map: page=%q", d.page)
			}
			if _, ok := tt.AccessByRole(ui.RoleGroup, "设备设置"); ok {
				t.Fatal("first Escape left device settings visible")
			}
			tt.Key(0, ui.KeyEscape)
			if d.page != "history" {
				t.Fatalf("second Escape from the map: page=%q, want history", d.page)
			}
		})
	}

	t.Run("inline rename cancels before leaving devices", func(t *testing.T) {
		d := newFixtureDesktop(t, "devices", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		d.peers.Select("linux")
		tt.Frame()
		if err := tt.Click("重命名"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("保存") {
			t.Fatal("rename did not open")
		}
		// Escape while input is focused cancels rename only.
		tt.Key(0, ui.KeyEscape)
		if tt.HasText("保存") || d.page != "devices" || !selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatalf("Escape with focused rename input: renaming=%v page=%q", tt.HasText("保存"), d.page)
		}
		// Reopen rename and move focus away from input; Escape still cancels rename only.
		if err := tt.Click("重命名"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyTab) // focus moves off the text input
		tt.Key(0, ui.KeyEscape)
		if tt.HasText("保存") || d.page != "devices" || !selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatalf("Escape with unfocused rename box: renaming=%v page=%q", tt.HasText("保存"), d.page)
		}
		tt.Key(0, ui.KeyEscape)
		if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open || d.page != "devices" || selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatal("Escape after cancelling rename should first close settings")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("Escape after closing rename: page=%q, want history", d.page)
		}
	})

	t.Run("path menu and dialogs dismiss before leaving devices", func(t *testing.T) {
		d := newFixtureDesktop(t, "devices", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		d.peers.Select("linux")
		tt.Frame()

		// Path overflow menu
		if err := tt.Click("更多操作"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("移除此路径") {
			t.Fatal("path menu did not open")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "devices" || !selectedDeviceRow(tt, "Linux 工作站") || tt.HasText("移除此路径") {
			t.Fatalf("Escape with menu open: page=%q menuOpen=%v", d.page, tt.HasText("移除此路径"))
		}

		// Confirm dialog
		if err := tt.Click("移除设备"); err != nil {
			t.Fatal(err)
		}
		if d.confirm == nil {
			t.Fatal("confirm dialog did not open")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "devices" || d.confirm != nil || !selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatalf("Escape with confirm dialog open: page=%q confirmOpen=%t", d.page, d.confirm != nil)
		}

		// Pairing sheet
		if err := tt.Click("添加设备"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(350 * time.Millisecond)
		if !d.peers.SheetOpen() {
			t.Fatal("pairing sheet did not open")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(350 * time.Millisecond)
		if d.page != "devices" || d.peers.SheetOpen() || !selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatalf("Escape with pairing sheet open: page=%q sheet=%v", d.page, d.peers.SheetOpen())
		}

		tt.Key(0, ui.KeyEscape)
		if _, open := tt.AccessByRole(ui.RoleGroup, "设备设置"); open || d.page != "devices" || selectedDeviceRow(tt, "Linux 工作站") {
			t.Fatal("Escape after the pairing sheet should close the underlying settings")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("final Escape did not return to history: page=%q", d.page)
		}
	})
}

func TestDevicesPendingQueueApprovalAndEmptyState(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Status.Pending = data.Status.Pending[1:]
	d := openFixtureDesktop(t, "devices", data).d
	request := d.live.Devices.Reviews()[0]
	tt := mapTestView(t, d, 1120, 760)
	if err := tt.Click("待批准请求"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !selectedDeviceRow(tt, "待批准请求") || !tt.HasText(request.Name) || !tt.HasText("新设备请求加入") {
		t.Fatal("pending queue did not show the request")
	}
	if err := tt.Click("确认并连接"); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, tt, func() bool { return len(d.live.Devices.Reviews()) == 0 && !d.live.Busy })
	if len(d.live.Devices.Reviews()) != 0 || !selectedDeviceRow(tt, request.Name) || d.live.deviceByID(request.ID) == nil {
		t.Fatalf("approval did not select the newly trusted device: pending=%d", len(d.live.Devices.Reviews()))
	}
	visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图")
	visibleDeviceControl(t, tt, ui.RoleButton, "安全核对（设备指纹）")
	if err := tt.Click("待批准请求"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !selectedDeviceRow(tt, "待批准请求") || !tt.HasText("暂无待批准请求") || tt.HasText("接受") {
		t.Fatal("zero pending requests did not open the empty queue")
	}
}

func visibleDeviceControl(t *testing.T, tt *ui.Tester, role ui.AccessRole, label string) ui.Rect {
	t.Helper()
	control, ok := tt.AccessByRole(role, label)
	if !ok || control.Offscreen || control.Bounds.W <= 0 || control.Bounds.H <= 0 {
		t.Fatalf("missing visible control %q: %+v", label, control)
	}
	return control.Bounds
}

func TestDevicesMapUsesRemainingWorkspaceWidth(t *testing.T) {
	chrome := desktopkit.DefaultShellChrome()
	for _, width := range []int{640, 1540} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", "light")
			d.peers.Candidates(nil)
			tt := mapTestView(t, d, width, 760)
			visibleDeviceControl(t, tt, ui.RoleButton, "切换侧栏")
			wantX := chrome.ActivityRailWidth
			if width >= desktopkit.SidebarOverlayWidth {
				wantX += chrome.SidebarWidth
			}
			stage := visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图")
			if stage.X != wantX || stage.X+stage.W != float32(width) {
				t.Fatalf("map bounds = %+v, want X=%g Right=%d", stage, wantX, width)
			}
			const home = "配置设备 · MacBook Pro"
			const peer = "配置设备 · Linux 工作站"
			localBefore := visibleDeviceControl(t, tt, ui.RoleButton, home)
			peerBefore := visibleDeviceControl(t, tt, ui.RoleButton, peer)
			if !localBefore.Contains(stage.Center()) || !stage.Contains(peerBefore.Center()) {
				t.Fatalf("device cards misplaced: home=%v peer=%v map=%v", localBefore, peerBefore, stage)
			}
			if width < desktopkit.SidebarOverlayWidth {
				if err := tt.Click("切换侧栏"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(400 * time.Millisecond)
			}
			localRow := visibleDeviceControl(t, tt, ui.RoleButton, "MacBook Pro")
			peerRow := visibleDeviceControl(t, tt, ui.RoleButton, "Linux 工作站")
			if localRow.X != peerRow.X || localRow.W != peerRow.W || localRow.Y >= peerRow.Y {
				t.Fatalf("device rows are not in a vertical list: local=%+v peer=%+v", localRow, peerRow)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "可能认识"); ok {
				t.Fatal("empty discovery layer is visible")
			}
			if err := tt.Click("Linux 工作站"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(400 * time.Millisecond)
			if d.sidebarHidden != (width < desktopkit.SidebarOverlayWidth) || !tt.HasText("Linux 工作站") || !d.sidebarHidden && !selectedDeviceRow(tt, "Linux 工作站") {
				t.Fatalf("sidebar did not select Linux or collapse at width %d, hidden=%v", width, d.sidebarHidden)
			}
			visibleDeviceControl(t, tt, ui.RoleButton, "安全核对（设备指纹）")
			if err := tt.Click("关闭"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(home); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleRegion, "设备详情"); ok {
				t.Fatal("the local card opened a separate details page")
			}
			if visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图") != stage ||
				visibleDeviceControl(t, tt, ui.RoleButton, home) != localBefore ||
				visibleDeviceControl(t, tt, ui.RoleButton, peer) != peerBefore {
				t.Fatal("opening local settings moved the map or its cards")
			}
			settings := visibleDeviceControl(t, tt, ui.RoleGroup, "设备设置")
			if !tt.HasText("端到端加密") {
				t.Fatal("local settings do not indicate end-to-end encryption")
			}
			copyID := visibleDeviceControl(t, tt, ui.RoleButton, "复制")
			if settings.X < stage.X || settings.Y < stage.Y || settings.X+settings.W > stage.X+stage.W || settings.Y+settings.H > stage.Y+stage.H {
				t.Fatalf("local settings overflow the map: settings=%v map=%v", settings, stage)
			}
			if !settings.Contains(copyID.Center()) || copyID.X+copyID.W > settings.X+settings.W || copyID.Y+copyID.H > settings.Y+settings.H {
				t.Fatalf("local device ID copy button clipped: settings=%v copy=%v", settings, copyID)
			}
		})
	}
}

func TestDevicesMapMatchesWorkspaceSidebarGrid(t *testing.T) {
	chrome := desktopkit.DefaultShellChrome()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			history := visibleDeviceControl(t, tt, ui.RoleListItem, "全部项目, 22")
			if history.X != chrome.ActivityRailWidth+12 || history.X+history.W != chrome.ActivityRailWidth+chrome.SidebarWidth-12 {
				t.Fatalf("unexpected history sidebar grid: %v", history)
			}

			if err := tt.Click("设备"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(400 * time.Millisecond)
			stage := visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图")
			if stage.X != chrome.ActivityRailWidth+chrome.SidebarWidth || stage.X+stage.W != 1120 {
				t.Fatalf("device map does not align with the standard sidebar: %v", stage)
			}
			visibleDeviceControl(t, tt, ui.RoleNavigation, "设备管理")
			for _, label := range []string{"MacBook Pro", "Linux 工作站", "微信输入法 · 个人组"} {
				row := visibleDeviceControl(t, tt, ui.RoleButton, label)
				if row.X != history.X || row.W != history.W {
					t.Errorf("device sidebar grid for %q = %v, want same X and width as history %v", label, row, history)
				}
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				visibleDeviceControl(t, tt, ui.RoleGroup, "设备设置")
				if !selectedDeviceRow(tt, label) || visibleDeviceControl(t, tt, ui.RoleRegion, "连接地图") != stage {
					t.Fatalf("selecting %q did not open settings on the same map", label)
				}
			}

			if err := tt.Click("设置"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(400 * time.Millisecond)
			settings := visibleDeviceControl(t, tt, ui.RoleListItem, "通用")
			if settings.X != history.X || settings.W != history.W {
				t.Fatalf("device map changed the next sidebar grid: history=%v settings=%v", history, settings)
			}
		})
	}
}

func TestBindingPolicyPlanAInteractionsAndLivePayload(t *testing.T) {
	t.Run("demo plan A presets, per-type directions, upper ceiling and reset", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			t.Run(theme, func(t *testing.T) {
				data := fixtures.Desktop(theme)
				data.Config.Sync.Files = true
				for i := range data.Status.Peers {
					if data.Status.Peers[i].ID == "phone" {
						data.Status.Peers[i].Bindings[0].SyncEnabled = true
					}
				}
				d := openFixtureDesktop(t, "devices", data).d
				d.peers.Select("phone")
				tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
				tt.Frame()

				checkPresets := func(selected string) {
					t.Helper()
					for _, label := range []string{"全部双向", "仅发送", "仅接收", "不同步"} {
						control, ok := tt.AccessByRole(ui.RoleButton, label)
						if !ok || control.Offscreen || control.Selected != (selected == label) {
							t.Fatalf("preset %q: visible=%t selected=%t, want %q selected", label, ok && !control.Offscreen, control.Selected, selected)
						}
					}
				}
				checkPresets("全部双向")
				const disclosure = "展开或收起同步策略 跨网络同步"
				if _, ok := tt.AccessByRole(ui.RoleButton, "文本：仅发"); ok {
					t.Fatal("per-type controls must start collapsed")
				}
				if err := tt.Click(disclosure); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				for _, label := range []string{"快捷模式", "本机 → 对端", "对端 → 本机"} {
					if tt.HasText(label) {
						t.Fatalf("redundant policy label %q is visible", label)
					}
				}

				// Click per-type controls: Text -> 仅发, Images -> 仅收, Files -> 关闭.
				if err := tt.Click("文本：仅发"); err != nil {
					t.Fatal(err)
				}
				settleFixtureHistory(t, tt, d)
				if err := tt.Click("图片：仅收"); err != nil {
					t.Fatal(err)
				}
				settleFixtureHistory(t, tt, d)
				if err := tt.Click("文件：关闭"); err != nil {
					t.Fatal(err)
				}
				settleFixtureHistory(t, tt, d)
				tt.Frame()

				dev, _ := d.live.Devices.Peer("phone")
				want := engineapi.BindingSyncPolicy{
					Text:   engineapi.SyncDirectionSendOnly,
					Images: engineapi.SyncDirectionReceiveOnly,
					Files:  engineapi.SyncDirectionDisabled,
				}
				if dev.Bindings[0].Policy.Normalized() != want {
					t.Fatalf("policy = %+v, want %+v", dev.Bindings[0].Policy.Normalized(), want)
				}
				if !tt.HasText("自定义") {
					t.Fatal("customized badge not shown")
				}

				// Upper-layer channel ceiling locks Files when channel disables files.
				for i := range d.live.Devices.Pairing.Channels {
					if d.live.Devices.Pairing.Channels[i].ID == "builtin.tailcat" {
						d.live.Devices.Pairing.Channels[i].NoFiles = true
					}
				}
				d.publishView()
				tt.Frame()
				if !tt.HasText("渠道已关闭") {
					t.Fatal("upper-layer channel lock badge not shown")
				}
				for i := range d.live.Devices.Pairing.Channels {
					if d.live.Devices.Pairing.Channels[i].ID == "builtin.tailcat" {
						d.live.Devices.Pairing.Channels[i].NoFiles = false
					}
				}
				d.publishView()
				tt.Frame()

				// Both the custom summary and presets remain available when collapsed.
				if err := tt.Click(disclosure); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if _, ok := tt.AccessByRole(ui.RoleButton, "文本：仅发"); ok || !tt.HasText("自定义") {
					t.Fatal("collapsing the path should leave just the custom summary and presets")
				}
				checkPresets("")
				if err := tt.Click("仅发送"); err != nil {
					t.Fatal(err)
				}
				settleFixtureHistory(t, tt, d)
				tt.Frame()
				wantSend := engineapi.BindingSyncPolicy{
					Text:   engineapi.SyncDirectionSendOnly,
					Images: engineapi.SyncDirectionSendOnly,
					Files:  engineapi.SyncDirectionSendOnly,
				}
				dev, _ = d.live.Devices.Peer("phone")
				if dev.Bindings[0].Policy.Normalized() != wantSend {
					t.Fatalf("after 仅发送 preset: %+v, want %+v", dev.Bindings[0].Policy.Normalized(), wantSend)
				}
				checkPresets("仅发送")
			})
		}
	})

	t.Run("live policy update sends PATCH /v1/bindings with policy payload", func(t *testing.T) {
		var mu sync.Mutex
		var gotMethod, gotURI, gotBody string

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client := api.NewClient("/nonexistent-in-memory.sock")
		client.WrapTransport(func(_ http.RoundTripper) http.RoundTripper {
			return historySendTransport(func(r *http.Request) (*http.Response, error) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				gotMethod = r.Method
				gotURI = r.URL.RequestURI()
				gotBody = string(raw)
				mu.Unlock()
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewBufferString(`{}`)),
					Header:     make(http.Header),
				}, nil
			})
		})
		d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{
			ctx: ctx,

			client:  client,
			jobs:    make(chan func(context.Context) func(), 4),
			results: make(chan func(), 8),
		}),
		})
		go fixtureSession(d.live).Work()

		pol := engineapi.BindingSyncPolicy{
			Text:   engineapi.SyncDirectionBidirectional,
			Images: engineapi.SyncDirectionSendOnly,
			Files:  engineapi.SyncDirectionDisabled,
		}
		d.writeDevice(deviceFields, d.live.Devices.EditBinding("b-42", 7, nil, &pol), "同步策略已保存", nil)

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case f := <-fixtureSession(d.live).Results:
				f()
			default:
			}
			if !d.live.Busy {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		mu.Lock()
		defer mu.Unlock()
		if gotMethod != http.MethodPatch || gotURI != "/v1/bindings/b-42" {
			t.Fatalf("request = %s %s, want PATCH /v1/bindings/b-42", gotMethod, gotURI)
		}
		var edit api.BindingEdit
		if err := json.Unmarshal([]byte(gotBody), &edit); err != nil {
			t.Fatalf("invalid json %q: %v", gotBody, err)
		}
		if edit.Revision != 7 || edit.Enabled != nil || edit.Policy == nil || *edit.Policy != pol {
			t.Fatalf("payload = %+v, want rev=7 enabled=nil policy=%+v", edit, pol)
		}
	})
}
