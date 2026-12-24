package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestFormatSeenSecondsVsLastActiveMs(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 21, 15, 30, 0, 0, loc)

	if got := formatSeen(0); got != "" {
		t.Fatalf("formatSeen(0) = %q, want empty", got)
	}
	if got := formatLastActiveMs(0); got != "" {
		t.Fatalf("formatLastActiveMs(0) = %q, want empty", got)
	}

	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"just now", now.Add(-20 * time.Second), "刚刚"},
		{"minutes ago", now.Add(-12 * time.Minute), "12 分钟前"},
		{"earlier today", time.Date(2026, 11, 21, 9, 5, 0, 0, loc), "今天 09:05"},
		{"yesterday", time.Date(2026, 11, 20, 18, 2, 0, 0, loc), "昨天 18:02"},
		{"older", time.Date(2026, 11, 10, 8, 15, 0, 0, loc), "2026-11-10 08:15"},
	}
	for _, tc := range cases {
		if got := formatRelativeAt(tc.at, now); got != tc.want {
			t.Errorf("%s: formatRelativeAt = %q, want %q", tc.name, got, tc.want)
		}
	}

	// Verify seconds vs milliseconds units never produce 1970 dates.
	sec := time.Now().Add(-5 * time.Minute).Unix()
	if got := formatSeen(sec); got != "5 分钟前" && got != "4 分钟前" && got != "6 分钟前" {
		t.Fatalf("formatSeen(Unix seconds) = %q, want ~5 分钟前 (must not treat seconds as ms)", got)
	}
	ms := time.Now().Add(-5 * time.Minute).UnixMilli()
	if got := formatLastActiveMs(ms); got != "5 分钟前" && got != "4 分钟前" && got != "6 分钟前" {
		t.Fatalf("formatLastActiveMs(Unix ms) = %q, want ~5 分钟前", got)
	}
}

func TestDeviceAggregateStatus(t *testing.T) {
	d := fixtureView(&viewState{language: "zh-CN", live: fixtureBinding(&fixtureOptions{})})
	cases := []struct {
		name   string
		dev    device
		text   string
		tone   desktopkit.StatusTone
		online bool
	}{
		{
			name:   "local",
			dev:    device{id: "local", name: "MacBook"},
			text:   "本机",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name:   "no paths",
			dev:    device{id: "spare", name: "备机"},
			text:   "无路径",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "only pending path counts as no authorized path",
			dev: device{id: "p", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "pending", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "无路径",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "all paused",
			dev: device{id: "phone", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: false, connection: "connected"},
			}},
			text:   "已暂停",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
		{
			name: "partial online 1/2",
			dev: device{id: "linux", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "connected"},
				{id: "b2", instanceID: "e2e.work", state: "authorized", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "在线 · 1/2",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name: "all online 2/2",
			dev: device{id: "linux2", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "connected"},
				{id: "b2", instanceID: "e2e.work", state: "authorized", syncEnabled: true, connection: "connected"},
			}},
			text:   "在线",
			tone:   desktopkit.StatusPositive,
			online: true,
		},
		{
			name: "offline",
			dev: device{id: "win", bindings: []deviceBinding{
				{id: "b1", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, connection: "disconnected"},
			}},
			text:   "离线",
			tone:   desktopkit.StatusNeutral,
			online: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, tone, online := d.deviceAggregateStatus(tc.dev)
			if text != tc.text || tone != tc.tone || online != tc.online {
				t.Fatalf("got (%q, %v, %v), want (%q, %v, %v)", text, tone, online, tc.text, tc.tone, tc.online)
			}
		})
	}
}

func TestBatchPauseButtonVisibility(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", theme)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})

			// 0 authorized paths ("spare"): no batch pause button.
			d.deviceList.Value = "spare"
			d.publishView()
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("0-path device must not show batch pause/resume button")
			}

			// 1 authorized path ("phone"): no batch pause button.
			d.deviceList.Value = "phone"
			d.publishView()
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("1-path device must not show batch pause/resume button")
			}

			// 1 authorized + 1 pending path ("windows"): still only 1 authorized path -> no batch button.
			d.deviceList.Value = "windows"
			d.publishView()
			tt.Frame()
			if tt.HasText("暂停全部路径") || tt.HasText("恢复全部路径") {
				t.Fatal("device with 1 authorized + 1 pending path must not show batch pause/resume button")
			}

			// 2 authorized paths ("linux"): must show batch pause button and toggle cleanly.
			d.deviceList.Value = "linux"
			d.publishView()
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

