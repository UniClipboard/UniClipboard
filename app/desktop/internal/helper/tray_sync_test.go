package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func finishTraySync(t *testing.T, main <-chan func()) {
	t.Helper()
	select {
	case fn := <-main:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("tray action did not finish")
	}
}

func TestTraySyncAction(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			cfg := config.Default()
			cfg.Desktop.Language = "zh-CN"
			cfg.Sync.Enabled = true
			hooks, quit := testTrayHooks()
			main := make(chan func(), 1)
			hooks.runOnMain = func(fn func()) { main <- fn }
			var writes []bool
			hooks.setSync = func(_ context.Context, enabled bool) error {
				writes = append(writes, enabled)
				return nil
			}
			fake := &fakeTrayHost{}
			ctrl := setupTrayWith(t.Context(), cfg, goos, func(opts resident.TrayOptions) (trayHost, error) {
				fake.menu = opts.Menu
				return fake, nil
			}, hooks)
			defer (*quit)()
			action := func(label string) func() {
				t.Helper()
				menu := fake.menu
				if goos == "darwin" {
					fake.onRightClick()
					menu = fake.poppedMenus[len(fake.poppedMenus)-1]
				}
				if len(menu) < 4 || menu[2].Label != label || menu[2].Click == nil {
					t.Fatalf("expected %q after Quick Panel in %v", label, menuLabels(menu))
				}
				return menu[2].Click
			}
			pause := action("暂停同步")
			pause()
			pause()
			finishTraySync(t, main)
			pause() // stale native menu
			action("恢复同步")()
			finishTraySync(t, main)
			action("暂停同步")
			if !slices.Equal(writes, []bool{false, true}) {
				t.Fatalf("sync writes %v", writes)
			}
			cfg.Sync.Enabled = false
			ctrl.updateConfig(cfg)
			action("恢复同步")
			cfg.Desktop.Language = "de"
			ctrl.updateConfig(cfg)
			action("Synchronisierung fortsetzen")
		})
	}
}

func TestTraySyncFailureAfterConfigUpdate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{"unrelated change", true},
		{"already paused elsewhere", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			main := make(chan func(), 1)
			hooks := trayHooks{
				runOnMain: func(fn func()) { main <- fn },
				setSync:   func(context.Context, bool) error { return errors.New("conflict") },
			}
			s := traySync{enabled: true}
			refreshed := false
			s.start(t.Context(), false, hooks, func() { refreshed = true })
			s.observe(tc.enabled)
			finishTraySync(t, main)
			// A failed pause still needs feedback unless sync is already paused.
			if s.busy || s.enabled != tc.enabled || s.failed != tc.enabled || refreshed != tc.enabled {
				t.Fatalf("enabled=%t busy=%t failed=%t refreshed=%t", s.enabled, s.busy, s.failed, refreshed)
			}
		})
	}
}

func TestTraySyncCompletion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	main := make(chan func(), 1)
	hooks := trayHooks{
		runOnMain: func(fn func()) { main <- fn },
		setSync:   func(context.Context, bool) error { return errors.New("rejected") },
	}
	s := traySync{enabled: true}
	refreshes := 0
	start := func() { s.start(ctx, false, hooks, func() { refreshes++ }) }
	start()
	finishTraySync(t, main)
	if s.busy || !s.enabled || s.item("en").Label != "Pause sync · Action failed" {
		t.Fatal("failed save must leave the pause action available for retry")
	}

	hooks.setSync = func(context.Context, bool) error { return nil }
	start()
	s.observe(false)
	s.observe(true) // Settings resumed before the pause reply arrived.
	finishTraySync(t, main)
	if s.busy || !s.enabled || s.failed || refreshes != 1 {
		t.Fatal("late reply overwrote a newer setting")
	}
	start()
	s.observe(true) // The file watcher coalesced pause and resume.
	finishTraySync(t, main)
	if !s.enabled || refreshes != 1 {
		t.Fatal("late reply overwrote a coalesced configuration change")
	}
	start()
	cancel()
	finishTraySync(t, main)
	if refreshes != 1 {
		t.Fatal("refreshed a destroyed tray")
	}
}

func TestTraySyncSavesOnlyGlobalSetting(t *testing.T) {
	manager, err := config.Open(filepath.Join(t.TempDir(), "config.toml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var writes int
	client := api.NewClientWithHandler(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/config" {
			t.Errorf("unexpected path %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if req.Method == http.MethodPut {
			writes++
			var in struct{ Revision, TOML string }
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if _, err := manager.Replace(in.Revision, []byte(in.TOML)); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(manager.State())
	}))
	r := trayRuntime{ctx: t.Context(), serviceClient: client, adapters: &lifecycle.Adapters{}}
	r.state.Ready = true
	want := manager.Current()
	initial := want.Sync.Enabled
	for _, enabled := range []bool{!initial, !initial, initial} {
		if err := r.setTraySync(t.Context(), enabled); err != nil {
			t.Fatal(err)
		}
		want.Sync.Enabled = enabled
		if !reflect.DeepEqual(manager.Current(), want) {
			t.Fatal("requested sync setting did not persist or another preference changed")
		}
	}
	if writes != 2 {
		t.Fatalf("got %d writes, want two distinct changes", writes)
	}
}
