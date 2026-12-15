package desktopdemo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Exercise the same host and transport as the executable, in a software
// view. Check for missing routes, empty data, lost writes, and stuck streams.
func TestDemoProductionWorkspaces(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opt := demoOptions{page: "history", theme: "light", quickState: "history"}
	demo, err := newDemoHost(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	screen := demo.desktop(opt.page)
	defer screen.Close()
	view := ui.NewTesterWith(screen.View, 1360, 900, ui.TesterOptions{})
	assertViewText(t, view, "周一产品讨论")

	steps := []struct{ click, text string }{
		{"设备, 2", "同步渠道运行状态"},
		{"审计日志", "搜索审计记录"},
		{"性能统计", "单独统计的短时进程"},
		{"时间范围", "最近 15 分钟"},
		{"最近 15 分钟", "CPU 占用趋势"},
		{"插件", "Demo LAN Sync"},
		{"Demo LAN Sync · e2e.work", "Connection label"},
		{"插件市场", "Demo Text Tools"},
		{"设置", "界面语言"},
		{"外观", "托盘图标"},
		{"快捷键", "打开快捷面板"},
		{"快捷面板", "预览快捷面板"},
		{"通知", "系统通知权限"},
		{"云服务", "额度 2.0 GB"},
		{"同步", "启用同步"},
		{"外部接口", "启用外部接口"},
		{"存储与备份", "应用存储上限"},
		{"诊断与隐私", "诊断日志"},
		{"关于", "Preview Sponsor"},
	}
	for _, step := range steps {
		if err := view.Click(step.click); err != nil {
			t.Fatalf("click %q: %v; visible text: %v", step.click, err, view.Texts())
		}
		assertViewText(t, view, step.text)
	}
	panel := demo.panel(nil)
	quickView, done := panel.BeginView(false)
	defer done()
	quick := ui.NewTesterWith(quickView, 440, 500, ui.TesterOptions{})
	assertViewText(t, quick, "周一产品讨论")

	if misses := demo.server.Misses(); len(misses) != 0 {
		t.Fatalf("unimplemented routes: %v", misses)
	}
	for _, route := range []string{
		"GET /v1/status", "GET /v1/config", "GET /v1/history/{id}/content", "GET /v1/history/{id}/annotations",
		"POST /v1/history/search", "GET /v1/audit/traces", "GET /v1/audit/traces/{id}", "GET /v1/audit/perf",
		"GET /v1/audit/perf/background", "GET /v1/plugins", "GET /v1/plugins/marketplace",
		"GET /v1/plugins/{id}/settings", "GET /v1/diagnostics/telemetry", "GET /v1/desktop/update/status",
	} {
		if !slices.Contains(demo.server.Routes(), route) {
			t.Errorf("production view did not exercise %s", route)
		}
	}
	if dir := os.Getenv("UNIC_DEMO_RECEIPT_DIR"); dir != "" {
		receipt, err := json.MarshalIndent(struct {
			Routes        []string `json:"routes"`
			Misses        []string `json:"misses"`
			ConfirmedText []string `json:"confirmed_text"`
		}{demo.server.Routes(), append([]string{}, demo.server.Misses()...), slices.Collect(func(yield func(string) bool) {
			for _, step := range steps {
				if !yield(step.text) {
					return
				}
			}
		})}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "demo-workspaces.json"), receipt, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDemoFailedTransferPreview(t *testing.T) {
	opt := demoOptions{page: "transfer-failure", theme: "light"}
	demo, err := newDemoHost(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	screen := demo.desktop(opt.page)
	defer screen.Close()
	view := ui.NewTesterWith(screen.View, 1200, 760, ui.TesterOptions{})
	assertViewText(t, view, "周一产品讨论")
	assertViewText(t, view, "传输任务")
	if err := view.Click("传输任务"); err != nil {
		t.Fatal(err)
	}
	assertViewText(t, view, "未送达的传输仍会保留，可在此移除。")
	for _, label := range []string{"展开设备详情", "移除记录"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	if _, ok := view.AccessByRole(ui.RoleButton, "传输任务"); ok {
		t.Fatal("the Transfers trigger remained after removing the only record")
	}
	if misses := demo.server.Misses(); len(misses) != 0 {
		t.Fatalf("unimplemented routes: %v", misses)
	}
}

func assertViewText(t *testing.T, view *ui.Tester, text string) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		view.Frame()
		if slices.ContainsFunc(view.Texts(), func(value string) bool { return strings.Contains(value, text) }) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("missing text %q: %v", text, view.Texts())
}

func TestDemoHistoryWriteAndEventStream(t *testing.T) {
	demo, err := newDemoHost(t.Context(), demoOptions{theme: "light"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events := make(chan api.Event, 8)
	done := make(chan error, 1)
	go func() { done <- demo.client.Events(ctx, func(ev api.Event) { events <- ev }) }()
	select {
	case ev := <-events:
		if ev.Kind != "ready" {
			t.Fatalf("first event = %q", ev.Kind)
		}
	case <-ctx.Done():
		t.Fatal("event stream did not start")
	}
	row, err := demo.client.GetHistory(ctx, "note")
	if err != nil {
		t.Fatal(err)
	}
	content, err := demo.client.HistoryContent(ctx, row.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Keep a response body open during a separate write. A slow reader must
	// not retain the server lock or prevent event delivery.
	defer func() { _ = content.Close() }()
	tags := []string{"preview-write"}
	updated, err := demo.client.UpdateHistory(ctx, row.ID, api.HistoryUpdate{Revision: row.Revision, Tags: &tags})
	if err != nil || updated.Revision <= row.Revision || !slices.Equal(updated.Tags, tags) {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	select {
	case ev := <-events:
		if ev.Kind != "history" || ev.Info != row.ID {
			t.Fatalf("event = %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("write event did not arrive")
	}
	again, err := demo.client.GetHistory(ctx, row.ID)
	if err != nil || !slices.Equal(again.Tags, tags) {
		t.Fatalf("read after write = %+v, %v", again, err)
	}
	var exported bytes.Buffer
	if err := demo.client.ExportAudit(ctx, "jsonl", engineapi.AuditListQuery{}, &exported); err != nil || !bytes.Contains(exported.Bytes(), []byte("trace-sync-multi")) {
		t.Fatalf("audit export bytes=%d, err=%v", exported.Len(), err)
	}
	verifyDemoSettingsWrites(ctx, t, demo.client)

	if _, err := demo.client.GetHistory(ctx, "missing"); err == nil {
		t.Fatal("missing history record succeeded")
	}
	if misses := demo.server.Misses(); len(misses) != 0 {
		t.Fatalf("known route was marked missing: %v", misses)
	}
	err = demo.client.NotifyNetworkChanged(ctx)
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotImplemented {
		t.Fatalf("unimplemented route: %v", err)
	}
	if misses := demo.server.Misses(); !slices.Equal(misses, []string{"POST /v1/network/changed"}) {
		t.Fatalf("route misses = %v", misses)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("event stream did not stop")
	}
}

func verifyDemoSettingsWrites(ctx context.Context, t *testing.T, client *api.Client) {
	t.Helper()
	cfg, err := client.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SaveConfig(ctx, cfg.Revision, []byte("device_name = \"Preview studio\"")); err != nil {
		t.Fatal(err)
	}
	status, err := client.Status(ctx)
	if err != nil || status.Name != "Preview studio" {
		t.Fatalf("configuration write did not reach status: %q, %v", status.Name, err)
	}
	peer, err := client.RenamePeer(ctx, "windows", api.PeerRename{Revision: 1, Name: "Preview workstation"})
	if err != nil || peer.Revision != 2 || peer.Name != "Preview workstation" {
		t.Fatalf("peer rename: %q, %v", peer.Name, err)
	}
	autoApply := false
	channel, err := client.UpdateChannel(ctx, "ch-wx", api.ChannelUpdate{Revision: 1, AutoApply: &autoApply})
	if err != nil || channel.AutoApply || channel.Revision != 2 {
		t.Fatalf("channel update revision=%d, auto_apply=%v, err=%v", channel.Revision, channel.AutoApply, err)
	}
	state, err := client.PluginSettings(ctx, "e2e.work")
	if err != nil {
		t.Fatal(err)
	}
	edit := api.PluginSettingsEdit{Revision: state.Revision, Values: json.RawMessage(`{"label":"Preview office"}`)}
	if _, err := client.SavePluginSettings(ctx, "e2e.work", edit); err != nil {
		t.Fatal(err)
	}
	actual, err := client.PluginSettings(ctx, "e2e.work")
	if err != nil || actual.Revision == state.Revision || !bytes.Equal(actual.Values, edit.Values) {
		t.Fatalf("plugin settings write did not persist, err=%v", err)
	}
}

// Render a supplied recorder seed when one is available. The built-in payload
// exercises the same document shape on hosts that do not have Node installed.
func TestDemoSeedWorkspaces(t *testing.T) {
	path := os.Getenv("UNIC_DEMO_TEST_SEED")
	title := "Synthetic recorder entry"
	if path == "" {
		path = filepath.Join(t.TempDir(), "seed.json")
		const doc = `{"selected":"recorder","layout":"grid","entries":[{"id":"recorder","kind":"text","text":"Synthetic recorder entry"}],"quickEntries":[{"ID":"recorder","Kind":"文本","Text":"Synthetic recorder entry"}]}`
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		title = "Q4 桌面端发布检查清单"
	}

	main, err := newDemoHost(t.Context(), demoOptions{page: "history", theme: "dark", seedPath: path})
	if err != nil {
		t.Fatal(err)
	}
	screen := main.desktop("history")
	defer screen.Close()
	assertViewText(t, ui.NewTesterWith(screen.View, 1360, 900, ui.TesterOptions{Dark: true}), title)

	for _, scenario := range []struct{ mode, text string }{
		{"history", title}, {"empty", "还没有剪贴板历史"}, {"disconnected", "无法完成搜索"},
	} {
		t.Run(scenario.mode, func(t *testing.T) {
			demo, err := newDemoHost(t.Context(), demoOptions{page: "quick-panel", quickState: scenario.mode, theme: "dark", seedPath: path})
			if err != nil {
				t.Fatal(err)
			}
			panel := demo.panel(nil)
			view, done := panel.BeginView(false)
			defer done()
			assertViewText(t, ui.NewTesterWith(view, 440, 500, ui.TesterOptions{Dark: true}), scenario.text)
			if misses := demo.server.Misses(); len(misses) > 0 {
				t.Fatalf("unimplemented routes: %v", misses)
			}
		})
	}
}
