package desktopui

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

// Failure inventory: the detail occludes the compact list, back or Escape exits the workspace,
// a builtin switch disables Tailcat, an alias starts or cancels a separate replacement,
// cancelling discards settings, or a successful replacement leaves old fields and revision.
// Ordinary history must never open optional plugin workflows. Leaving a held catalogue
// read must cancel its request without starting another read on the hidden page.
// An abandoned instance read must not block the next selection or publish a stale form.
func scenarioPluginWorkspace(t *testing.T) {
	const pluginID, aliasID = "fixture.sync", "fixture.office"
	const syncName, shareName = "Fixture Sync", "Fixture Share"
	const repository = "https://github.com/example/fixture-sync"
	var replaced, holdPluginList atomic.Bool
	var installation atomic.Int32
	var lists, catalogues, settingsReads, management atomic.Int32
	var holdCatalogue, cancelledCatalogue atomic.Bool
	var holdSettings, cancelledSettings atomic.Bool
	pluginListReady := make(chan struct{})
	started := make(chan api.PluginInstallRequest, 3)
	canceled := make(chan struct{}, 1)
	finish := make(chan struct{})
	saved := make(chan api.PluginSettingsEdit, 1)
	info := func(id string) api.PluginInfo {
		version := "1.0.0"
		if replaced.Load() {
			version = "2.0.0"
		}
		return api.PluginInfo{ID: id, ImplementationID: pluginID, Name: syncName, Version: version,
			Kind: "go", Source: "release", Configured: true, RunningVersion: version,
			Capabilities: []string{"sync_backend"}, HasSettings: true}
	}
	settings := func() api.PluginSettings {
		if replaced.Load() {
			return api.PluginSettings{
				Revision: "new", Values: json.RawMessage(`{"endpoint":""}`),
				Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"endpoint":{"type":"string","title":"New endpoint"}}}`),
			}
		}
		return api.PluginSettings{
			Revision: "old", Values: json.RawMessage(`{"address":""}`),
			Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","x-unic-settings-version":1,"type":"object","additionalProperties":false,"properties":{"address":{"type":"string","title":"Old address"}}}`),
		}
	}
	reply := func(value any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	var preferences atomic.Pointer[config.State]
	configure := func(theme, locale string) {
		cfg := config.Default()
		cfg.Desktop.ColorMode, cfg.Desktop.Language = theme, locale
		preferences.Store(&config.State{Revision: theme + "-" + locale, Config: cfg})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", reply(api.Status{ID: "fixture"}))
	mux.HandleFunc("GET /v1/config", func(w http.ResponseWriter, r *http.Request) {
		reply(preferences.Load())(w, r)
	})
	mux.HandleFunc("GET /v1/history", reply(api.HistoryPage{}))
	mux.HandleFunc("GET /v1/history/tags", reply([]string{}))
	mux.HandleFunc("POST /v1/history/search", reply(api.HistorySearchPage{}))
	mux.HandleFunc("GET /v1/candidates", reply([]api.Candidate{}))
	mux.HandleFunc("GET /v1/actions", reply([]api.Action{}))
	mux.HandleFunc("GET /v1/sync-backends", reply([]api.SyncBackendInfo{}))
	mux.HandleFunc("POST /v1/plugin-management", func(w http.ResponseWriter, _ *http.Request) {
		management.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	catalogue := reply(api.PluginMarketplace{ServiceVersion: "2.7.0", DesktopVersion: "2.6.0",
		Plugins: []api.MarketplaceEntry{
			{ID: pluginID, Name: syncName, Repository: repository, Version: "2.0.0", Category: "sync",
				LatestVersion: "3.0.0", LatestIncompatible: "no matching platform asset", LatestRequirements: &plugin.HostRequirements{MinServiceVersion: "2.6.0"}},
			{MinDesktopVersion: "2.7.0", Incompatible: "requires Desktop >= 2.7.0", ID: "fixture.share", Name: shareName, Version: "1.0.0", Category: "share"},
		},
	})
	mux.HandleFunc("GET /v1/plugins/marketplace", func(w http.ResponseWriter, r *http.Request) {
		catalogues.Add(1)
		if holdCatalogue.Load() && r.URL.Query().Get("cache_only") == "" {
			<-r.Context().Done()
			cancelledCatalogue.Store(true)
			return
		}
		catalogue(w, r)
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		lists.Add(1)
		switch installation.Load() {
		case 1:
			reply([]api.PluginInfo{})(w, r)
			return
		case 2:
			disabled := info(pluginID)
			disabled.Configured, disabled.RunningVersion = false, ""
			reply([]api.PluginInfo{disabled})(w, r)
			return
		}
		if holdPluginList.Load() {
			select {
			case <-pluginListReady:
			case <-r.Context().Done():
				return
			}
		}
		reply([]api.PluginInfo{info(pluginID), info(aliasID)})(w, r)
	})
	mux.HandleFunc("GET /v1/plugins/{id}/settings", func(w http.ResponseWriter, r *http.Request) {
		settingsReads.Add(1)
		if holdSettings.Load() && r.PathValue("id") == aliasID {
			<-r.Context().Done()
			cancelledSettings.Store(true)
			return
		}
		reply(settings())(w, r)
	})
	mux.HandleFunc("PUT /v1/plugins/"+aliasID+"/settings", func(w http.ResponseWriter, r *http.Request) {
		var edit api.PluginSettingsEdit
		if err := json.NewDecoder(r.Body).Decode(&edit); err != nil || edit.Revision != "new" {
			w.WriteHeader(http.StatusConflict)
			reply(api.ErrorBody{Reason: "conflict"})(w, r)
			return
		}
		saved <- edit
		state := settings()
		state.Values = edit.Values
		reply(state)(w, r)
	})
	mux.HandleFunc("POST /v1/plugins/install", func(w http.ResponseWriter, r *http.Request) {
		var req api.PluginInstallRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Replace || req.Repository != repository {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		started <- req
		select {
		case <-r.Context().Done():
			canceled <- struct{}{}
		case <-finish:
			replaced.Store(true)
			reply(info(pluginID))(w, r)
		}
	})
	sock := filepath.Join(t.TempDir(), "unic.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	newView := func(t *testing.T, width, height float32, zoom int, theme string) (*ui.Tester, *Desktop) {
		t.Helper()
		configure(theme, "zh-CN")
		desktop := fixtureDesktop(t.Context(), api.NewClient(sock))
		t.Cleanup(desktop.Close)
		desktop.SetRemoteAnnouncements(nil)
		desktop.d.zoomStep = zoom
		desktop.d.live.Browse.Language = "zh-CN"
		view := ui.NewTesterWith(desktop.View, width, height, ui.TesterOptions{
			Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true},
		})
		proof.Capture(t, view)
		return view, desktop
	}
	for mode, label := range []string{"enabled", "absent", "disabled"} {
		t.Run("ordinary-history/"+label, func(t *testing.T) {
			installation.Store(int32(mode))
			before := lists.Load()
			view, desktop := newView(t, 1150, 860, 0, "light")
			waitPluginWorkspace(t, view, "history with plugin metadata", func() bool {
				return desktop.HistoryReady() && lists.Load() > before
			})
			for range 5 {
				desktop.PublishHostState()
				view.Advance(50 * time.Millisecond)
			}
			if catalogues.Load() != 0 || settingsReads.Load() != 0 || management.Load() != 0 {
				t.Fatal("history started an optional plugin request")
			}
		})
	}
	installation.Store(0)
	t.Run("leave-during-read", func(t *testing.T) {
		holdCatalogue.Store(true)
		defer holdCatalogue.Store(false)
		view, _ := newView(t, 1150, 860, 0, "light")
		pluginWorkspaceClick(t, view, "插件")
		waitPluginWorkspace(t, view, "held remote catalogue read", func() bool { return catalogues.Load() == 2 })
		pluginWorkspaceClick(t, view, "历史")
		waitPluginWorkspace(t, view, "cancellation after leaving Plugins", cancelledCatalogue.Load)
		view.Advance(250 * time.Millisecond)
		if catalogues.Load() != 2 {
			t.Fatal("hidden workspace started another catalogue request")
		}
		holdCatalogue.Store(false)
		pluginWorkspaceClick(t, view, "插件")
		waitPluginWorkspace(t, view, "market after cancelled visit", func() bool {
			_, ok := view.AccessByRole(ui.RoleButton, shareName)
			return ok
		})
		if n := catalogues.Load(); n != 4 {
			t.Fatalf("expected one cache and one remote read per visit, got %d calls", n)
		}
	})
	t.Run("leave-instance-during-read", func(t *testing.T) {
		view, _ := newView(t, 1150, 860, 0, "light")
		pluginWorkspaceClick(t, view, "插件")
		waitPluginWorkspace(t, view, "instance list", func() bool {
			return view.HasText(syncName + " · " + aliasID)
		})
		before := settingsReads.Load()
		holdSettings.Store(true)
		defer holdSettings.Store(false)
		pluginWorkspaceClick(t, view, syncName+" · "+aliasID)
		waitPluginWorkspace(t, view, "held instance settings", func() bool { return settingsReads.Load() == before+1 })
		pluginWorkspaceClick(t, view, "跨网络同步")
		waitPluginWorkspace(t, view, "cancelled settings after switching instances", cancelledSettings.Load)
		view.Advance(250 * time.Millisecond)
		if view.HasText("Old address") || settingsReads.Load() != before+1 {
			t.Fatal("a hidden instance published or reloaded its form")
		}
		holdSettings.Store(false)
		pluginWorkspaceClick(t, view, syncName+" · "+aliasID)
		waitPluginWorkspace(t, view, "new instance visit", func() bool { return view.HasText("Old address") })
		if n := settingsReads.Load() - before; n != 2 {
			t.Fatalf("expected one settings read per visit, got %d", n)
		}
	})
	for _, theme := range []string{"light", "dark"} {
		t.Run("compact/"+theme, func(t *testing.T) {
			view, desktop := newView(t, 600, 480, 5, theme)
			pluginWorkspaceClick(t, view, "切换侧栏")
			pluginWorkspaceClick(t, view, "插件")
			waitPluginWorkspace(t, view, "market list", func() bool {
				_, ok := view.AccessByRole(ui.RoleButton, shareName)
				return ok
			})
			if _, ok := view.AccessByRole(ui.RoleRegion, syncName); ok {
				t.Error("opening the compact market should show only the card list")
			}
			view.Scroll(ui.Point{X: 240, Y: 330}, 0, 400)
			view.Advance(100 * time.Millisecond)
			pluginWorkspaceClick(t, view, shareName)
			waitPluginWorkspace(t, view, "share detail", func() bool {
				_, ok := view.AccessByRole(ui.RoleRegion, shareName)
				return ok && view.HasText("安装")
			})
			if btn, ok := view.AccessByRole(ui.RoleButton, "安装"); !ok || !btn.Disabled || btn.Offscreen || !view.HasText("v1.0.0 · Desktop ≥ 2.7.0") {
				t.Fatal("missing compatibility requirement or active install button")
			}
			t.Run("blocked", func(t *testing.T) { proof.Capture(t, view) })
			t.Run("blocked-de", func(t *testing.T) {
				changeLanguage := func(locale string) {
					// Refresh the service snapshot so later reads keep both the language and theme.
					configure(theme, locale)
					desktop.d.live.Events.Request(refresh.Config)
					desktop.d.live.Events.Refresh()
				}
				// Capture the German frame before restoring the list's hit targets.
				t.Cleanup(func() { changeLanguage("zh-CN") })
				changeLanguage("de")
				waitPluginWorkspace(t, view, "German install label", func() bool { return view.HasText("Installieren") })
				if btn, ok := view.AccessByRole(ui.RoleButton, "Installieren"); !ok || !btn.Disabled || btn.Offscreen {
					t.Fatal("German install control must remain visible and disabled")
				}
				proof.Capture(t, view)
			})
			waitPluginWorkspace(t, view, "Chinese install label", func() bool { return view.HasText("安装") })
			pluginWorkspaceClick(t, view, "返回列表")
			view.Scroll(ui.Point{X: 240, Y: 330}, 0, -400)
			view.Advance(100 * time.Millisecond)
			pluginWorkspaceClick(t, view, syncName)
			waitPluginWorkspace(t, view, "sync detail", func() bool {
				_, ok := view.AccessByRole(ui.RoleRegion, syncName)
				return ok
			})
			if !view.HasText("v3.0.0 · 当前平台无可用安装包") {
				t.Fatal("missing skipped platform reason")
			}
			t.Run("platform", func(t *testing.T) { proof.Capture(t, view) })
			view.Key(0, ui.KeyEscape)
			waitPluginWorkspace(t, view, "market list after Escape", func() bool {
				_, ok := view.AccessByRole(ui.RoleButton, shareName)
				return ok
			})
		})
	}

	t.Run("shared-update", func(t *testing.T) {
		holdPluginList.Store(true)
		view, _ := newView(t, 1150, 860, 0, "light")
		pluginWorkspaceClick(t, view, "插件")
		waitPluginWorkspace(t, view, "wide marketplace", func() bool {
			_, card := view.AccessByRole(ui.RoleButton, shareName)
			_, detail := view.AccessByRole(ui.RoleRegion, syncName)
			return card && !detail
		})
		close(pluginListReady)
		waitPluginWorkspace(t, view, "installed instance in sidebar", func() bool {
			return view.HasText(syncName + " · " + aliasID)
		})
		pluginWorkspaceClick(t, view, "跨网络同步")
		waitPluginWorkspace(t, view, "Tailcat policy", func() bool {
			_, ok := view.AccessByRole(ui.RoleSwitch, "同步文本")
			return ok
		})
		if _, ok := view.AccessByRole(ui.RoleSwitch, "启用跨网络同步"); ok {
			t.Error("Tailcat exposes an independent enable switch")
		}

		openInstance := func() {
			pluginWorkspaceClick(t, view, syncName+" · "+aliasID)
			waitPluginWorkspace(t, view, "old instance schema", func() bool { return view.HasText("Old address") })
		}
		openInstance()
		pluginWorkspaceClick(t, view, "更新至 v2.0.0")
		waitPluginWorkspace(t, view, "first update request", func() bool { return len(started) == 1 })
		pluginWorkspaceClick(t, view, "插件市场")
		// The installed sidebar item has the same name as the market card.
		card, ok := view.AccessByRole(ui.RoleButton, syncName)
		if !ok {
			t.Fatal("missing sync marketplace card")
		}
		view.ClickAt(ui.Point{X: card.Bounds.X + card.Bounds.W/2, Y: card.Bounds.Y + card.Bounds.H/2})
		var cancel ui.Rect
		waitPluginWorkspace(t, view, "shared cancel action in market detail", func() bool {
			detail, ok := view.AccessByRole(ui.RoleRegion, syncName)
			if !ok {
				return false
			}
			for _, control := range view.AccessAll() {
				r := control.Bounds
				if control.Role == ui.RoleButton && control.Name == "取消更新" &&
					r.X >= detail.Bounds.X && r.Y >= detail.Bounds.Y && r.Y+r.H <= detail.Bounds.Y+detail.Bounds.H/2 {
					cancel = r
					return true
				}
			}
			return false
		})
		if view.HasText("更新至 v2.0.0") {
			t.Fatal("marketplace offers a separate update while an instance update is running")
		}
		view.ClickAt(ui.Point{X: cancel.X + cancel.W/2, Y: cancel.Y + cancel.H/2})
		waitPluginWorkspace(t, view, "request cancellation", func() bool {
			return len(canceled) == 1 && view.HasText("更新至 v2.0.0")
		})

		openInstance()
		pluginWorkspaceClick(t, view, "更新至 v2.0.0")
		waitPluginWorkspace(t, view, "replacement request", func() bool { return len(started) == 2 })
		close(finish)
		waitPluginWorkspace(t, view, "automatically reloaded replacement schema", func() bool {
			return view.HasText("New endpoint") && !view.HasText("Old address")
		})
		pluginWorkspaceClick(t, view, "前往配置")
		var endpoint ui.AccessInfo
		waitPluginWorkspace(t, view, "updated instance schema from the notice", func() bool {
			var ok bool
			endpoint, ok = view.AccessByRole(ui.RoleTextField, "New endpoint")
			return ok && !endpoint.Disabled
		})
		view.ClickAt(ui.Point{X: endpoint.Bounds.X + endpoint.Bounds.W/2, Y: endpoint.Bounds.Y + endpoint.Bounds.H/2})
		view.Type("fixture-endpoint")
		waitPluginWorkspace(t, view, "typed endpoint", func() bool {
			field, ok := view.AccessByRole(ui.RoleTextField, "New endpoint")
			return ok && field.Value == "fixture-endpoint"
		})
		pluginWorkspaceClick(t, view, "保存")
		waitPluginWorkspace(t, view, "settings saved through the instance", func() bool { return len(saved) == 1 })
		edit := <-saved
		if edit.Revision != "new" || string(edit.Values) != `{"endpoint":"fixture-endpoint"}` || len(started) != 2 {
			t.Fatalf("unexpected accepted settings or update count: values=%s, updates=%d", edit.Values, len(started))
		}
	})
}

func pluginWorkspaceClick(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	view.Advance(20 * time.Millisecond)
}

func waitPluginWorkspace(t *testing.T, view *ui.Tester, label string, condition func() bool) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for !condition() {
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-timeout.C:
			t.Fatalf("timed out waiting for %s", label)
		case <-time.After(10 * time.Millisecond):
			view.Advance(20 * time.Millisecond)
		}
	}
}
