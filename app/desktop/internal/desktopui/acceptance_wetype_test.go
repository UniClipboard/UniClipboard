package desktopui

import (
	"context"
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
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

func scenarioWeTypePairing(t *testing.T) {
	const pluginID = "fixture.external"
	const space = "个人共享空间"
	peer := api.PeerStatus{ID: "fixture-space", Name: space, BackendID: pluginID, Kind: "external", Enabled: true}
	var running, paired atomic.Bool
	var calls atomic.Int32
	var declined atomic.Bool
	requests := make(chan engineapi.ManagementCommand, 4)
	finish := make(chan struct{})
	reply := func(value any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	mux := http.NewServeMux()
	// Keep the event stream alive while waiting for the provider. A missing
	// stream triggers service recovery and intentionally retires the dialog.
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /v1/history", reply(api.HistoryPage{}))
	mux.HandleFunc("GET /v1/history/tags", reply([]string{}))
	mux.HandleFunc("GET /v1/candidates", reply([]api.Candidate{}))
	mux.HandleFunc("POST /v1/history/search", reply(api.HistorySearchPage{}))
	mux.HandleFunc("GET /v1/config", reply(config.State{Revision: "fixture", Config: config.Default()}))
	mux.HandleFunc("GET /v1/plugins/marketplace", reply(api.PluginMarketplace{}))
	mux.HandleFunc("GET /v1/sync-backends", func(w http.ResponseWriter, r *http.Request) {
		var backends []api.SyncBackendInfo
		if running.Load() {
			backends = []api.SyncBackendInfo{{ID: pluginID, ImplementationID: pluginID, ExternalChannels: true, State: "running"}}
		}
		reply(backends)(w, r)
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		status := api.Status{ID: "fixture"}
		if paired.Load() {
			status.Peers = []api.PeerStatus{peer}
		}
		reply(status)(w, r)
	})
	mux.HandleFunc("GET /v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		info := api.PluginInfo{
			ID: pluginID, ImplementationID: pluginID, Management: []plugin.ManagementOperation{{ID: "enter", Label: "输入配对码", Channel: true, Group: "连接"}, {ID: "issue", Label: "查看本机配对码", Channel: true, Group: "连接"}}, Name: "共享插件", Kind: "go",
			Capabilities: []string{"sync_backend"}, ExternalChannels: true, Configured: true,
			Restart: !running.Load(),
		}
		if !info.Restart {
			info.RunningVersion = "0.1.0"
		}
		reply([]api.PluginInfo{info})(w, r)
	})
	mux.HandleFunc("POST /v1/plugin-management", func(w http.ResponseWriter, r *http.Request) {
		var in engineapi.ManagementCommand
		if json.NewDecoder(r.Body).Decode(&in) != nil || string(in.Instance) != pluginID {
			w.WriteHeader(400)
			return
		}
		out := engineapi.ManagementSnapshot{Subject: "current", Run: "run", Revision: 1, Expires: time.Now().Add(time.Minute).UnixMilli(), Status: "running"}
		if in.Operation == "issue" {
			switch in.Method {
			case "start", "reveal", "read":
				out.Kind = "display"
				out.Step = "show"
				out.Poll = true
				if in.Method == "read" || in.Step == "approve" {
					out.Kind = "confirm"
					out.Step = "approve"
					out.Poll = false
					out.Revision = 2
				}
				if in.Method == "reveal" {
					out.Text = "012345"
					if in.Step == "approve" {
						out.Text = "允许测试设备加入？"
					}
				}
			case "cancel":
				declined.Store(true)
				out.Status = "cancelled"
			default:
				t.Error("approval without consent")
				out.Status = "failed"
			}
			reply(out)(w, r)
			return
		}
		switch in.Method {
		case "describe":
			if paired.Load() {
				out.Available = []string{"issue"}
			} else {
				out.Available = []string{"enter", "issue"}
			}
		case "start", "reveal":
			if in.Step == "register" {
				out.Kind = "register"
				out.Step = "register"
				out.Revision = 2
				out.Text = space
				break
			}
			out.Kind = "form"
			out.Step = "code"
			out.Digits = 6
			if in.Method == "reveal" {
				out.Text = "请输入对方提供的配对码"
			}
		case "submit":
			if in.Step == "register" {
				if !in.Acknowledge || in.Revision != 2 || in.Input != "" {
					t.Error("invalid registration")
				}
				paired.Store(true)
				out.Status = "succeeded"
				break
			}
			calls.Add(1)
			requests <- in
			if in.Input != "012345" {
				out.Status = "failed"
				break
			}
			select {
			case <-finish:
				out.Kind = "register"
				out.Step = "register"
				out.Revision = 2
			case <-r.Context().Done():
				return
			}
		default:
			w.WriteHeader(400)
			return
		}
		reply(out)(w, r)
	})
	sock := filepath.Join(t.TempDir(), "unic.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	desktop := fixtureDesktop(context.Background(), api.NewClient(sock))
	t.Cleanup(desktop.Close)
	d := desktop.d
	d.openPluginSettings("")
	view := ui.NewTesterWith(desktop.View, 1120, 860, ui.TesterOptions{})
	proof.Capture(t, view)
	wait := func(label string, condition func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			d.live.advance(d)
			view.Advance(20 * time.Millisecond)
			if condition() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", label)
	}
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	inputVisible := func() bool {
		_, ok := view.AccessByRole(ui.RoleTextField, "输入配对码")
		return ok
	}
	checkRequest := func(code string) {
		t.Helper()
		select {
		case in := <-requests:
			if string(in.Instance) != pluginID || in.Input != code || !in.Acknowledge || in.Step != "code" {
				t.Fatal("pairing did not use the expected code and default instance")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("pairing did not reach the local service")
		}
	}
	wait("installed plugin metadata", func() bool {
		_, installed := d.live.Market.Find(pluginID)
		return installed
	})
	d.openPluginSettings(pluginID)
	wait("restart guidance", func() bool { return view.HasText("需要重启") })
	if inputVisible() {
		t.Fatal("pairing accepts a code before restart")
	}
	running.Store(true)
	fixtureSession(d.live).Changes.Notify(refresh.Plugins)
	wait("issue operation", func() bool { _, ok := view.AccessByRole(ui.RoleButton, "查看本机配对码"); return ok })
	capture := func(name string) {
		view.Advance(400 * time.Millisecond)
		t.Run(name, func(t *testing.T) { proof.Capture(t, view) })
	}
	capture("operations")
	settings, ok := view.Find("插件设置")
	if !ok {
		t.Fatal("missing plugin settings")
	}
	checkSettings := func() {
		t.Helper()
		if got, ok := view.Find("插件设置"); !ok || got != settings {
			t.Fatalf("plugin settings moved behind modal: %v -> %v", settings, got)
		}
	}
	click("查看本机配对码")
	wait("temporary display", func() bool { return view.HasText("012345") })
	capture("display")
	checkSettings()
	wait("approval prompt", func() bool { return view.HasText("允许测试设备加入？") && !view.HasText("012345") })
	capture("peer-confirmation")
	checkSettings()
	click("取消")
	wait("remote cancellation", declined.Load)
	checkSettings()
	open := func() {
		wait("declared operation", func() bool { _, ok := view.AccessByRole(ui.RoleButton, "输入配对码"); return ok })
		click("输入配对码")
		wait("pairing code field", inputVisible)
	}
	open()
	if _, found := view.AccessByRole(ui.RoleTextField, "实例 ID"); found {
		t.Fatal("default pairing shows an instance ID field")
	}
	capture("form")
	checkSettings()
	view.Type("123")
	view.Key(0, ui.KeyEnter)
	button, ok := view.AccessByRole(ui.RoleButton, "继续")
	if !ok || !button.Disabled || calls.Load() != 0 {
		t.Fatal("an incomplete code allowed a pairing request")
	}
	view.Type("456")
	wait("complete code", func() bool { a, ok := view.AccessByRole(ui.RoleButton, "继续"); return ok && !a.Disabled })
	click("继续")
	checkRequest("123456")
	wait("invalid-code feedback", func() bool { return view.HasText("操作失败") })
	open()
	view.Type("012345")
	click("继续")
	checkRequest("012345")
	wait("pending pairing", func() bool {
		return !inputVisible()
	})
	view.Key(0, ui.KeyEnter)
	close(finish)
	wait("local sync approval", func() bool { return view.HasText("允许此插件连接以下外部渠道并同步剪贴板？") })
	if paired.Load() {
		t.Fatal("registered before user consent")
	}
	wait("stale feedback cleared", func() bool { return !view.HasText("操作失败") })
	capture("registration")
	checkSettings()
	click("确认")
	wait("joined space", func() bool { return view.HasText(space) && view.HasText("已连接") })
	view.Advance(4 * time.Second)
	if inputVisible() || calls.Load() != 2 {
		t.Fatal("joined space still allows another pairing request")
	}
	wait("repeat invitation", func() bool { _, ok := view.AccessByRole(ui.RoleButton, "查看本机配对码"); return ok })
	if _, ok := view.AccessByRole(ui.RoleButton, "输入配对码"); ok {
		t.Fatal("join remained available after registration")
	}
	capture("connected")
	click("查看本机配对码")
	wait("invitation display", func() bool { return view.HasText("012345") && view.HasText("已连接") })
	capture("invite")
	click("取消")
	wait("retained connection", func() bool { return view.HasText("已连接") && !view.HasText("012345") })

}
