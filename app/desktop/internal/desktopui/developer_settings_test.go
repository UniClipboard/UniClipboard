package desktopui

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestDeveloperTransportPolicySettings(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "unic-dev-tp-")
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
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		<-r.Context().Done()
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desktop := fixtureDesktop(ctx, api.NewClient(sock))
	defer desktop.Close()
	d := desktop.d
	live := d.live
	d.page = "settings"
	d.settings.Select("developer")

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
	waitFor("initial developer settings loaded", func() bool {
		return live.Browse.Loaded && !live.Browse.Loading
	})
	tt.Frame()

	clickRole := func(role ui.AccessRole, label string) {
		t.Helper()
		n, ok := tt.AccessByRole(role, label)
		if !ok {
			t.Fatalf("missing %v %q", role, label)
		}
		tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	}

	p2pBefore, ok := tt.AccessByRole(ui.RoleSwitch, d.tr("跨网络同步"))
	if !ok || !p2pBefore.Disabled {
		t.Fatalf("P2P switch should be disabled while custom transport policy is off: %+v", p2pBefore)
	}

	// Enable custom transport policy; row bounds must remain stable (zero height shift).
	clickRole(ui.RoleSwitch, d.tr("自定义传输策略"))
	waitFor("enable transport policy saved", func() bool {
		return !live.Busy && saveCalls.Load() == 1
	})
	tt.Frame()

	p2pAfter, ok := tt.AccessByRole(ui.RoleSwitch, d.tr("跨网络同步"))
	if !ok || p2pAfter.Disabled || p2pAfter.Bounds != p2pBefore.Bounds {
		t.Fatalf("P2P switch moved or stayed disabled after enabling override: before=%+v after=%+v", p2pBefore, p2pAfter)
	}

	// Disable P2P and LAN Direct to leave Cloud only.
	clickRole(ui.RoleSwitch, d.tr("跨网络同步"))
	waitFor("disable P2P saved", func() bool {
		return !live.Busy && saveCalls.Load() == 2
	})
	tt.Frame()

	clickRole(ui.RoleSwitch, d.tr("局域网直连"))
	waitFor("disable LAN Direct saved", func() bool {
		return !live.Busy && saveCalls.Load() == 3
	})
	tt.Frame()

	got := fixtureSession(live).Settings.Current().Config.Sync.TransportPolicy
	if !got.Enabled || got.P2P || !got.Cloud || got.LanDirect {
		t.Fatalf("expected Cloud-only policy, got %+v", got)
	}

	// The last remaining enabled transport (Cloud) must be disabled from turning off.
	cloudSw, ok := tt.AccessByRole(ui.RoleSwitch, d.tr("Cloud（云中继）"))
	if !ok || !cloudSw.Checked || !cloudSw.Disabled {
		t.Fatalf("last remaining transport switch should be checked and disabled: %+v", cloudSw)
	}
	clickRole(ui.RoleSwitch, d.tr("Cloud（云中继）"))
	tt.Frame()
	if saveCalls.Load() != 3 || !fixtureSession(live).Settings.Current().Config.Sync.TransportPolicy.Cloud {
		t.Fatalf("disabling the last transport must not save: calls=%d policy=%+v", saveCalls.Load(), fixtureSession(live).Settings.Current().Config.Sync.TransportPolicy)
	}

	// Reset restores default routing.
	clickRole(ui.RoleButton, d.tr("恢复默认"))
	waitFor("reset transport policy saved", func() bool {
		return !live.Busy && saveCalls.Load() == 4
	})
	got = fixtureSession(live).Settings.Current().Config.Sync.TransportPolicy
	if got.Enabled || !got.P2P || !got.Cloud || !got.LanDirect {
		t.Fatalf("expected default policy after reset, got %+v", got)
	}
}
