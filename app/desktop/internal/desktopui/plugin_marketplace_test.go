package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func focusPluginTextField(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok || field.Offscreen || field.Disabled {
		t.Fatalf("editable field %q not visible: %+v", label, field)
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
}

func clickPluginDialogButton(t *testing.T, tt *ui.Tester, title, label string) {
	t.Helper()
	dialog, ok := tt.AccessByRole(ui.RoleDialog, title)
	if !ok {
		t.Fatalf("dialog %q missing", title)
	}
	for _, button := range tt.AccessAll() {
		if button.Role != ui.RoleButton || button.Name != label || button.Disabled || button.Offscreen {
			continue
		}
		x, y := button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2
		if x >= dialog.Bounds.X && x <= dialog.Bounds.X+dialog.Bounds.W && y >= dialog.Bounds.Y && y <= dialog.Bounds.Y+dialog.Bounds.H {
			tt.ClickAt(ui.Point{X: x, Y: y})
			return
		}
	}
	t.Fatalf("enabled button %q missing within %q", label, title)
}

func TestPluginMarketplaceFlowAndZeroConfigStatus(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	installed := []api.PluginInfo{}
	const manualRepo = "https://github.com/mkdir700/unic-plugin-wxime"
	manualStarted := make(chan struct{}, 2)
	finishManual := make(chan struct{})
	var installReq api.PluginInstallRequest
	var uninstalledID string
	marketIcon := "link"
	cfgState := config.State{Revision: "rev-1", Config: config.Default()}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "Test Mac", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(cfgState)
	})
	mux.HandleFunc("PUT /v1/config", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Revision string `json:"revision"`
			TOML     string `json:"toml"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		parsed, err := config.Parse([]byte(body.TOML))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		mu.Lock()
		cfgState.Revision = "rev-2"
		cfgState.Config = parsed
		cfgState.RestartRequired = []string{"plugins"}
		for i := range installed {
			installed[i].Configured = false
			for _, id := range parsed.Plugins.Order {
				if id == installed[i].ID {
					installed[i].Configured = true
				}
			}
		}
		out := cfgState
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(installed)
	})
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		icon := marketIcon
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(api.PluginMarketplace{
			Version: 2,
			Source:  "remote",
			Plugins: []api.MarketplaceEntry{
				{
					ID:            "unic.wenshushu",
					Name:          "文叔叔临时分享",
					Icon:          icon,
					Author:        "Unic 官方",
					Official:      true,
					Category:      "share",
					Version:       "0.1.0",
					Summary:       "一键生成 24 小时临时下载链接。",
					Description:   "无需配置，选中任意条目即可分享。",
					Highlights:    []string{"免配置开箱即用"},
					HowTo:         []string{"选中条目", "点击通过文叔叔临时分享"},
					Privacy:       "仅主动触发时上传。",
					ZeroConfig:    true,
					Repository:    "https://github.com/UniClipboard/unic-plugin-wenshushu",
					Ref:           "fc968e8efd8e4ac204194c21c2c08e34e9c26e7e",
					BuildFallback: true,
					Capabilities:  []string{"action"},
				},
			},
		})
	})
	mux.HandleFunc("POST /v1/plugins/install", func(w http.ResponseWriter, r *http.Request) {
		var req api.PluginInstallRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Repository == manualRepo {
			manualStarted <- struct{}{}
			select {
			case <-finishManual:
				http.Error(w, "fixture rejected installation", http.StatusBadGateway)
			case <-r.Context().Done():
			}
			return
		}
		mu.Lock()
		installReq = req
		info := api.PluginInfo{
			ID:               "unic.wenshushu",
			ImplementationID: "unic.wenshushu",
			Version:          "0.1.0",
			Kind:             "go",
			Source:           "source",
			Repository:       "github.com/UniClipboard/unic-plugin-wenshushu",
			Commit:           "fc968e8efd8e4ac204194c21c2c08e34e9c26e7e",
			Capabilities:     []string{"action"},
			Actions: []api.PluginActionInfo{{
				ID:      "share",
				Key:     "unic.wenshushu/share",
				Title:   "通过文叔叔临时分享",
				Accepts: []string{"text", "image", "files"},
			}},
			Configured:     false,
			RunningVersion: "0.1.0",
			HasSettings:    false,
		}
		installed = []api.PluginInfo{info}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("DELETE /v1/plugins/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		uninstalledID = r.PathValue("id")
		installed = nil
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: []api.HistorySearchHit{}})
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := NewDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	d.page = "plugins"

	tt := ui.NewTesterWith(desktop.View, 1120, 960, ui.TesterOptions{})
	wait := func(label string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {

			tt.Advance(20 * time.Millisecond)
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", label)
	}

	wait("initial live & marketplace load", func() bool {
		return d.live.loaded && d.live.marketplaceLoaded && tt.HasText("插件市场") && tt.HasText("文叔叔临时分享")
	})

	// Marketplace is now the first sidebar item and default view on entering Plugins.
	captureIcons := func(name string) [2][]byte {
		t.Helper()
		var crops [2][]byte
		for i, role := range []ui.AccessRole{ui.RoleButton, ui.RoleRegion} {
			tt.Advance(350 * time.Millisecond)
			target, ok := tt.AccessByRole(role, "文叔叔临时分享")
			if !ok {
				t.Fatal("missing marketplace target", role)
			}
			x, y, size := int(target.Bounds.X)+15, int(target.Bounds.Y)+13, 40
			if i == 1 {
				x, y, size = int(target.Bounds.X)+20, int(target.Bounds.Y)+18, 46
				if !tt.HasText("如何使用") || !tt.HasText("隐私与安全") {
					t.Fatal("missing detail content")
				}
			}
			var out bytes.Buffer
			if err := png.Encode(&out, tt.Image().SubImage(image.Rect(x, y, x+size, y+size))); err != nil {
				t.Fatal(err)
			}
			crops[i] = out.Bytes()
			if dir := os.Getenv("UNIC_MARKETPLACE_ICON_ARTIFACTS"); dir != "" {
				if err := os.WriteFile(filepath.Join(dir, name+"-"+[]string{"card", "detail"}[i]+".png"), crops[i], 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := tt.Click([]string{"文叔叔临时分享", "返回列表"}[i]); err != nil {
				t.Fatal(err)
			}
		}
		tt.Advance(250 * time.Millisecond)
		return crops
	}
	refreshIcon := func(next string) {
		mu.Lock()
		marketIcon = next
		mu.Unlock()
		d.ensureMarketplaceLoaded(true)
		wait("refreshed marketplace icon", func() bool {
			return !d.live.marketplaceLoading && d.live.marketplace.Plugins[0].Icon == next
		})
	}
	declared := captureIcons("declared")
	refreshIcon("future-icon")
	unknown := captureIcons("unknown")
	refreshIcon("")
	missing := captureIcons("missing")
	for i, want := range missing {
		if bytes.Equal(declared[i], want) || !bytes.Equal(unknown[i], want) {
			t.Fatalf("icon crop %d must show the declared glyph and use the same fallback for unknown and missing icons", i)
		}
	}

	// Hold a manual installation so its async non-blocking state can be observed.
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("从链接手动安装"); err != nil {
		t.Fatal(err)
	}
	wait("manual install dialog", func() bool { return tt.HasText("仓库链接") })
	tt.Advance(350 * time.Millisecond)
	focusPluginTextField(t, tt, "仓库链接")
	tt.Type(manualRepo)
	if d.pluginSettings.manualRepo != manualRepo {
		t.Fatalf("manual install URL editor did not publish its input; texts=%v", tt.Texts())
	}
	clickPluginDialogButton(t, tt, "从链接手动安装", "安装")
	select {
	case <-manualStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("manual install did not reach the service")
	}
	// Manual dialog closes immediately so the page is not blocked; progress appears in the toast.
	wait("manual install dialog closed and toast visible", func() bool {
		return !d.pluginSettings.manualOpen && !tt.HasText("仓库链接") && !d.live.busy && tt.HasText("正在安装「unic-plugin-wxime」…") && tt.HasText("取消安装")
	})
	tt.Advance(350 * time.Millisecond)
	// Reopening manual install dialog while the same repo is installing shows busy state without allowing duplicate submit.
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("从链接手动安装"); err != nil {
		t.Fatal(err)
	}
	wait("manual install dialog reopened in loading state", func() bool {
		return d.pluginSettings.manualOpen && tt.HasText("正在安装…")
	})
	tt.Advance(350 * time.Millisecond)
	bounds, ok := tt.Find("正在安装…")
	if !ok {
		t.Fatal("manual submit did not show its loading label")
	}
	crop := image.Rect(int(bounds.X)-24, int(bounds.Y)-2, int(bounds.X+bounds.W), int(bounds.Y+bounds.H)+2)
	capture := func(name string) []byte {
		t.Helper()
		frame := tt.Image()
		if !crop.In(frame.Bounds()) {
			t.Fatal("loading button is outside the rendered frame")
		}
		var bytesOut bytes.Buffer
		if err := png.Encode(&bytesOut, frame.SubImage(crop)); err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("UNIC_MANUAL_INSTALL_ARTIFACTS"); dir != "" {
			var full bytes.Buffer
			if err := png.Encode(&full, frame); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), full.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return bytesOut.Bytes()
	}
	first := capture("manual-install-loading-1.png")
	tt.Advance(150 * time.Millisecond)
	if bytes.Equal(first, capture("manual-install-loading-2.png")) {
		t.Fatal("manual install button did not animate while the request was pending")
	}
	tt.ClickAt(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	select {
	case <-manualStarted:
		t.Fatal("loading button submitted a second installation")
	default:
	}
	close(finishManual)
	wait("manual install failure restores submit", func() bool {
		return d.pluginSettings.manualOpen && !d.live.busy && d.pluginInstallTask(manualRepo) == nil && tt.HasText("安装失败：unic-plugin-wxime") && !tt.HasText("正在安装…")
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	wait("manual install dialog closed", func() bool { return !tt.HasText("仓库链接") })

	// One-click install Wenshushu from the marketplace.
	if err := tt.Click("文叔叔临时分享"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装: %v", err)
	}
	wait("install completed", func() bool {
		return !d.live.busy && len(d.live.externalPlugins) == 1 && tt.HasText("启用")
	})
	mu.Lock()
	gotReq := installReq
	mu.Unlock()
	if gotReq.Repository != "https://github.com/UniClipboard/unic-plugin-wenshushu" || gotReq.Build || gotReq.Selection == nil || gotReq.Selection.ID != "unic.wenshushu" || gotReq.Selection.Version != "0.1.0" {
		t.Fatalf("unexpected install request: %+v", gotReq)
	}
	if tt.HasText("选项") {
		t.Fatal("zero-config Wenshushu plugin must not show an Options button")
	}
	if tt.HasText("前往配置") {
		t.Fatal("zero-config Wenshushu completion toast must not show a Configure button")
	}

	// Inspect installed external plugin detail: verify running status is fixed (运行中, not 未运行) and action is visible.
	d.pluginSettings.view = ""
	d.pluginSettings.id = "unic.wenshushu"
	d.live.wake()
	tt.Advance(20 * time.Millisecond)
	if !tt.HasText("运行中") {
		t.Fatalf("expected non-sync running external plugin to show 运行中, texts=%v", tt.Texts())
	}
	if !tt.HasText("通过文叔叔临时分享") {
		t.Fatalf("expected action title in external plugin detail")
	}
	if tt.HasText("插件设置") {
		t.Fatal("zero-config external plugin must not render empty 插件设置 group")
	}

	// Uninstall via confirmation dialog.
	if err := tt.Click("卸载"); err != nil {
		t.Fatalf("click 卸载: %v", err)
	}
	wait("uninstall confirmation dialog", func() bool {
		return d.pluginSettings.uninstallOpen && tt.HasText("卸载「文叔叔临时分享」？")
	})
	tt.Advance(350 * time.Millisecond)
	clickPluginDialogButton(t, tt, "卸载「文叔叔临时分享」？", "卸载")
	wait("uninstall completed", func() bool {
		return !d.live.busy && len(d.live.externalPlugins) == 0
	})
	mu.Lock()
	gotUninstalled := uninstalledID
	mu.Unlock()
	if gotUninstalled != "unic.wenshushu" {
		t.Fatalf("expected DELETE /v1/plugins/unic.wenshushu, got %q", gotUninstalled)
	}

	// Open Advanced settings and verify the Plugin Marketplace Mirror selector renders.
	if err := tt.Click("高级设置"); err != nil {
		t.Fatalf("click 高级设置: %v", err)
	}
	wait("mirror settings group in advanced view", func() bool {
		return tt.HasText("插件市场镜像") && tt.HasText("下载源")
	})
}

func TestPluginMirrorSettingsUI(t *testing.T) {
	dir, err := os.MkdirTemp("", "umir-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "u.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	cfgState := config.State{Revision: "rev-1", Config: config.Default()}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "Test Mac", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(cfgState)
	})
	mux.HandleFunc("PUT /v1/config", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Revision string `json:"revision"`
			TOML     string `json:"toml"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		parsed, err := config.Parse([]byte(body.TOML))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		mu.Lock()
		cfgState.Revision = "rev-2"
		cfgState.Config = parsed
		out := cfgState
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.PluginInfo{}) })
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.PluginMarketplace{Version: 1, Source: "remote", Plugins: []api.MarketplaceEntry{}})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: []api.HistorySearchHit{}})
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := NewDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	d.theme = "light"
	d.page = "plugins"

	tt := ui.NewTesterWith(desktop.View, 1080, 820, ui.TesterOptions{Dark: false})
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {

		tt.Advance(20 * time.Millisecond)
		if d.live.loaded && tt.HasText("插件市场") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !d.live.loaded {
		t.Fatal("timeout loading plugins view")
	}

	shotDir := os.Getenv("UNIC_MIRROR_SHOTS")
	saveShot := func(name string) {
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := png.Encode(&out, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shotDir, name), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Step 1: Open the "更多" toolbar menu on Settings -> Plugins.
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click 更多: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	saveShot("01-plugins-more-menu.png")

	// Step 2: Enter "高级设置" and open the mirror source selector.
	if err := tt.Click("高级设置"); err != nil {
		t.Fatalf("click 高级设置: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("插件市场镜像") || !tt.HasText("下载源") {
		t.Fatalf("expected mirror group in advanced view, texts=%v", tt.Texts())
	}
	tt.Scroll(ui.Point{X: 640, Y: 420}, 0, 600)
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("官方镜像"); err != nil {
		t.Fatalf("open default official mirror selector: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	saveShot("02-mirror-source-dropdown.png")

	// Step 3: Select direct GitHub and confirm config persistence.
	if err := tt.Click("直连 GitHub"); err != nil {
		t.Fatalf("select direct GitHub: %v", err)
	}
	saveDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(saveDeadline) {

		tt.Advance(20 * time.Millisecond)
		mu.Lock()
		saved := cfgState.Config.Plugins.MirrorURL
		mu.Unlock()
		if saved == "" && !d.live.busy {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	gotMirror := cfgState.Config.Plugins.MirrorURL
	mu.Unlock()
	if gotMirror != "" {
		t.Fatalf("saved mirror_url = %q, want empty for direct GitHub", gotMirror)
	}
	tt.Advance(250 * time.Millisecond)
	saveShot("03-mirror-selected-direct.png")
}

func TestPluginMarketplaceToolbarAndCardListLayout(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	refreshCount := 0
	installed := []api.PluginInfo{
		{
			ID:           "unic.wenshushu",
			Version:      "0.1.1",
			Kind:         "go",
			Capabilities: []string{"action"},
			Configured:   true,
		},
		{
			ID:           "unic.syncclipboard",
			Version:      "0.1.0",
			Kind:         "go",
			Capabilities: []string{"sync_backend"},
			Configured:   false,
			HasSettings:  true,
		},
		{
			ID:           "mkdir700.wxime",
			Version:      "0.1.0",
			Kind:         "go",
			Capabilities: []string{"sync_backend"},
			Configured:   true,
			HasSettings:  true,
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "Test Mac", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(installed)
	})
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("refresh") == "1" {
			mu.Lock()
			refreshCount++
			mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(api.PluginMarketplace{
			Version: 1,
			Source:  "remote",
			Plugins: []api.MarketplaceEntry{
				{
					ID:           "unic.wenshushu",
					Name:         "文叔叔临时分享",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "share",
					Version:      "0.1.1",
					Summary:      "将选中的文本、图片或文件一键生成约 24 小时有效的临时下载链接。",
					Description:  "无需配置，选中任意条目即可分享。",
					Highlights:   []string{"免配置开箱即用"},
					HowTo:        []string{"选中条目", "点击通过文叔叔临时分享"},
					Privacy:      "仅主动触发时上传。",
					ZeroConfig:   true,
					Capabilities: []string{"action"},
				},
				{
					ID:           "unic.syncclipboard",
					Name:         "SyncClipboard 同步",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "sync",
					Version:      "0.1.0",
					Summary:      "通过 SyncClipboard 客户端双向同步文字和图片。需要支持外部渠道授权的 Unic v2 宿主。",
					Description:  "为兼容客户端提供文字和图片同步，单条内容上限为 2 MiB。",
					Highlights:   []string{"独立同步插件", "每个客户端使用独立渠道凭据"},
					HowTo:        []string{"在兼容宿主上安装插件", "按插件仓库说明配置密钥、启用插件并重启服务"},
					Privacy:      "渠道凭据决定客户端可访问的内容。",
					Capabilities: []string{"sync_backend"},
				},
				{
					ID:           "mkdir700.wxime",
					Name:         "微信输入法剪贴板",
					Author:       "mkdir700",
					Category:     "sync",
					Version:      "0.1.0",
					Summary:      "连接微信输入法跨设备剪贴板分组，双向同步文字和图片。需要支持外部渠道配对的 Unic v2 宿主。",
					Description:  "连接微信输入法剪贴板分组。",
					Highlights:   []string{"跨设备同步"},
					HowTo:        []string{"安装并启用插件"},
					Privacy:      "仅同步配对分组内容。",
					Capabilities: []string{"sync_backend"},
				},
			},
		})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: []api.HistorySearchHit{}})
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	shotDir := os.Getenv("UNIC_MARKETPLACE_LAYOUT_SHOTS")
	saveShot := func(tt *ui.Tester, name string) {
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := png.Encode(&out, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shotDir, name), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, dark := range []bool{true, false} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run(theme, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			desktop := NewDesktop(ctx, api.NewClient(sock))
			defer desktop.Close()
			d := desktop.d
			d.theme = theme
			d.page = "plugins"
			d.pluginSettings.view = "marketplace"
			d.pluginSettings.marketSelected = "unic.syncclipboard"

			tt := ui.NewTesterWith(desktop.View, 1120, 860, ui.TesterOptions{Dark: dark})
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {

				tt.Advance(20 * time.Millisecond)
				if d.live.loaded && d.live.marketplaceLoaded && tt.HasText("微信输入法剪贴板") {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
			if !d.live.marketplaceLoaded {
				t.Fatal("timeout loading marketplace")
			}

			saveShot(tt, "marketplace-"+theme+".png")
			field, ok := tt.AccessNamed("搜索插件市场")
			if !ok || field.Bounds.H != 32 {
				t.Fatalf("marketplace search height = %v, want 32 DIP", field.Bounds.H)
			}

			// Verify toolbar buttons ("检查更新" and "更多") match history toolbar's 28px quiet neutral style.
			more, ok := tt.AccessNamed("更多")
			if !ok {
				t.Fatal("more button missing")
			}
			if more.Bounds.W != 28 || more.Bounds.H != 28 {
				t.Fatalf("more button bounds=%+v, want 28x28", more.Bounds)
			}
			refresh, ok := tt.AccessByRole(ui.RoleButton, "检查更新")
			if !ok {
				t.Fatal("refresh button missing")
			}
			if refresh.Bounds.H != 28 {
				t.Fatalf("refresh button height=%v, want 28", refresh.Bounds.H)
			}
			bar, ok := tt.AccessByRole(ui.RoleToolbar, "插件市场")
			if !ok {
				t.Fatal("marketplace toolbar missing")
			}
			// Sample background corner of more & refresh buttons at rest: must match toolbar background (no blue ghost fill).
			im := tt.Image()
			tbBg := im.RGBAAt(int(bar.Bounds.X+bar.Bounds.W/2), int(bar.Bounds.Y+4))
			for _, tc := range []struct {
				name string
				r    ui.Rect
			}{
				{"more", more.Bounds},
				{"refresh", refresh.Bounds},
			} {
				px := im.RGBAAt(int(tc.r.X+2), int(tc.r.Y+2))
				diff := int(math.Abs(float64(px.R)-float64(tbBg.R)) + math.Abs(float64(px.G)-float64(tbBg.G)) + math.Abs(float64(px.B)-float64(tbBg.B)))
				if diff > 12 {
					t.Fatalf("%s button corner pixel=%v differs from toolbar bg=%v (diff=%d); expected transparent rest surface", tc.name, px, tbBg, diff)
				}
			}

			// One full-width recommendation followed by two equal grid cells.
			var cards []ui.Rect
			for _, name := range []string{"文叔叔临时分享", "SyncClipboard 同步", "微信输入法剪贴板"} {
				info, ok := tt.AccessByRole(ui.RoleButton, name)
				if !ok || info.Bounds.H <= 0 {
					t.Fatalf("missing card %q", name)
				}
				cards = append(cards, info.Bounds)
			}
			hero, left, right := cards[0], cards[1], cards[2]
			if hero.H > 116 {
				t.Fatalf("single-line recommendation body too tall: %v", hero.H)
			}
			if hero.W <= left.W || left.W != right.W || left.Y != right.Y || left.Y < hero.Y+hero.H || right.X < left.X+left.W {
				t.Fatalf("invalid recommendation and grid geometry: %+v", cards)
			}

			// Click refresh ("检查更新") in dark run and verify it triggers refresh=1.
			if dark {
				if err := tt.Click("检查更新"); err != nil {
					t.Fatalf("click refresh: %v", err)
				}
				deadline := time.Now().Add(3 * time.Second)
				for time.Now().Before(deadline) {

					tt.Advance(20 * time.Millisecond)
					mu.Lock()
					n := refreshCount
					mu.Unlock()
					if n > 0 && !d.live.marketplaceLoading {
						break
					}
					time.Sleep(15 * time.Millisecond)
				}
				mu.Lock()
				n := refreshCount
				mu.Unlock()
				if n == 0 {
					t.Fatal("clicking 检查更新 did not issue refresh=1 request")
				}
			}

			// Verify redesigned sidebar lists Marketplace first, then Built-in plugins,
			// Third-party plugins, and split Execution Order / Advanced Settings.
			for _, label := range []string{
				"插件市场, 3",
				"跨网络同步",
				"敏感内容拦截",
				"智能预览",
				"内容分类",
				"导出",
				"文叔叔临时分享",
				"SyncClipboard 同步",
				"微信输入法剪贴板",
				"执行顺序",
				"高级设置",
			} {
				if _, ok := tt.AccessByRole(ui.RoleListItem, label); !ok {
					t.Fatalf("sidebar item %q missing", label)
				}
			}

			// Verify sidebar ordering: 插件市场 is above 内置插件, which is above 第三方插件, which is above 执行顺序 / 高级设置.
			marketItem, _ := tt.AccessByRole(ui.RoleListItem, "插件市场, 3")
			tailcatItem, _ := tt.AccessByRole(ui.RoleListItem, "跨网络同步")
			wenshuItem, _ := tt.AccessByRole(ui.RoleListItem, "文叔叔临时分享")
			orderItem, _ := tt.AccessByRole(ui.RoleListItem, "执行顺序")
			advItem, _ := tt.AccessByRole(ui.RoleListItem, "高级设置")
			if !(marketItem.Bounds.Y < tailcatItem.Bounds.Y &&
				tailcatItem.Bounds.Y < wenshuItem.Bounds.Y &&
				wenshuItem.Bounds.Y < orderItem.Bounds.Y &&
				orderItem.Bounds.Y < advItem.Bounds.Y) {
				t.Fatalf("sidebar vertical order unexpected: market=%v tailcat=%v wenshu=%v order=%v adv=%v",
					marketItem.Bounds.Y, tailcatItem.Bounds.Y, wenshuItem.Bounds.Y, orderItem.Bounds.Y, advItem.Bounds.Y)
			}

			// Clicking a built-in plugin opens its unified detail header card directly.
			if err := tt.Click("跨网络同步"); err != nil {
				t.Fatalf("click 跨网络同步: %v", err)
			}
			tt.Advance(20 * time.Millisecond)
			saveShot(tt, "tailcat-"+theme+".png")
			if d.pluginSettings.id != "builtin.tailcat" || !tt.HasText("同步策略") || !tt.HasText("流水线阶段") {
				t.Fatalf("expected Tailcat detail after sidebar click; id=%q texts=%v", d.pluginSettings.id, tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleToolbar, "跨网络同步"); !ok {
				t.Fatal("toolbar title did not follow the selected plugin")
			}

			// Clicking 执行顺序 opens the split execution order view with pipeline stepper.
			if err := tt.Click("执行顺序"); err != nil {
				t.Fatalf("click 执行顺序: %v", err)
			}
			tt.Advance(20 * time.Millisecond)
			saveShot(tt, "order-"+theme+".png")
			if d.pluginSettings.view != "order" || !tt.HasText("前置拦截 (Guard)") {
				t.Fatalf("expected order view after sidebar click; view=%q", d.pluginSettings.view)
			}

			// Clicking 高级设置 opens the split advanced settings view.
			if err := tt.Click("高级设置"); err != nil {
				t.Fatalf("click 高级设置: %v", err)
			}
			tt.Advance(20 * time.Millisecond)
			saveShot(tt, "advanced-"+theme+".png")
			if d.pluginSettings.view != "advanced" || !tt.HasText("插件市场镜像") || !tt.HasText("手动安装与开发调试") {
				t.Fatalf("expected advanced view after sidebar click; view=%q", d.pluginSettings.view)
			}
			// All three fixture summaries contain this punctuation. Search puts
			// the featured entry back into the same grid as the other two.
			if err := tt.Click("插件市场"); err != nil {
				t.Fatal(err)
			}
			tt.Resize(1440, 860)
			tt.Advance(100 * time.Millisecond)
			saveShot(tt, "wide-marketplace-"+theme+".png")
			if err := tt.Click("搜索插件市场"); err != nil {
				t.Fatal(err)
			}
			tt.Type("。")
			tt.Advance(100 * time.Millisecond)
			saveShot(tt, "wide-grid-"+theme+".png")
			var previous ui.Rect
			for i, name := range []string{"文叔叔临时分享", "SyncClipboard 同步", "微信输入法剪贴板"} {
				card, ok := tt.AccessByRole(ui.RoleButton, name)
				if !ok || card.Bounds.W <= 0 || (i > 0 && (card.Bounds.Y != previous.Y || card.Bounds.X < previous.X+previous.W)) {
					t.Fatalf("expected three columns at 1440 DIP: %s %+v after %+v", name, card.Bounds, previous)
				}
				previous = card.Bounds
			}
		})
	}
}

func TestPluginAsyncInstallCancelAndConfigurableToast(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	installed := []api.PluginInfo{}
	installStarted := make(chan string, 4)
	installCanceled := make(chan string, 4)
	allowFinish := make(chan struct{}, 4)

	const (
		syncRepo  = "https://github.com/UniClipboard/unic-plugin-syncclipboard"
		shareRepo = "https://github.com/UniClipboard/unic-plugin-wenshushu"
	)

	syncSchema := json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"url":{"type":"string","title":"服务器地址"}},"required":["url"]}`)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "Test Mac", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		out := append([]api.PluginInfo(nil), installed...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1/plugins/{id}/settings", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.PluginSettings{
			Revision: "s-rev-1",
			Schema:   syncSchema,
			Values:   json.RawMessage(`{"url":"https://sync.example.com"}`),
		})
	})
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.PluginMarketplace{
			Version: 1,
			Source:  "remote",
			Plugins: []api.MarketplaceEntry{
				{
					ID:           "unic.syncclipboard",
					Name:         "SyncClipboard 同步",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "sync",
					Version:      "0.2.0",
					Summary:      "可配置的同步扩展。",
					Description:  "支持配置服务器地址与凭据。",
					Repository:   syncRepo,
					Capabilities: []string{"sync_backend"},
				},
				{
					ID:           "unic.wenshushu",
					Name:         "文叔叔临时分享",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "share",
					Version:      "0.1.0",
					Summary:      "免配置临时分享。",
					Description:  "无需配置，开箱即用。",
					ZeroConfig:   true,
					Repository:   shareRepo,
					Capabilities: []string{"action"},
				},
			},
		})
	})
	mux.HandleFunc("POST /v1/plugins/install", func(w http.ResponseWriter, r *http.Request) {
		var req api.PluginInstallRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Selection == nil || req.Selection.ID == "" || req.Selection.Version == "" {
			t.Error("v1 market request missing selection")
		}
		installStarted <- req.Repository
		select {
		case <-r.Context().Done():
			installCanceled <- req.Repository
			return
		case <-allowFinish:
		}
		var info api.PluginInfo
		if req.Repository == syncRepo {
			info = api.PluginInfo{
				ID:               "unic.syncclipboard",
				ImplementationID: "unic.syncclipboard",
				Version:          "0.2.0",
				Kind:             "go",
				Source:           "prebuilt",
				Repository:       syncRepo,
				Capabilities:     []string{"sync_backend"},
				HasSettings:      true,
				LiveStart:        true,
			}
		} else {
			info = api.PluginInfo{
				ID:               "unic.wenshushu",
				ImplementationID: "unic.wenshushu",
				Version:          "0.1.0",
				Kind:             "go",
				Source:           "prebuilt",
				Repository:       shareRepo,
				Capabilities:     []string{"action"},
				HasSettings:      false,
				LiveStart:        true,
			}
		}
		mu.Lock()
		installed = append(installed, info)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(api.HistoryPage{}) })
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(api.HistorySearchPage{}) })
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := NewDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	d.page = "plugins"
	d.pluginSettings.view = "marketplace"
	d.pluginSettings.marketSelected = "unic.syncclipboard"

	tt := ui.NewTesterWith(desktop.View, 1120, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	wait := func(label string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {

			tt.Advance(20 * time.Millisecond)
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s; texts=%v", label, tt.Texts())
	}

	wait("marketplace loaded", func() bool {
		return d.live.loaded && d.live.marketplaceLoaded && tt.HasText("SyncClipboard 同步") && tt.HasText("安装")
	})

	if err := tt.Click("SyncClipboard 同步"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 1. Start installing SyncClipboard; page must remain unblocked (can switch cards and navigate back).
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装: %v", err)
	}
	select {
	case repo := <-installStarted:
		if repo != syncRepo {
			t.Fatalf("unexpected repo started: %s", repo)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("install did not start")
	}
	wait("installing state and progress toast", func() bool {
		return !d.live.busy && tt.HasText("正在安装…") && tt.HasText("正在安装「SyncClipboard 同步」…") && tt.HasText("取消安装")
	})

	if err := tt.Click("返回列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// While installing, switch to another marketplace plugin card and verify it is interactive.
	if err := tt.Click("文叔叔临时分享"); err != nil {
		t.Fatalf("switch card during install: %v", err)
	}
	wait("switched to Wenshushu while SyncClipboard installs", func() bool {
		return d.pluginSettings.marketSelected == "unic.wenshushu" && tt.HasText("无需配置，开箱即用。")
	})
	// Switch back to SyncClipboard and cancel from the in-page cancel button.
	if err := tt.Click("返回列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("SyncClipboard 同步"); err != nil {
		t.Fatalf("switch back to SyncClipboard: %v", err)
	}
	wait("SyncClipboard detail visible with cancel button", func() bool {
		return d.pluginSettings.marketSelected == "unic.syncclipboard" && tt.HasText("正在安装…")
	})
	if err := tt.Click("取消安装"); err != nil {
		t.Fatalf("click in-page 取消安装: %v", err)
	}
	select {
	case repo := <-installCanceled:
		if repo != syncRepo {
			t.Fatalf("unexpected canceled repo: %s", repo)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server request context was not canceled")
	}
	wait("canceled toast shown and install button restored", func() bool {
		return d.pluginInstallTask("unic.syncclipboard") == nil && tt.HasText("已取消安装「SyncClipboard 同步」") && tt.HasText("安装")
	})

	// 2. Start installing again, navigate away to History, and cancel via the persistent progress toast.
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装 second time: %v", err)
	}
	select {
	case <-installStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("second install did not start")
	}
	wait("second install active", func() bool {
		return tt.HasText("正在安装「SyncClipboard 同步」…")
	})
	if err := tt.Click("历史"); err != nil {
		t.Fatalf("navigate to history during install: %v", err)
	}
	wait("on history page with progress toast", func() bool {
		return d.page == "history" && tt.HasText("正在安装「SyncClipboard 同步」…") && tt.HasText("取消安装")
	})
	if err := tt.Click("取消安装"); err != nil {
		t.Fatalf("cancel install from toast on history page: %v", err)
	}
	select {
	case <-installCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("toast cancel did not cancel server request")
	}
	wait("toast cancel completed", func() bool {
		return d.pluginInstallTask("unic.syncclipboard") == nil && tt.HasText("已取消安装「SyncClipboard 同步」")
	})

	// 3. Start installing configurable plugin, stay on History, let install finish, and click 前往配置 in the completion toast.
	d.page = "plugins"
	d.pluginSettings.view = "marketplace"
	d.pluginSettings.marketSelected = "unic.syncclipboard"
	d.pluginSettings.marketDetailOpen = true
	d.live.wake()
	tt.Frame()
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装 third time: %v", err)
	}
	select {
	case <-installStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("third install did not start")
	}
	if err := tt.Click("历史"); err != nil {
		t.Fatalf("return to history: %v", err)
	}
	wait("on history while installing", func() bool { return d.page == "history" })
	allowFinish <- struct{}{}
	wait("completion toast with configure entry on history page", func() bool {
		return d.pluginInstallTask("unic.syncclipboard") == nil &&
			tt.HasText("已安装「SyncClipboard 同步」。") &&
			tt.HasText("前往配置")
	})
	if err := tt.Click("前往配置"); err != nil {
		t.Fatalf("click 前往配置 in toast: %v", err)
	}
	wait("navigated to plugin configuration page", func() bool {
		return d.page == "plugins" &&
			d.pluginSettings.id == "unic.syncclipboard" && tt.HasText("插件设置") && tt.HasText("服务器地址")
	})

	// 4. Verify zero-config plugin completion toast omits 前往配置.
	d.pluginSettings.id = ""
	d.pluginSettings.view = "marketplace"
	d.pluginSettings.marketSelected = "unic.wenshushu"
	d.pluginSettings.marketDetailOpen = true
	d.live.wake()
	tt.Frame()
	if err := tt.Click("安装"); err != nil {
		t.Fatalf("click 安装 for wenshushu: %v", err)
	}
	select {
	case <-installStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("wenshushu install did not start")
	}
	allowFinish <- struct{}{}
	wait("wenshushu completion toast without configure action", func() bool {
		return d.pluginInstallTask("unic.wenshushu") == nil && tt.HasText("已安装「文叔叔临时分享」。")
	})
	if tt.HasText("前往配置") {
		t.Fatal("zero-config plugin toast unexpectedly showed 前往配置")
	}
}

// TestCaptureAsyncPluginInstallRecording renders a 20 FPS frame sequence
// demonstrating non-blocking async plugin installation, cross-page cancellation,
// configurable completion toast ("前往配置"), and zero-config completion toast.
// Opt-in via UNIC_PLUGIN_INSTALL_RECORD_DIR.
func TestCaptureAsyncPluginInstallRecording(t *testing.T) {
	outDir := os.Getenv("UNIC_PLUGIN_INSTALL_RECORD_DIR")
	if outDir == "" {
		t.Skip("set UNIC_PLUGIN_INSTALL_RECORD_DIR to record async plugin install evidence frames")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	sock := filepath.Join(dir, "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	installed := []api.PluginInfo{}
	installStarted := make(chan string, 4)
	installCanceled := make(chan string, 4)
	allowFinish := make(chan struct{}, 4)

	const (
		syncRepo  = "https://github.com/UniClipboard/unic-plugin-syncclipboard"
		shareRepo = "https://github.com/UniClipboard/unic-plugin-wenshushu"
	)
	syncSchema := json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"url":{"type":"string","title":"服务器地址","description":"SyncClipboard 兼容服务地址"},"token":{"type":"string","title":"访问令牌","writeOnly":true}},"required":["url"]}`)

	nowMs := time.Now().UnixMilli()
	sampleItems := []api.HistorySearchHit{
		{
			Item: api.HistoryItem{
				ID:         "h-1",
				Revision:   1,
				Kind:       "text",
				Origin:     "local_system",
				CreatedAt:  nowMs - 120_000,
				TotalBytes: 96,
				Tags:       []string{"builtin:text"},
				Parts:      []api.HistoryPart{{Available: true, Kind: "representation", MIME: "text/plain", Size: 96}},
			},
			Preview: engineapi.HistorySearchPreview{Text: "Unic 异步插件安装方案评审纪要"},
		},
		{
			Item: api.HistoryItem{
				ID:         "h-2",
				Revision:   1,
				Kind:       "text",
				Origin:     "local_system",
				CreatedAt:  nowMs - 600_000,
				TotalBytes: 44,
				Tags:       []string{"builtin:text", "builtin:link"},
				Parts:      []api.HistoryPart{{Available: true, Kind: "representation", MIME: "text/plain", Size: 44}},
			},
			Preview: engineapi.HistorySearchPreview{Text: "https://github.com/UniClipboard/unic-plugins"},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "MacBook Pro", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		out := append([]api.PluginInfo(nil), installed...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1/plugins/{id}/settings", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.PluginSettings{
			Revision: "s-rev-1",
			Schema:   syncSchema,
			Values:   json.RawMessage(`{"url":"https://sync.example.com"}`),
		})
	})
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.PluginMarketplace{
			Version: 1,
			Source:  "remote",
			Plugins: []api.MarketplaceEntry{
				{
					ID:           "unic.syncclipboard",
					Name:         "SyncClipboard 同步",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "sync",
					Version:      "0.2.0",
					Summary:      "通过 SyncClipboard 客户端双向同步文字和图片。",
					Description:  "为兼容客户端提供文字和图片同步，安装后需配置服务地址与访问令牌。",
					Highlights:   []string{"独立同步插件", "支持配置服务地址与令牌"},
					HowTo:        []string{"安装插件后点击「前往配置」", "填写服务地址与令牌并启用"},
					Privacy:      "凭据仅加密保存在本地配置文件。",
					Repository:   syncRepo,
					Capabilities: []string{"sync_backend"},
				},
				{
					ID:           "unic.wenshushu",
					Name:         "文叔叔临时分享",
					Author:       "Unic 官方",
					Official:     true,
					Category:     "share",
					Version:      "0.1.1",
					Summary:      "一键生成 24 小时有效的临时下载链接。",
					Description:  "无需配置，选中任意剪贴板条目即可一键分享。",
					Highlights:   []string{"免配置开箱即用", "支持文本、图片与文件"},
					HowTo:        []string{"选中任意剪贴板条目", "点击动作菜单中的「通过文叔叔临时分享」"},
					Privacy:      "仅在主动触发动作时上传所选内容。",
					ZeroConfig:   true,
					Repository:   shareRepo,
					Capabilities: []string{"action"},
				},
			},
		})
	})
	mux.HandleFunc("POST /v1/plugins/install", func(w http.ResponseWriter, r *http.Request) {
		var req api.PluginInstallRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		installStarted <- req.Repository
		select {
		case <-r.Context().Done():
			installCanceled <- req.Repository
			return
		case <-allowFinish:
		}
		var info api.PluginInfo
		if req.Repository == syncRepo {
			info = api.PluginInfo{
				ID:               "unic.syncclipboard",
				ImplementationID: "unic.syncclipboard",
				Name:             "SyncClipboard 同步",
				Version:          "0.2.0",
				Kind:             "go",
				Source:           "prebuilt",
				Repository:       syncRepo,
				Capabilities:     []string{"sync_backend"},
				HasSettings:      true,
				LiveStart:        true,
			}
		} else {
			info = api.PluginInfo{
				ID:               "unic.wenshushu",
				ImplementationID: "unic.wenshushu",
				Name:             "文叔叔临时分享",
				Version:          "0.1.1",
				Kind:             "go",
				Source:           "prebuilt",
				Repository:       shareRepo,
				Capabilities:     []string{"action"},
				HasSettings:      false,
				LiveStart:        true,
			}
		}
		mu.Lock()
		installed = append(installed, info)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{sampleItems[0].Item, sampleItems[1].Item}})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: sampleItems})
	})
	mux.HandleFunc("GET /v1/history/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "h-1":
			_, _ = w.Write([]byte("Unic 异步插件安装方案评审纪要\n1. 插件安装异步执行，不阻塞当前页面\n2. 安装完成后通过 Toast 通知，可配置插件提供「前往配置」入口\n3. 安装过程中支持在页内或 Toast 随时取消"))
		default:
			_, _ = w.Write([]byte("https://github.com/UniClipboard/unic-plugins"))
		}
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]string{"builtin:text", "builtin:link"})
	})
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := NewDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	d.page = "plugins"
	d.pluginSettings.view = "marketplace"
	d.pluginSettings.marketSelected = "unic.syncclipboard"

	tt := ui.NewTesterWith(desktop.View, 1100, 720, ui.TesterOptions{})
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})

	wait := func(label string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {

			tt.Advance(20 * time.Millisecond)
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s", label)
	}
	wait("initial load", func() bool {
		return d.live.loaded && d.live.marketplaceLoaded && tt.HasText("SyncClipboard 同步") && tt.HasText("安装")
	})
	tt.Advance(300 * time.Millisecond)

	const frameStep = 50 * time.Millisecond // 20 FPS
	frameIdx := 0
	curX, curY := float32(550), float32(360)

	drawCursor := func(dst *image.RGBA, x, y float32, ripple float32) {
		b := dst.Bounds()
		blend := func(px, py int, c color.RGBA) {
			if px < b.Min.X || px >= b.Max.X || py < b.Min.Y || py >= b.Max.Y {
				return
			}
			bg := dst.RGBAAt(px, py)
			a := float64(c.A) / 255.0
			dst.SetRGBA(px, py, color.RGBA{
				R: uint8(float64(c.R)*a + float64(bg.R)*(1-a)),
				G: uint8(float64(c.G)*a + float64(bg.G)*(1-a)),
				B: uint8(float64(c.B)*a + float64(bg.B)*(1-a)),
				A: 255,
			})
		}
		if ripple > 0 {
			r := 8 + ripple*16
			alpha := uint8(max(0, (1-ripple)*180))
			for dy := -int(r) - 2; dy <= int(r)+2; dy++ {
				for dx := -int(r) - 2; dx <= int(r)+2; dx++ {
					dist := math.Hypot(float64(dx), float64(dy))
					if math.Abs(dist-float64(r)) <= 1.6 {
						blend(int(x)+dx, int(y)+dy, color.RGBA{R: 37, G: 99, B: 235, A: alpha})
					}
				}
			}
		}
		// Soft circular pointer dot with white halo + dark border for high contrast on any surface.
		for dy := -9; dy <= 9; dy++ {
			for dx := -9; dx <= 9; dx++ {
				dist := math.Hypot(float64(dx), float64(dy))
				if dist <= 5.5 {
					blend(int(x)+dx, int(y)+dy, color.RGBA{R: 29, G: 78, B: 216, A: 235})
				} else if dist <= 7.5 {
					blend(int(x)+dx, int(y)+dy, color.RGBA{R: 255, G: 255, B: 255, A: 245})
				} else if dist <= 8.5 {
					blend(int(x)+dx, int(y)+dy, color.RGBA{R: 15, G: 23, B: 42, A: 90})
				}
			}
		}
	}

	snap := func(ripple float32) {

		src := tt.Image()
		dst := image.NewRGBA(src.Bounds())
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
		drawCursor(dst, curX, curY, ripple)
		f, err := os.Create(filepath.Join(outDir, fmt.Sprintf("frame-%04d.png", frameIdx)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, dst); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
		frameIdx++
	}

	hold := func(frames int) {
		for range frames {
			tt.Advance(frameStep)
			snap(0)
		}
	}

	moveAndClick := func(target string) {
		t.Helper()
		var rect ui.Rect
		if info, ok := tt.AccessByRole(ui.RoleButton, target); ok {
			rect = info.Bounds
		} else if info, ok := tt.AccessNamed(target); ok {
			rect = info.Bounds
		} else if r, ok := tt.Find(target); ok {
			rect = r
		} else {
			t.Fatalf("recording target %q not found; texts=%v", target, tt.Texts())
		}
		tx, ty := rect.X+rect.W/2, rect.Y+rect.H/2
		const steps = 8
		sx, sy := curX, curY
		for i := 1; i <= steps; i++ {
			p := float32(i) / steps
			ease := 1 - (1-p)*(1-p)
			curX = sx + (tx-sx)*ease
			curY = sy + (ty-sy)*ease
			tt.MoveTo(ui.Point{X: curX, Y: curY})
			tt.Advance(frameStep)
			snap(0)
		}
		tt.Press(ui.Point{X: tx, Y: ty}, 0)
		tt.Advance(frameStep)
		snap(0.25)
		tt.Release(ui.Point{X: tx, Y: ty})
		tt.Advance(frameStep)
		snap(0.6)
		tt.Advance(frameStep)
		snap(0.95)
	}

	// Scene 1: Marketplace overview (0.7s)
	hold(14)

	moveAndClick("SyncClipboard 同步")
	// Scene 2: Click "安装" on SyncClipboard -> async install starts, page stays completely interactive
	moveAndClick("安装")
	<-installStarted
	hold(16)

	moveAndClick("返回列表")
	// Prove non-blocking: switch to Wenshushu card while SyncClipboard installs in background
	moveAndClick("文叔叔临时分享")
	hold(18)

	// Navigate away to History while SyncClipboard is still installing -> persistent progress toast stays visible
	moveAndClick("历史")
	hold(20)

	// Scene 3: Cancel installation directly from the toast on History page
	moveAndClick("取消安装")
	<-installCanceled
	wait("canceled toast", func() bool {
		return d.pluginInstallTask("unic.syncclipboard") == nil && tt.HasText("已取消安装「SyncClipboard 同步」")
	})
	hold(26)

	// Scene 4: Navigate back to Plugins workspace via Activity Rail,
	// open Marketplace, install SyncClipboard, return to History, complete -> click "前往配置".
	moveAndClick("插件")
	wait("plugins opened", func() bool { return d.page == "plugins" })
	hold(6)
	moveAndClick("插件市场")
	wait("marketplace reopened", func() bool {
		return d.page == "plugins" && d.pluginSettings.view == "marketplace" && tt.HasText("SyncClipboard 同步")
	})
	moveAndClick("SyncClipboard 同步")
	wait("syncclipboard selected", func() bool { return d.pluginSettings.marketSelected == "unic.syncclipboard" && tt.HasText("安装") })
	hold(8)

	moveAndClick("安装")
	<-installStarted
	hold(12)

	moveAndClick("历史")
	hold(18)

	// Complete SyncClipboard installation while user is browsing History
	allowFinish <- struct{}{}
	wait("syncclipboard completion toast", func() bool {
		return d.pluginInstallTask("unic.syncclipboard") == nil && tt.HasText("前往配置")
	})
	hold(24)

	// Click "前往配置" in the toast -> jumps directly to SyncClipboard settings page
	moveAndClick("前往配置")
	wait("syncclipboard settings loaded", func() bool {
		return d.page == "plugins" && d.pluginSettings.id == "unic.syncclipboard" && tt.HasText("服务器地址")
	})
	hold(28)

	// Scene 5: Contrast with zero-config plugin (Wenshushu) -> completion toast has no "前往配置"
	moveAndClick("插件市场")
	wait("marketplace for wenshushu", func() bool { return d.pluginSettings.view == "marketplace" && tt.HasText("文叔叔临时分享") })
	moveAndClick("文叔叔临时分享")
	wait("wenshushu detail selected", func() bool { return d.pluginSettings.marketSelected == "unic.wenshushu" && tt.HasText("安装") })
	hold(8)

	moveAndClick("安装")
	<-installStarted
	hold(16)

	allowFinish <- struct{}{}
	wait("wenshushu completion toast", func() bool {
		return d.pluginInstallTask("unic.wenshushu") == nil && tt.HasText("已安装「文叔叔临时分享」。")
	})
	hold(30)

	t.Logf("captured %d frames into %s", frameIdx, outDir)
}

func TestPluginMarketplacePersistentCacheSWRAndLazyLoading(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "unic.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	cacheFile := filepath.Join(dir, "marketplace-cache.json")
	writeDiskCache := func(cat api.PluginMarketplace) {
		raw, err := json.Marshal(cat)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cacheFile, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readDiskCache := func() (api.PluginMarketplace, bool) {
		raw, err := os.ReadFile(cacheFile)
		if err != nil {
			return api.PluginMarketplace{}, false
		}
		var cat api.PluginMarketplace
		if err := json.Unmarshal(raw, &cat); err != nil || cat.Version == 0 {
			return api.PluginMarketplace{}, false
		}
		cat.Source = "cache"
		cat.Warning = ""
		return cat, true
	}

	makeCatalog := func(ver string, extra bool) api.PluginMarketplace {
		plugins := []api.MarketplaceEntry{
			{
				ID:           "unic.wenshushu",
				Name:         "文叔叔临时分享",
				Author:       "Unic 官方",
				Official:     true,
				Category:     "share",
				Version:      ver,
				Summary:      "一键生成约 24 小时有效的临时下载链接。",
				Description:  "无需登录账号、无需配置。",
				ZeroConfig:   true,
				Repository:   "https://github.com/UniClipboard/unic-plugin-wenshushu",
				Capabilities: []string{"action"},
			},
			{
				ID:           "unic.wormhole",
				Name:         "Wormhole 临时分享",
				Author:       "Unic 官方",
				Official:     true,
				Category:     "share",
				Version:      "0.1.0",
				Summary:      "端到端加密的临时下载链接。",
				ZeroConfig:   true,
				Repository:   "https://github.com/UniClipboard/unic-plugin-wormhole",
				Capabilities: []string{"action"},
			},
		}
		if extra {
			plugins = append(plugins, api.MarketplaceEntry{
				ID:           "unic.syncclipboard",
				Name:         "SyncClipboard 同步",
				Author:       "Unic 官方",
				Category:     "sync",
				Version:      "0.2.0",
				Summary:      "通过 SyncClipboard 客户端双向同步。",
				Repository:   "https://github.com/UniClipboard/unic-plugin-syncclipboard",
				Capabilities: []string{"sync_backend"},
			})
		}
		return api.PluginMarketplace{
			Version: 2,
			Source:  "remote",
			Plugins: plugins,
		}
	}

	var mu sync.Mutex
	remoteCatalog := makeCatalog("0.1.0", false)
	remoteFail := false
	remoteGate := make(chan struct{})
	remoteStarted := make(chan struct{}, 16)
	cacheOnlyHits := 0
	refreshHits := 0

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "svc-1", Name: "Test Mac", Peers: []api.PeerStatus{}, Pending: []api.PendingPeer{}})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-1", Config: config.Default()})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.PluginInfo{})
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Action{}) })
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{}) })
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: []api.HistorySearchHit{}})
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]string{}) })
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]api.Candidate{}) })
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		cacheOnly := r.URL.Query().Get("cache_only") == "1"
		refresh := r.URL.Query().Get("refresh") == "1"
		if cacheOnly && !refresh {
			mu.Lock()
			cacheOnlyHits++
			cached, ok := readDiskCache()
			mu.Unlock()
			if !ok {
				_ = json.NewEncoder(w).Encode(api.PluginMarketplace{Source: "cache"})
				return
			}
			_ = json.NewEncoder(w).Encode(cached)
			return
		}

		mu.Lock()
		refreshHits++
		gate := remoteGate
		mu.Unlock()
		select {
		case remoteStarted <- struct{}{}:
		default:
		}
		if gate != nil {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}

		mu.Lock()
		fail := remoteFail
		cat := remoteCatalog
		cached, hasCache := readDiskCache()
		if !fail {
			writeDiskCache(cat)
		}
		mu.Unlock()

		if fail {
			if hasCache {
				cached.Warning = "未能连接在线插件市场，当前展示上次缓存目录。"
				_ = json.NewEncoder(w).Encode(cached)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(cat)
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	shotDir := os.Getenv("UNIC_MARKETPLACE_CACHE_SHOTS")
	saveShot := func(tt *ui.Tester, name string) {
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := png.Encode(&out, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shotDir, name), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	waitCond := func(tt *ui.Tester, label string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Advance(20 * time.Millisecond)
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s; texts=%v", label, tt.Texts())
	}

	// Phase 1: Cold start with NO disk cache -> reusable lazy-loading skeleton animation -> remote loads & persists cache.
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	desktop1 := NewDesktop(ctx1, api.NewClient(sock))
	defer desktop1.Close()
	d1 := desktop1.d
	d1.theme = "light"
	d1.page = "plugins"

	tt1 := ui.NewTesterWith(desktop1.View, 1120, 760, ui.TesterOptions{Dark: false})
	tt1.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})

	select {
	case <-remoteStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("cold visit did not start remote fetch after cache miss")
	}

	// Within the anti-flash delay or during cold load, empty state "无匹配插件" must never appear.
	if tt1.HasText("无匹配插件") {
		t.Fatalf("cold loading must not show empty state: %v", tt1.Texts())
	}

	// After 120ms threshold, reusable skeleton animation must appear and animate across frames.
	time.Sleep(140 * time.Millisecond)
	d1.publishView()
	waitCond(tt1, "cold skeleton visible", func() bool {
		_, ok := tt1.AccessByRole(ui.RoleStatus, "正在加载插件市场…")
		return ok
	})
	if tt1.HasText("无匹配插件") {
		t.Fatalf("skeleton phase must not show empty state: %v", tt1.Texts())
	}
	saveShot(tt1, "01-cold-skeleton-light.png")

	var skelFrame1, skelFrame2 bytes.Buffer
	if err := png.Encode(&skelFrame1, tt1.Image()); err != nil {
		t.Fatal(err)
	}
	tt1.Advance(320 * time.Millisecond)
	if err := png.Encode(&skelFrame2, tt1.Image()); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(skelFrame1.Bytes(), skelFrame2.Bytes()) {
		t.Fatal("expected cold skeleton shimmer animation to advance across frames")
	}

	// Also capture dark-theme cold skeleton if screenshot export is enabled.
	if shotDir != "" {
		d1.theme = "dark"
		d1.publishView()
		tt1.Advance(200 * time.Millisecond)
		saveShot(tt1, "02-cold-skeleton-dark.png")
		d1.theme = "light"
		d1.publishView()
		tt1.Advance(40 * time.Millisecond)
	}

	// Release cold remote fetch -> skeleton disappears, real cards appear, disk cache persisted.
	close(remoteGate)
	waitCond(tt1, "cold remote loaded", func() bool {
		return d1.live.marketplaceLoaded && !d1.live.marketplaceLoading && tt1.HasText("文叔叔临时分享") && tt1.HasText("Unic 官方 · v0.1.0")
	})
	if _, ok := tt1.AccessByRole(ui.RoleStatus, "正在加载插件市场…"); ok {
		t.Fatal("skeleton status must disappear once loaded")
	}
	tt1.Advance(220 * time.Millisecond)
	saveShot(tt1, "03-loaded-remote-v010.png")
	desktop1.Close()

	// Phase 2: Fresh Desktop launch (restart) with persistent disk cache (v0.1.0),
	// while remote already has newer v0.2.0 + 3rd plugin and is initially blocked.
	mu.Lock()
	remoteCatalog = makeCatalog("0.2.0", true)
	remoteGate = make(chan struct{})
	mu.Unlock()

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	desktop2 := NewDesktop(ctx2, api.NewClient(sock))
	defer desktop2.Close()
	d2 := desktop2.d
	d2.theme = "light"
	d2.page = "plugins"

	tt2 := ui.NewTesterWith(desktop2.View, 1120, 760, ui.TesterOptions{Dark: false})
	tt2.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})

	// Cached v0.1.0 must render immediately even while silent remote fetch is still blocked!
	waitCond(tt2, "immediate persisted cache display", func() bool {
		return d2.live.marketplaceLoaded && !d2.live.marketplaceLoading && tt2.HasText("Unic 官方 · v0.1.0")
	})
	if _, ok := tt2.AccessByRole(ui.RoleStatus, "正在加载插件市场…"); ok {
		t.Fatal("persisted cache hit must not show loading skeleton")
	}
	if btn, ok := tt2.AccessByRole(ui.RoleButton, "检查更新"); !ok || btn.Disabled {
		t.Fatalf("silent background refresh must keep 检查更新 button enabled: ok=%v btn=%+v", ok, btn)
	}
	select {
	case <-remoteStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("expected silent background refresh to start after showing persisted cache")
	}

	// Release silent remote fetch -> replaces disk cache and updates displayed UI to v0.2.0 + SyncClipboard!
	mu.Lock()
	gate2 := remoteGate
	mu.Unlock()
	close(gate2)
	waitCond(tt2, "silent refresh replaced cache and UI", func() bool {
		return !d2.live.marketplaceSilentRefreshing && tt2.HasText("Unic 官方 · v0.2.0") && tt2.HasText("SyncClipboard 同步")
	})
	saveShot(tt2, "04-silent-refreshed-v020.png")

	// Verify disk cache was replaced with v0.2.0.
	mu.Lock()
	diskAfterSilent, ok := readDiskCache()
	mu.Unlock()
	if !ok || len(diskAfterSilent.Plugins) != 3 || diskAfterSilent.Plugins[0].Version != "0.2.0" {
		t.Fatalf("disk cache was not updated after silent refresh: ok=%v cat=%+v", ok, diskAfterSilent)
	}

	// Phase 3: Intra-marketplace interactions (category filter, open/close card detail) must NOT trigger extra refreshes.
	mu.Lock()
	hitsBeforeIntra := refreshHits
	mu.Unlock()
	if err := tt2.Click("分享与导出"); err != nil {
		t.Fatal(err)
	}
	tt2.Advance(60 * time.Millisecond)
	if err := tt2.Click("全部"); err != nil {
		t.Fatal(err)
	}
	tt2.Advance(60 * time.Millisecond)
	if err := tt2.Click("文叔叔临时分享"); err != nil {
		t.Fatal(err)
	}
	tt2.Advance(60 * time.Millisecond)
	if err := tt2.Click("返回列表"); err != nil {
		t.Fatal(err)
	}
	tt2.Advance(60 * time.Millisecond)
	mu.Lock()
	hitsAfterIntra := refreshHits
	mu.Unlock()
	if hitsAfterIntra != hitsBeforeIntra {
		t.Fatalf("intra-marketplace actions must not re-fetch remote: before=%d after=%d", hitsBeforeIntra, hitsAfterIntra)
	}

	// Phase 4: Subsequent visit (leave to another plugin & come back) immediately shows cached v0.2.0
	// and silently fetches latest v0.3.0 to replace old cache and displayed content.
	mu.Lock()
	remoteCatalog = makeCatalog("0.3.0", true)
	remoteGate = make(chan struct{})
	mu.Unlock()

	if err := tt2.Click("智能预览"); err != nil {
		t.Fatalf("navigate away to builtin plugin: %v", err)
	}
	tt2.Advance(60 * time.Millisecond)
	if err := tt2.Click("插件市场"); err != nil {
		t.Fatalf("revisit marketplace: %v", err)
	}
	// Cached v0.2.0 stays immediately visible while silent refresh for v0.3.0 is in flight.
	tt2.Advance(40 * time.Millisecond)
	if !tt2.HasText("Unic 官方 · v0.2.0") {
		t.Fatalf("revisit must immediately show cached content: %v", tt2.Texts())
	}
	select {
	case <-remoteStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("revisiting marketplace did not trigger silent background refresh")
	}
	mu.Lock()
	gate3 := remoteGate
	mu.Unlock()
	close(gate3)
	waitCond(tt2, "revisit silent refresh updated UI to v0.3.0", func() bool {
		return !d2.live.marketplaceSilentRefreshing && tt2.HasText("Unic 官方 · v0.3.0")
	})

	// Phase 5: Revisit from another workspace page (History -> Plugins) when remote fails silently:
	// keeps cached v0.3.0 intact and shows ZERO warning/error toast.
	mu.Lock()
	remoteFail = true
	remoteGate = nil
	mu.Unlock()

	d2.switchWorkspace("history")
	tt2.Advance(60 * time.Millisecond)
	d2.switchWorkspace("plugins")
	waitCond(tt2, "silent failure revisit settles cleanly", func() bool {
		return d2.page == "plugins" && !d2.live.marketplaceSilentRefreshing && tt2.HasText("Unic 官方 · v0.3.0")
	})
	if tt2.HasText("未能连接在线插件市场") || tt2.HasText("未能加载插件市场目录") {
		t.Fatalf("silent background refresh failure must not show warning toast while cache is displayed: %v", tt2.Texts())
	}

	// Phase 6: Explicit "检查更新" click surfaces warning when offline, and updates when online.
	if err := tt2.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新: %v", err)
	}
	waitCond(tt2, "explicit refresh shows offline fallback warning", func() bool {
		return !d2.live.marketplaceLoading && tt2.HasText("未能连接在线插件市场，当前展示上次缓存目录。")
	})

	mu.Lock()
	remoteFail = false
	remoteCatalog = makeCatalog("0.4.0", true)
	mu.Unlock()
	if err := tt2.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新 online: %v", err)
	}
	waitCond(tt2, "explicit refresh updates to v0.4.0", func() bool {
		return !d2.live.marketplaceLoading && tt2.HasText("Unic 官方 · v0.4.0")
	})

	mu.Lock()
	gotCacheHits := cacheOnlyHits
	gotRefreshHits := refreshHits
	mu.Unlock()
	if gotCacheHits < 2 || gotRefreshHits < 5 {
		t.Fatalf("unexpected hit counts: cacheOnlyHits=%d refreshHits=%d", gotCacheHits, gotRefreshHits)
	}
}