func TestPreciseInlineApprovalFiltering(t *testing.T) {
	d := fixtureView(&viewState{live: fixtureBinding(&fixtureOptions{}), deviceTask: "invite"})
	status := api.Status{Pending: []api.PendingPeer{
		{ID: "old-peer", Name: "Old", Revision: 3, ByCode: true, Paths: []engineapi.DeviceBinding{{ID: "b0", InstanceID: "e2e.work", State: "pending"}}},
	}}
	fixtureSession(d.live).Devices.Accept(status, false)
	d.projectPending()
	d.live.Devices.OpenPairing("e2e.work", []string{"e2e.work"})
	// Pre-existing pending request must NOT hijack the pairing sheet.
	if got := d.matchingInlinePending(); got != nil {
		t.Fatalf("pre-existing pending hijacked inline approval: %+v", got)
	}

	// Unrelated new pending on a different backend (not byCode) must NOT hijack either.
	status.Pending = append(status.Pending, api.PendingPeer{
		ID: "other-be", Name: "Other", Revision: 1, ByCode: false,
		Paths: []engineapi.DeviceBinding{{ID: "b1", InstanceID: "builtin.tailcat", State: "pending"}},
	})
	fixtureSession(d.live).Devices.Accept(status, false)
	d.projectPending()
	if got := d.matchingInlinePending(); got != nil {
		t.Fatalf("different-backend pending hijacked inline approval: %+v", got)
	}

	// New pending matching active pairing backend MUST match.
	status.Pending = append(status.Pending, api.PendingPeer{
		ID: "new-peer", Name: "New", Revision: 1, ByCode: false,
		Paths: []engineapi.DeviceBinding{{ID: "b2", InstanceID: "e2e.work", State: "pending"}},
	})
	fixtureSession(d.live).Devices.Accept(status, false)
	d.projectPending()
	got := d.matchingInlinePending()
	if got == nil || got.id != "new-peer" {
		t.Fatalf("expected new-peer match, got %+v", got)
	}

	// When waiting on join.ID, ONLY join.ID matches.
	d.deviceTask = "wait"
	d.live.Devices.Pairing.Join = &devmodel.Join{ID: "other-be"}
	got = d.matchingInlinePending()
	if got == nil || got.id != "other-be" {
		t.Fatalf("wait mode expected join.ID match (other-be), got %+v", got)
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
	d := fixtureView(&viewState{devices: []device{
		{id: "local", name: "Local"},
		{id: "trusted-1", name: "Work PC", revision: 5, bindings: []deviceBinding{
			{id: "b-auth", instanceID: "builtin.tailcat", state: "authorized", syncEnabled: true, revision: 2},
			{id: "b-pend", instanceID: "e2e.work", state: "pending", syncEnabled: true, revision: 7},
		}},
	},
		live: fixtureBinding(&fixtureOptions{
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
	d.projectPending()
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
			if !d.live.busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", label)
	}

	// 1. Rejecting pending path on trusted device MUST call DELETE /v1/bindings/b-pend?revision=7, NEVER Reject or Unpair.
	d.decidePairing(d.live.Devices.Review("trusted-1"), desktopmodel.RejectPairing, false, "")
	drain("reject pending path")

	mu.Lock()
	gotCalls := slices.Clone(calls)
	calls = nil
	mu.Unlock()
	if !slices.Equal(gotCalls, []string{"DELETE /v1/bindings/b-pend?revision=7"}) {
		t.Fatalf("trusted pending path reject calls = %v, want [DELETE /v1/bindings/b-pend?revision=7]", gotCalls)
	}

	// 2. Rejecting brand-new pending device MUST call POST /v1/pending/brand-new/reject.
	d.decidePairing(d.live.Devices.Review("brand-new"), desktopmodel.RejectPairing, false, "")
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
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})

			for _, label := range []string{"待批准请求", "我的设备", "外部渠道", "可能认识", "同步渠道运行状态"} {
				if !tt.HasText(label) {
					t.Fatalf("missing device sidebar label %q", label)
				}
			}
			for _, row := range []struct {
				name, id, detail string
			}{
				{"MacBook Pro", "local", "本机设备 ID"},
				{"Linux 工作站", "linux", "安全核对（设备指纹）"},
				{"书房 iMac", "candidate:c1", "发起连接"},
				{"微信输入法 · 个人组", "channel:ch-wx", "收到时自动写入剪贴板"},
				{"同步渠道运行状态", channelsOverview, "同步渠道管理"},
			} {
				if err := tt.Click(row.name); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if d.deviceList.Value != row.id || !tt.HasText(row.detail) {
					t.Fatalf("click %q selected %q, missing detail %q", row.name, d.deviceList.Value, row.detail)
				}
			}
			if !tt.HasText("关联设备：工作电脑 · Linux 工作站 · 我的手机") || !tt.HasText("外部渠道：微信输入法 · 个人组") {
				t.Fatalf("channel overview is missing related devices or channels: %v", tt.Texts())
			}
			if err := tt.Click("插件设置"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if d.page != "plugins" || d.pluginSettings.id != "builtin.tailcat" {
				t.Fatalf("channel card jump failed: page=%q plugin=%q", d.page, d.pluginSettings.id)
			}

			// Return to devices and check global sync disabled warning + one-click re-enable.
			d.page = "devices"
			d.live.Settings.View().Config.Sync.Enabled = false
			d.publishView()
			tt.Frame()
			if !tt.HasText("全局同步已关闭") || !tt.HasText("开启同步") {
				t.Fatal("missing global sync disabled banner")
			}
			if err := tt.Click("开启同步"); err != nil {
				t.Fatal(err)
			}
			waitFixtureView(t, tt, func() bool { return fixtureSession(d.live).Settings.Current().Config.Sync.Enabled && !d.live.busy })
			if !fixtureSession(d.live).Settings.Current().Config.Sync.Enabled {
				t.Fatal("one-click 开启同步 did not re-enable global sync")
			}

			// External channel inspector renders without fingerprint.
			d.deviceList.Value = "channel:ch-wx"
			d.publishView()
			tt.Frame()
			if !tt.HasText("外部渠道") || !tt.HasText("收到时自动写入剪贴板") {
				t.Fatal("external channel inspector missing expected controls")
			}

			// Freeze service refreshes while simulating zero running pairing channels.
			d.live.Events.Close()
			for i := range d.syncChannels {
				d.syncChannels[i].State = "disabled"
			}
			d.openPairingSheet("", "")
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
			if d.page != "plugins" || d.deviceTask != "" {
				t.Fatalf("zero-channel CTA did not navigate to plugins: page=%q task=%q", d.page, d.deviceTask)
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
	t.Run("sidebar entry without focus returns to history", func(t *testing.T) {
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

	t.Run("wide layout after selecting device card returns to history and clears detail flag", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		if err := tt.Click("设备"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("Linux 工作站"); err != nil {
			t.Fatal(err)
		}
		if !d.deviceDetailOpen || d.deviceList.Value != "linux" {
			t.Fatalf("clicking card did not select linux: detail=%v val=%q", d.deviceDetailOpen, d.deviceList.Value)
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" || d.deviceDetailOpen {
			t.Fatalf("Escape in wide devices page: page=%q detail=%v, want history/false", d.page, d.deviceDetailOpen)
		}
	})

	t.Run("single pane pops detail then returns to history", func(t *testing.T) {
		d := newFixtureDesktop(t, "devices", "light")
		tt := ui.NewTester(func() { d.view() }, 640, 760)
		if err := tt.Click("Linux 工作站"); err != nil {
			t.Fatal(err)
		}
		if !d.deviceDetailOpen {
			t.Fatal("single-pane card click did not open detail")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "devices" || d.deviceDetailOpen {
			t.Fatalf("first Escape in single-pane detail: page=%q detail=%v, want devices/false", d.page, d.deviceDetailOpen)
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("second Escape in single-pane overview: page=%q, want history", d.page)
		}
	})

	t.Run("inline rename cancels before leaving devices", func(t *testing.T) {
		d := newFixtureDesktop(t, "devices", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		d.deviceList.Value = "linux"
		d.publishView()
		tt.Frame()
		if err := tt.Click("重命名"); err != nil {
			t.Fatal(err)
		}
		if !d.renaming {
			t.Fatal("rename did not open")
		}
		// Escape while input is focused cancels rename only.
		tt.Key(0, ui.KeyEscape)
		if d.renaming || d.page != "devices" {
			t.Fatalf("Escape with focused rename input: renaming=%v page=%q", d.renaming, d.page)
		}
		// Reopen rename and move focus away from input; Escape still cancels rename only.
		if err := tt.Click("重命名"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyTab) // focus moves off the text input
		tt.Key(0, ui.KeyEscape)
		if d.renaming || d.page != "devices" {
			t.Fatalf("Escape with unfocused rename box: renaming=%v page=%q", d.renaming, d.page)
		}
		// Subsequent Escape leaves devices page.
		tt.Key(0, ui.KeyEscape)
		if d.page != "history" {
			t.Fatalf("Escape after closing rename: page=%q, want history", d.page)
		}
	})

	t.Run("path menu and dialogs dismiss before leaving devices", func(t *testing.T) {
		d := newFixtureDesktop(t, "devices", "light")
		tt := ui.NewTester(func() { d.view() }, 1120, 760)
		d.deviceList.Value = "linux"
		d.publishView()
		tt.Frame()

		// Path overflow menu
		if err := tt.Click("更多操作"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("移除此路径") {
			t.Fatal("path menu did not open")
		}
		tt.Key(0, ui.KeyEscape)
		if d.page != "devices" || tt.HasText("移除此路径") {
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
		if d.page != "devices" || d.confirm != nil {
			t.Fatalf("Escape with confirm dialog open: page=%q confirmOpen=%t", d.page, d.confirm != nil)
		}

		// Pairing sheet
		if err := tt.Click("添加设备"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(350 * time.Millisecond)
		if d.deviceTask == "" {
			t.Fatal("pairing sheet did not open")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(350 * time.Millisecond)
		if d.page != "devices" || d.deviceTask != "" {
			t.Fatalf("Escape with pairing sheet open: page=%q task=%q", d.page, d.deviceTask)
		}

		// Now Escape leaves devices page cleanly.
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
	request := d.pending[0]
	tt := ui.NewTester(func() { d.view() }, 1120, 760)
	if err := tt.Click("待批准请求"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceList.Value != pendingQueue || !tt.HasText(request.name) || !tt.HasText("新设备请求加入") {
		t.Fatalf("pending queue did not show the request: selection=%q", d.deviceList.Value)
	}
	if err := tt.Click("确认并连接"); err != nil {
		t.Fatal(err)
	}
	waitFixtureView(t, tt, func() bool { return len(d.pending) == 0 && !d.live.busy })
	if len(d.pending) != 0 || d.deviceList.Value != request.id || d.deviceByID(d.deviceList.Value) == nil {
		t.Fatalf("approval did not select the newly trusted device: selection=%q pending=%d", d.deviceList.Value, len(d.pending))
	}
	if !tt.HasText("安全核对（设备指纹）") {
		t.Fatal("trusted detail is missing after approval")
	}
	if err := tt.Click("待批准请求"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.deviceList.Value != pendingQueue || !tt.HasText("暂无待批准请求") || tt.HasText("接受") {
		t.Fatal("zero pending requests did not open the empty queue")
	}
}

func TestDevicesSidebarRowsAndWorkspaceWidth(t *testing.T) {
	for _, width := range []float32{640, 1540} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", "light")
			d.candidates = nil
			tt := ui.NewTester(func() { d.view() }, width, 760)
			local, ok := tt.AccessByRole(ui.RoleButton, "MacBook Pro")
			peer, peerOK := tt.AccessByRole(ui.RoleButton, "Linux 工作站")
			if !ok || !peerOK || local.Bounds.X != peer.Bounds.X || local.Bounds.W != peer.Bounds.W || local.Bounds.Y >= peer.Bounds.Y {
				t.Fatalf("device rows are not in a vertical list: local=%+v peer=%+v", local, peer)
			}
			if tt.HasText("可能认识") {
				t.Fatal("empty candidate group is visible")
			}
			if err := tt.Click("MacBook Pro"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			detail, ok := tt.AccessByRole(ui.RoleRegion, "设备详情")
			id, idOK := tt.AccessByRole(ui.RoleButton, "复制")
			if !ok || !idOK || id.Bounds.X+id.Bounds.W >= detail.Bounds.X+detail.Bounds.W {
				t.Fatalf("local detail is outside its workspace: detail=%+v copy=%+v", detail, id)
			}
			if width > 900 && (detail.Bounds.X <= peer.Bounds.X+peer.Bounds.W || id.Bounds.X+id.Bounds.W-detail.Bounds.X >= detail.Bounds.W-40) {
				t.Fatalf("wide detail is not centered and capped: workspace=%+v copy=%+v", detail.Bounds, id.Bounds)
			}
		})
	}
}

func TestDevicesSidebarMatchesWorkspaceWidthAndGrid(t *testing.T) {
	chrome := desktopkit.DefaultShellChrome()
	railW := chrome.ActivityRailWidth
	totalNavW := chrome.ActivityRailWidth + chrome.SidebarWidth
	wantLeft := railW + 12
	wantRight := totalNavW - 12

	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "history", theme)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			histItem, ok := tt.AccessByRole(ui.RoleListItem, "全部项目, 22")
			if !ok {
				t.Fatal("history sidebar item missing")
			}

			d.page = "devices"
			d.publishView()
			tt.Frame()
			// Let any sidebar width animation settle if it were triggered; it must stay constant.
			tt.Advance(400 * time.Millisecond)

			pendingRow, ok := tt.AccessByRole(ui.RoleButton, "待批准请求")
			if !ok {
				t.Fatal("devices pending row missing")
			}
			localRow, ok := tt.AccessByRole(ui.RoleButton, "MacBook Pro")
			if !ok {
				t.Fatal("devices local row missing")
			}
			footerRow, ok := tt.AccessByRole(ui.RoleButton, "同步渠道运行状态")
			if !ok {
				t.Fatal("devices footer card missing")
			}
			detail, ok := tt.AccessByRole(ui.RoleRegion, "设备详情")
			if !ok {
				t.Fatal("devices detail region missing")
			}

			for name, rc := range map[string]ui.Rect{
				"pending": pendingRow.Bounds,
				"local":   localRow.Bounds,
				"footer":  footerRow.Bounds,
			} {
				if rc.X != wantLeft || rc.X+rc.W != wantRight {
					t.Errorf("%s row bounds = %+v, want X=%v Right=%v (history item=%+v)", name, rc, wantLeft, wantRight, histItem.Bounds)
				}
			}
			if pendingRow.Bounds.H != 30 {
				t.Errorf("pending row height = %v, want 30 (matching SidebarNav)", pendingRow.Bounds.H)
			}
			if detail.Bounds.X != totalNavW {
				t.Errorf("devices detail X = %v, want %v (matching ActivityRail + ActivitySidebarWidth)", detail.Bounds.X, totalNavW)
			}

			// Switch to settings and verify identical sidebar grid width.
			d.page = "settings"
			d.publishView()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			settingsItem, ok := tt.AccessByRole(ui.RoleListItem, "通用")
			if !ok {
				t.Fatal("settings sidebar item missing")
			}
			if settingsItem.Bounds.X != localRow.Bounds.X || settingsItem.Bounds.W != localRow.Bounds.W {
				t.Errorf("devices row (%+v) width/X differs from settings row (%+v)", localRow.Bounds, settingsItem.Bounds)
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
				d.deviceList.Value = "phone"
				tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: theme == "dark"})
				tt.Frame()

				// Single binding defaults expanded, showing Plan A controls.
				if !tt.HasText("快捷模式") || !tt.HasText("本机 → 对端") || !tt.HasText("对端 → 本机") {
					t.Fatal("binding policy Plan A controls missing")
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

				dev := d.deviceByID("phone")
				want := engineapi.BindingSyncPolicy{
					Text:   engineapi.SyncDirectionSendOnly,
					Images: engineapi.SyncDirectionReceiveOnly,
					Files:  engineapi.SyncDirectionDisabled,
				}
				if dev.bindings[0].policy != want {
					t.Fatalf("policy = %+v, want %+v", dev.bindings[0].policy, want)
				}
				if !tt.HasText("自定义") {
					t.Fatal("customized badge not shown")
				}

				// Upper-layer channel ceiling locks Files when channel disables files.
				for i := range d.syncChannels {
					if d.syncChannels[i].ID == "builtin.tailcat" {
						d.syncChannels[i].NoFiles = true
					}
				}
				d.publishView()
				tt.Frame()
				if !tt.HasText("渠道已关闭") {
					t.Fatal("upper-layer channel lock badge not shown")
				}
				for i := range d.syncChannels {
					if d.syncChannels[i].ID == "builtin.tailcat" {
						d.syncChannels[i].NoFiles = false
					}
				}
				d.publishView()
				tt.Frame()

				// Quick preset "仅发送" sets all three types to send_only.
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
				dev = d.deviceByID("phone")
				if dev.bindings[0].policy != wantSend {
					t.Fatalf("after 仅发送 preset: %+v, want %+v", dev.bindings[0].policy, wantSend)
				}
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
		d.setLiveBindingPolicy("b-42", 7, nil, pol)

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case f := <-fixtureSession(d.live).Results:
				f()
			default:
			}
			if !d.live.busy {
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

func TestCaptureDevicePolicyEvidence(t *testing.T) {
	outDir := os.Getenv("UNIC_DEVICE_POLICY_EVIDENCE_DIR")
	if outDir == "" {
		t.Skip("set UNIC_DEVICE_POLICY_EVIDENCE_DIR to export screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	makeScreenshotState := func(theme string) *viewState {
		d := newFixtureDesktop(t, "devices", theme)
		d.pending = nil
		d.syncChannels = []desktopmodel.SyncChannel{
			{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", State: "running", Pairing: true},
			{ID: "unic.wxime", ImplementationID: "unic.wxime", State: "running", ExternalChannels: true},
		}
		d.devices = []device{
			{id: "local", name: "LNG-8XN9C54", icon: desktopkit.IconDesktop},
			{
				id: "peer-1", name: "Mac-mini.local", icon: desktopkit.IconDesktop, lastSeen: "今天 10:57",
				fingerprint: "8A42 7C91 2F60 B3D8 41E5 9A0C 7D12 5F3E",
				bindings: []deviceBinding{{
					id: "b1", instanceID: "builtin.tailcat", implementationID: "builtin.tailcat",
					state: "authorized", syncEnabled: true, connection: "disconnected",
					lastActive: "今天 10:57", policy: engine.DefaultBindingSyncPolicy(),
				}},
			},
			{
				id: "peer-2", name: "M02 Physical", icon: desktopkit.IconDesktop, lastSeen: "今天 13:18",
				fingerprint: "BE67 5F51 6005 18C8 1D3B BFEE DA2E 8F2B",
				bindings: []deviceBinding{{
					id: "b2", instanceID: "builtin.tailcat", implementationID: "builtin.tailcat",
					state: "authorized", syncEnabled: true, connection: "disconnected",
					lastActive: "今天 13:18",
					policy: engineapi.BindingSyncPolicy{
						Text:   engineapi.SyncDirectionBidirectional,
						Images: engineapi.SyncDirectionSendOnly,
						Files:  engineapi.SyncDirectionDisabled,
					},
				}},
			},
		}
		d.channels = []externalChannel{
			{id: "ch-wetype", name: "WeType", backendID: "unic.wxime", enabled: true, autoApply: true},
		}
		d.candidates = []deviceCandidate{
			{id: "cand-1", name: "MARKEA46", introducer: "Mac-mini.local", backendID: "builtin.tailcat", icon: desktopkit.IconDesktop},
		}
		d.deviceList.Value = "peer-2"
		return d
	}

	// 1. Light mode: exact 3-device scenario with aligned 2-col cards + expanded Plan A policy.
	dLight := makeScreenshotState("light")
	ttLight := ui.NewTesterWith(func() { dLight.view() }, 1120, 760, ui.TesterOptions{Dark: false})
	ttLight.SetScale(2)
	ttLight.Frame()
	save("01-devices-light-aligned-and-policy.png", ttLight)

	// 2. Dark mode: upper-layer channel ceiling lock on Files + custom policy.
	dDark := makeScreenshotState("dark")
	dDark.syncChannels[0].NoFiles = true
	dDark.devices[2].bindings[0].policy = engineapi.BindingSyncPolicy{
		Text:   engineapi.SyncDirectionReceiveOnly,
		Images: engineapi.SyncDirectionBidirectional,
		Files:  engineapi.SyncDirectionBidirectional,
	}
	ttDark := ui.NewTesterWith(func() { dDark.view() }, 1120, 760, ui.TesterOptions{Dark: true})
	ttDark.SetScale(2)
	ttDark.Frame()
	save("02-devices-dark-channel-ceiling.png", ttDark)

	// 3. Multi-channel device: 2 independent channels on one device (one expanded, one collapsed with summary).
	dMulti := newFixtureDesktop(t, "devices", "light")
	dMulti.deviceList.Value = "linux"
	for i := range dMulti.devices {
		if dMulti.devices[i].id == "linux" && len(dMulti.devices[i].bindings) >= 2 {
			dMulti.devices[i].bindings[0].policy = engineapi.BindingSyncPolicy{
				Text:   engineapi.SyncDirectionSendOnly,
				Images: engineapi.SyncDirectionSendOnly,
				Files:  engineapi.SyncDirectionSendOnly,
			}
			dMulti.devices[i].bindings[1].policy = engineapi.BindingSyncPolicy{
				Text:   engineapi.SyncDirectionBidirectional,
				Images: engineapi.SyncDirectionReceiveOnly,
				Files:  engineapi.SyncDirectionDisabled,
			}
			dMulti.expandedBindings = map[string]bool{
				dMulti.devices[i].bindings[0].id: true,
				dMulti.devices[i].bindings[1].id: false,
			}
		}
	}
	ttMulti := ui.NewTesterWith(func() { dMulti.view() }, 1120, 760, ui.TesterOptions{Dark: false})
	ttMulti.SetScale(2)
	ttMulti.Frame()
	save("03-devices-multi-channel-policy.png", ttMulti)
}

func TestPairingUnavailableErrorVisual(t *testing.T) {
	outDir := os.Getenv("UNIC_SAVE_PAIRING_ERROR_SHOTS")
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	errMsg := fixtureErrorMessage(&api.Error{Reason: "unavailable", Message: "raw"})
	cases := []struct {
		name  string
		lang  string
		theme string
		task  string
	}{
		{name: "01-pairing-connect-unavailable-en-dark.png", lang: "en", theme: "dark", task: "connect"},
		{name: "02-pairing-connect-unavailable-zh-light.png", lang: "zh-CN", theme: "light", task: "connect"},
		{name: "03-pairing-connect-unavailable-de-dark.png", lang: "de", theme: "dark", task: "connect"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newFixtureDesktop(t, "devices", tc.theme)
			setFixtureLanguage(&d.historyView, tc.lang)
			d.deviceList.Value = "local"
			d.deviceTask = tc.task
			d.connectInput = "123-456"
			d.fieldError = errMsg
			d.live.Devices.Pairing.Backend = "builtin.tailcat"
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 760, ui.TesterOptions{Dark: tc.theme == "dark"})
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			translated := d.tr(errMsg)
			if !tt.HasText(translated) {
				t.Fatalf("missing translated unavailable error text %q in rendered pairing modal", translated)
			}
			if outDir != "" {
				var buf bytes.Buffer
				if err := png.Encode(&buf, tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(outDir, tc.name), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
