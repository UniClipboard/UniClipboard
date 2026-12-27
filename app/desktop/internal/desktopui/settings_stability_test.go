package desktopui

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

func TestSettingsAndPluginsAvoidFastBusyFlicker(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "unic-set-stable-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var mu sync.Mutex
	curCfg := config.Default()
	rev := 1
	var saveGate chan struct{}
	var saveCalls atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Status{ID: "local-id", Name: "MacBook Pro"})
	})
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		c := curCfg
		rStr := string(rune('0' + rev))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(config.State{Revision: "rev-" + rStr, Config: c})
	})
	mux.HandleFunc("PUT /v1/config", func(w http.ResponseWriter, r *http.Request) {
		saveCalls.Add(1)
		var request struct {
			TOML string `json:"toml"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		gate := saveGate
		mu.Unlock()
		if gate != nil {
			<-gate
		}
		next, err := config.Parse([]byte(request.TOML))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		curCfg = next
		rev++
		rStr := string(rune('0' + rev))
		out := config.State{Revision: "rev-" + rStr, Config: curCfg}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /v1/actions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"actions": []api.Action{}})
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.PluginInfo{})
	})
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.SyncBackendInfo{
			{ID: "builtin.tailcat", ImplementationID: "builtin.tailcat", TransportKind: "peer_sessions", State: "running", Pairing: true},
		})
	})
	mux.HandleFunc("GET /v1/history/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]string{})
	})
	mux.HandleFunc("GET /v1/candidates", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.Candidate{})
	})
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /v1/history/search/counts", func(w http.ResponseWriter, r *http.Request) {
		var req engineapi.HistorySearchCountsRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"counts": make([]uint64, len(req.Queries))})
	})
	mux.HandleFunc("POST /v1/history/search/candidates", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{}})
	})
	mux.HandleFunc("GET /v1/history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistoryPage{Items: []api.HistoryItem{}, Revision: 1})
	})
	mux.HandleFunc("POST /v1/history/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.HistorySearchPage{Hits: []api.HistorySearchHit{}, HistoryRevision: 1})
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := NewDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	live := d.live
	d.page = "settings"
	d.settings.Value = "sync"

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 720, ui.TesterOptions{})
	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	waitFor("initial settings loaded", func() bool {
		return live.loaded && !live.loading
	})
	tt.Frame()

	clickSwitch := func(label string) {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleSwitch, label)
		if !ok {
			t.Fatalf("missing switch %q", label)
		}
		tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	}

	// Sync writes can flash or move sibling controls, undo an optimistic change,
	// accept duplicate input, or put the LAN Direct switch below the fold.
	baselineImg := cloneRGBA(tt.Image())
	siblingBefore, ok := tt.AccessByRole(ui.RoleSwitch, "使用历史时同步")
	if !ok {
		t.Fatal("missing sibling switch 使用历史时同步")
	}
	filesBefore, ok := tt.AccessByRole(ui.RoleSwitch, "同步文件")
	if !ok {
		t.Fatal("missing sibling switch 同步文件")
	}
	lanBefore, ok := tt.AccessByRole(ui.RoleSwitch, "局域网直传")
	if !ok || !lanBefore.Checked || lanBefore.Bounds.Y+lanBefore.Bounds.H > 720 {
		t.Fatalf("LAN Direct switch must default on and fit the first viewport: %+v", lanBefore)
	}

	mu.Lock()
	saveGate = make(chan struct{})
	mu.Unlock()

	clickSwitch("自动同步")
	live.busySince = time.Now().Add(5 * time.Second)
	tt.Frame()
	inflightImg := cloneRGBA(tt.Image())

	if !live.busy || live.showBusy() {
		t.Fatalf("expected fast busy window, got busy=%v showBusy=%v", live.busy, live.showBusy())
	}
	autoSw, _ := tt.AccessByRole(ui.RoleSwitch, "自动同步")
	if autoSw.Checked || autoSw.Disabled {
		t.Fatalf("toggled switch bounced or disabled in-flight: checked=%v disabled=%v", autoSw.Checked, autoSw.Disabled)
	}
	for _, pair := range []struct {
		label  string
		before ui.Rect
	}{
		{"使用历史时同步", siblingBefore.Bounds},
		{"同步文件", filesBefore.Bounds},
		{"局域网直传", lanBefore.Bounds},
	} {
		n, ok := tt.AccessByRole(ui.RoleSwitch, pair.label)
		if !ok || n.Disabled || n.Bounds != pair.before {
			t.Fatalf("sibling switch %q flickered or moved: ok=%v disabled=%v bounds=%+v want=%+v", pair.label, ok, n.Disabled, n.Bounds, pair.before)
		}
		if !regionPixelsEqual(baselineImg, inflightImg, pair.before) {
			t.Fatalf("sibling switch %q pixels flickered during <120ms config save", pair.label)
		}
	}

	// Concurrent toggle of sibling while busy must be ignored.
	clickSwitch("同步文件")
	clickSwitch("局域网直传")
	if !live.config.Config.Sync.Files {
		t.Fatal("concurrent sibling switch click bypassed busy guard")
	}
	if !live.config.Config.Sync.LanDirect.Enabled {
		t.Fatal("concurrent LAN Direct switch click bypassed busy guard")
	}

	close(saveGate)
	waitFor("sync config save completed", func() bool { return !live.busy && !live.loading })
	if saveCalls.Load() != 1 {
		t.Fatalf("expected 1 PUT /v1/config call, got %d", saveCalls.Load())
	}

	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(300 * time.Millisecond)
	siblingBefore, ok = tt.AccessByRole(ui.RoleSwitch, "同步文件")
	if !ok {
		t.Fatal("missing sibling file sync switch")
	}
	limitBaseline := cloneRGBA(tt.Image())
	limit, ok := tt.AccessByRole(ui.RolePopUpButton, "跨网文件同步上限")
	if !ok || limit.Value != "100 MiB（默认）" {
		t.Fatalf("default file limit control = %+v", limit)
	}
	mu.Lock()
	saveGate = make(chan struct{})
	mu.Unlock()
	tt.Press(ui.Point{X: limit.Bounds.X + limit.Bounds.W/2, Y: limit.Bounds.Y + limit.Bounds.H/2}, 0)
	tt.Release(ui.Point{X: limit.Bounds.X + limit.Bounds.W/2, Y: limit.Bounds.Y + limit.Bounds.H/2})
	// A refresh can dismiss the list, reset keyboard focus, or leave a stale save callback.
	refreshedRestore := !live.config.Config.Sync.OnRestore
	live.config.Config.Sync.OnRestore = refreshedRestore
	d.applyLive()
	tt.Frame()
	for range 6 {
		if option, ok := tt.AccessByRole(ui.RoleListItem, "禁用（0）"); ok && option.Focused {
			break
		}
		tt.Key(0, ui.KeyUp)
	}
	if option, ok := tt.AccessByRole(ui.RoleListItem, "禁用（0）"); !ok || !option.Focused {
		t.Fatal("keyboard navigation did not reach 禁用（0）")
	}
	tt.Key(0, ui.KeyEnter)
	live.busySince = time.Now().Add(5 * time.Second)
	tt.Frame()
	limit, ok = tt.AccessByRole(ui.RolePopUpButton, "跨网文件同步上限")
	if !ok || limit.Value != "禁用（0）" || limit.Disabled || live.config.Config.Sync.CrossNetworkFileMaxBytes != 0 {
		t.Fatalf("disabled cross-network files did not update in place: %+v", limit)
	}
	// The exiting listbox overlaps this switch in the retained renderer.
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(300 * time.Millisecond)
	sibling, ok := tt.AccessByRole(ui.RoleSwitch, "同步文件")
	if !ok || sibling.Disabled || sibling.Bounds != siblingBefore.Bounds ||
		!regionPixelsEqual(limitBaseline, tt.Image(), siblingBefore.Bounds) {
		t.Fatalf("file sync switch flickered during file-limit save: %+v", sibling)
	}
	close(saveGate)
	waitFor("disabled cross-network files saved", func() bool { return !live.busy })
	mu.Lock()
	savedFileLimit := curCfg.Sync.CrossNetworkFileMaxBytes
	savedRestore := curCfg.Sync.OnRestore
	mu.Unlock()
	if savedRestore != refreshedRestore {
		t.Fatal("file limit save overwrote the refreshed sync-on-restore setting")
	}
	if savedFileLimit != 0 || saveCalls.Load() != 2 {
		t.Fatalf("saved file limit = %d, save calls = %d", savedFileLimit, saveCalls.Load())
	}

	// 2. Plugins: toggling a built-in plugin switch in the header must not flash unrelated "检查更新" toolbar button.
	d.page = "plugins"
	d.pluginSettings.id = "builtin.classify"
	d.pluginSettings.view = ""
	d.live.marketplaceLoaded = true
	d.publishView()
	tt.Frame()
	// Compare saves against the settled workspace, outside the entry motion.
	tt.Advance(300 * time.Millisecond)

	// The email rule can fail by starting disabled, bouncing after a click,
	// flashing another switch, allowing a concurrent save, or losing the saved value.
	email, emailOK := tt.AccessByRole(ui.RoleSwitch, "邮箱地址")
	other, otherOK := tt.AccessByRole(ui.RoleSwitch, "JSON")
	if !emailOK || !otherOK || !email.Checked || other.Checked {
		t.Fatalf("expected email on and JSON off by default: email=%+v JSON=%+v", email, other)
	}
	optionalBaseline := cloneRGBA(tt.Image())
	mu.Lock()
	saveGate = make(chan struct{})
	optionalGate := saveGate
	mu.Unlock()
	defer func() {
		select {
		case <-optionalGate:
		default:
			close(optionalGate)
		}
	}()
	clickSwitch("邮箱地址")
	live.busySince = time.Now().Add(5 * time.Second)
	tt.Frame()
	email, emailOK = tt.AccessByRole(ui.RoleSwitch, "邮箱地址")
	otherAfter, otherOK := tt.AccessByRole(ui.RoleSwitch, "JSON")
	if !live.busy || !emailOK || email.Checked || email.Disabled {
		t.Fatalf("email rule did not update in place while saving: %+v", email)
	}
	if !otherOK || otherAfter.Disabled || otherAfter.Bounds != other.Bounds ||
		!regionPixelsEqual(optionalBaseline, tt.Image(), other.Bounds) {
		t.Fatalf("JSON switch flickered during email rule save: %+v", otherAfter)
	}
	clickSwitch("JSON")
	close(optionalGate)
	waitFor("email rule saved", func() bool { return !live.busy })
	email, emailOK = tt.AccessByRole(ui.RoleSwitch, "邮箱地址")
	mu.Lock()
	savedDisabled := curCfg.Plugins.Instances["builtin.classify"].DisabledDefaultTags
	mu.Unlock()
	if !emailOK || email.Checked || !slices.Equal(savedDisabled, []string{plugin.TagEmail}) || saveCalls.Load() != 3 {
		t.Fatalf("email rule save: email=%+v disabled=%v calls=%d", email, savedDisabled, saveCalls.Load())
	}

	marketBefore, ok := tt.AccessByRole(ui.RoleButton, "检查更新")
	if !ok {
		t.Fatal("missing 检查更新 button")
	}
	pluginsBaseline := cloneRGBA(tt.Image())

	mu.Lock()
	saveGate = make(chan struct{})
	mu.Unlock()

	clickSwitch("启用内容分类")
	live.busySince = time.Now().Add(5 * time.Second)
	tt.Frame()
	pluginsInflight := cloneRGBA(tt.Image())

	marketInflight, ok := tt.AccessByRole(ui.RoleButton, "检查更新")
	if !ok || marketInflight.Disabled || marketInflight.Bounds != marketBefore.Bounds {
		t.Fatalf("检查更新 button flickered during plugin switch: ok=%v disabled=%v bounds=%+v", ok, marketInflight.Disabled, marketInflight.Bounds)
	}
	if !regionPixelsEqual(pluginsBaseline, pluginsInflight, marketBefore.Bounds) {
		t.Fatal("检查更新 button pixels flickered during <120ms plugin toggle")
	}
	close(saveGate)
	waitFor("plugin config save completed", func() bool { return !live.busy && !live.loading })

	// 3. Settings > Quick Panel: changing "弹出位置" writes back in-place without flickering sibling controls.
	prevShowPos := showQuickPanelPositionSetting
	showQuickPanelPositionSetting = true
	defer func() { showQuickPanelPositionSetting = prevShowPos }()

	// Defer periodic background refreshes while interacting with the transient Select popup.
	live.nextRefresh = time.Now().Add(time.Minute)
	d.page = "settings"
	d.settings.Value = "quickPanel"
	d.publishView()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	posSel, ok := tt.AccessByRole(ui.RolePopUpButton, "弹出位置")
	if !ok {
		t.Fatal("missing 弹出位置 select")
	}
	doubleTapBefore, ok := tt.AccessByRole(ui.RolePopUpButton, "双击修饰键打开快捷面板")
	if !ok {
		t.Fatal("missing sibling select 双击修饰键打开快捷面板")
	}
	qpBaseline := cloneRGBA(tt.Image())

	mu.Lock()
	saveGate = make(chan struct{})
	mu.Unlock()

	// Open the popup position select and pick "跟随输入框".
	tt.Press(ui.Point{X: posSel.Bounds.X + posSel.Bounds.W/2, Y: posSel.Bounds.Y + posSel.Bounds.H/2}, 0)
	tt.Release(ui.Point{X: posSel.Bounds.X + posSel.Bounds.W/2, Y: posSel.Bounds.Y + posSel.Bounds.H/2})
	// Publish an unrelated config change while the position menu is open.
	live.config.Config.Sync.Automatic = true
	d.applyLive()
	tt.Frame()
	if err := tt.Click("跟随输入框"); err != nil {
		t.Fatalf("select 跟随输入框 (posSel=%+v): %v", posSel.Bounds, err)
	}
	live.busySince = time.Now().Add(5 * time.Second)
	tt.Advance(300 * time.Millisecond)
	qpInflight := cloneRGBA(tt.Image())

	if live.config.Config.Desktop.QuickPanelPosition != "caret" {
		t.Fatalf("quick_panel_position not written back in-place: got %q", live.config.Config.Desktop.QuickPanelPosition)
	}
	dtInflight, ok := tt.AccessByRole(ui.RolePopUpButton, "双击修饰键打开快捷面板")
	if !ok || dtInflight.Disabled || dtInflight.Bounds != doubleTapBefore.Bounds {
		t.Fatalf("sibling select flickered during quick_panel_position save: ok=%v disabled=%v bounds=%+v", ok, dtInflight.Disabled, dtInflight.Bounds)
	}
	if !regionPixelsEqual(qpBaseline, qpInflight, doubleTapBefore.Bounds) {
		t.Fatal("sibling select pixels flickered during <120ms quick_panel_position save")
	}

	clickSwitch("向上弹出时反转布局")
	close(saveGate)
	waitFor("quick_panel_position config save completed", func() bool { return !live.busy && !live.loading })
	mu.Lock()
	savedAutomaticSync := curCfg.Sync.Automatic
	mu.Unlock()
	if !savedAutomaticSync {
		t.Fatal("position save overwrote the refreshed automatic sync setting")
	}

	// 4. Settings > Quick Panel: toggling "向上弹出时反转布局" writes back in-place.
	live.nextRefresh = time.Now().Add(time.Minute)
	tt.Frame()
	flipSw, ok := tt.AccessByRole(ui.RoleSwitch, "向上弹出时反转布局")
	if !ok {
		t.Fatal("missing 向上弹出时反转布局 switch")
	}
	if !flipSw.Checked || saveCalls.Load() != 5 {
		t.Fatalf("flip switch changed during the position save: checked=%v saves=%d", flipSw.Checked, saveCalls.Load())
	}
	tt.Press(ui.Point{X: flipSw.Bounds.X + flipSw.Bounds.W/2, Y: flipSw.Bounds.Y + flipSw.Bounds.H/2}, 0)
	tt.Release(ui.Point{X: flipSw.Bounds.X + flipSw.Bounds.W/2, Y: flipSw.Bounds.Y + flipSw.Bounds.H/2})
	if live.config.Config.Desktop.QuickPanelFlipAbove == nil || live.config.Config.Desktop.QuickPanelFlipAboveOrDefault() {
		t.Fatalf("quick_panel_flip_above not written back in-place (flipSw=%+v): got %v", flipSw.Bounds, live.config.Config.Desktop.QuickPanelFlipAboveOrDefault())
	}
	waitFor("quick_panel_flip_above config save completed", func() bool { return !live.busy && !live.loading })

	// An unrelated refresh must not close the menu, overwrite newer settings,
	// move adjacent controls or allow a second save while the first is pending.
	tt.Frame()
	action, ok := tt.AccessByRole(ui.RolePopUpButton, "双击行为")
	if !ok || action.Value != "复制并关闭" {
		t.Fatal("missing default double-click action")
	}
	before, ok := tt.AccessByRole(ui.RolePopUpButton, "弹出位置")
	if !ok {
		t.Fatal("missing position selector")
	}
	imageBefore := cloneRGBA(tt.Image())
	tt.ClickAt(action.Bounds.Center())
	live.config.Config.Sync.Automatic = false
	d.applyLive()
	tt.Frame()
	gate := make(chan struct{})
	mu.Lock()
	saveGate = gate
	mu.Unlock()
	func() {
		defer close(gate)
		if err := tt.Click("粘贴后重新打开面板"); err != nil {
			t.Fatal(err)
		}
		live.busySince = time.Now().Add(5 * time.Second)
		tt.Advance(300 * time.Millisecond)
		after, ok := tt.AccessByRole(ui.RolePopUpButton, "弹出位置")
		if !ok || after.Disabled || before.Bounds != after.Bounds || !regionPixelsEqual(imageBefore, tt.Image(), before.Bounds) {
			t.Fatal("position selector changed during a fast double-click setting save")
		}
		if current, ok := tt.AccessByRole(ui.RolePopUpButton, "双击行为"); !ok || current.Value != "粘贴后重新打开面板" || current.Bounds != action.Bounds {
			t.Fatal("double-click action did not update in place")
		}
		clickSwitch("向上弹出时反转布局")
	}()
	waitFor("double-click action persisted", func() bool { return !live.busy && !live.loading })
	mu.Lock()
	saved := curCfg
	mu.Unlock()
	if saved.Desktop.QuickPanelDoubleClick != "paste_reopen" || saved.Sync.Automatic || saved.Desktop.QuickPanelFlipAboveOrDefault() || saveCalls.Load() != 7 {
		t.Fatal("double-click save lost the refresh or admitted a concurrent edit")
	}
	if current, ok := tt.AccessByRole(ui.RolePopUpButton, "双击行为"); !ok || current.Value != "粘贴后重新打开面板" {
		t.Fatal("saved action reverted")
	}

	// Exercise the real switch twice. The saved double-click action must
	// survive the temporary Copy only override and both config refreshes.
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(300 * time.Millisecond)
	copySwitch, ok := tt.AccessByRole(ui.RoleSwitch, "仅复制")
	if !ok || copySwitch.Checked || copySwitch.Disabled {
		t.Fatal("Copy only should start off and accept input")
	}
	position, ok := tt.AccessByRole(ui.RolePopUpButton, "弹出位置")
	if !ok {
		t.Fatal("missing position selector before Copy only toggle")
	}
	stable := cloneRGBA(tt.Image())
	checkFrame := func(enabled bool) {
		t.Helper()
		sw, found := tt.AccessByRole(ui.RoleSwitch, "仅复制")
		if !found || sw.Checked != enabled || sw.Disabled || sw.Bounds != copySwitch.Bounds {
			t.Fatalf("Copy only changed unexpectedly with enabled=%v: %+v", enabled, sw)
		}
		want := "粘贴后重新打开面板"
		if enabled {
			want = "复制并关闭"
		}
		selector, found := tt.AccessByRole(ui.RolePopUpButton, "双击行为")
		if !found || selector.Disabled != enabled || selector.Value != want || selector.Bounds != action.Bounds {
			t.Fatalf("double-click override with Copy only=%v: %+v", enabled, selector)
		}
		sibling, found := tt.AccessByRole(ui.RolePopUpButton, "弹出位置")
		if !found || sibling.Disabled || sibling.Bounds != position.Bounds || !regionPixelsEqual(stable, tt.Image(), position.Bounds) {
			t.Fatal("position selector moved or flickered while saving Copy only")
		}
	}
	for _, enabled := range []bool{true, false} {
		calls := saveCalls.Load()
		pending := make(chan struct{})
		mu.Lock()
		saveGate = pending
		mu.Unlock()
		func() {
			defer close(pending)
			clickSwitch("仅复制")
			if !live.busy || live.config.Config.Desktop.QuickPanelCopyOnly != enabled {
				t.Fatal("switch did not update immediately")
			}
			live.busySince = time.Now().Add(5 * time.Second)
			tt.Frame()
			checkFrame(enabled)
			clickSwitch("仅复制")
			tt.Frame()
			checkFrame(enabled)
			tt.Advance(50 * time.Millisecond)
			checkFrame(enabled)
		}()
		waitFor("Copy only save", func() bool { return !live.busy && !live.loading })
		checkFrame(enabled)
		mu.Lock()
		persisted := curCfg.Desktop
		mu.Unlock()
		if saveCalls.Load() != calls+1 || persisted.QuickPanelCopyOnly != enabled || persisted.QuickPanelDoubleClick != "paste_reopen" {
			t.Fatalf("Copy only=%v should save once and preserve the double-click setting", enabled)
		}
	}
}
