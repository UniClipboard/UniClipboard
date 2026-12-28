package desktopui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/preferences"
)

// The process checks fail on any attempt to format a private host error,
// even when no renderer is present to display the resulting message.
type privateHostError struct{ formatted atomic.Bool }

func (e *privateHostError) Error() string {
	e.formatted.Store(true)
	return "private host path /secret/profile"
}

// Written before the permission UI and host implementation. Failures: passive
// reads request permission; settings opening implies a grant; blocked reads
// block guidance; unsupported/error states become granted; stale callback or
// cancelled completions overwrite current state. Native permission calls are
// substituted only at the Desktop host boundary, never by granting OS access.
func scenarioSettingsShortcuts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	tmp, daemon := "/tmp", "unicd"
	if runtime.GOOS == "windows" {
		tmp, daemon = os.TempDir(), "unicd.exe"
	}
	private, err := os.MkdirTemp(tmp, "unic-permissions-")
	if err != nil {
		t.Fatal(err)
	}
	private, err = filepath.EvalSymlinks(private)
	if err != nil {
		t.Fatal(err)
	}
	checks := []string{}
	receipt := map[string]any{"native_ui": false, "renderer": false, "native_permission": false, "system_clipboard": false}
	defer func() {
		cleanupErr := os.RemoveAll(private)
		if cleanupErr != nil {
			t.Error(cleanupErr)
		}
		receipt["cleanup_passed"] = cleanupErr == nil
		receipt["passed"] = !t.Failed()
		receipt["checks"] = checks
		if out := os.Getenv("UNIC_DESKTOP_E2E_CASE_RECEIPT"); out != "" {
			raw, err := json.MarshalIndent(receipt, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(out, raw, 0600); err != nil {
				t.Error(err)
			}
		}
	}()
	exe := filepath.Join(private, daemon)
	buildLiveDaemon(ctx, t, exe)
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(binary)
	receipt["unicd_sha256"] = hex.EncodeToString(digest[:])
	home := filepath.Join(private, "home")
	seed, err := engine.New(ctx, engine.Options{DataDir: home, MigrationMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\nenabled=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "UNIC_") {
			env = append(env, value)
		}
	}
	proc := exec.CommandContext(ctx, exe)
	proc.Env = append(env, "UNIC_HOME="+home, "UNIC_RENDEZVOUS_URL=http://127.0.0.1:1")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	defer func() {
		// Windows cannot send os.Interrupt. Stop only the child generation
		// on this profile's socket, bounding both the request and process exit.
		deadline := time.AfterFunc(8*time.Second, cancel)
		defer deadline.Stop()
		svc, err := client.Service(ctx)
		switch {
		case err != nil:
			t.Errorf("identify private service: %v", err)
		case svc.PID != proc.Process.Pid:
			t.Error("private service did not match the launched process")
		default:
			if err := client.StopService(ctx, svc.ID); err != nil {
				t.Errorf("stop private service: %v", err)
			}
		}
		if err := proc.Wait(); err != nil {
			t.Errorf("wait for private service: %v", err)
		}
	}()
	var screen *Desktop
	wait := func(label string, check func() bool) {
		t.Helper()
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			if screen != nil {
				screen.d.live.advance(screen.d)
			}
			if check() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("service", func() bool { _, err := client.Status(ctx); return err == nil })
	screen = fixtureDesktopWithAudit(ctx, client, true)
	defer screen.Close()
	wait("production binding", func() bool { return screen.d.live.Browse.Loaded && !screen.d.live.Browse.Loading })
	d := screen.d
	navigation := map[string]func(){}
	for _, id := range []string{desktopkeys.All, desktopkeys.Devices, desktopkeys.Plugins, desktopkeys.Audit, desktopkeys.Favorites} {
		actionID := id
		if !d.hasKeyboardAction(actionID) {
			t.Fatalf("navigation action %s is unavailable", actionID)
		}
		navigation[actionID] = func() { d.runKeyboardAction(actionID) }
	}
	defaults := shortcutkey.Commands(nil, navigation)
	for _, step := range []struct{ key, page, library string }{
		{"mod+1", "history", "all"},
		{"mod+2", "devices", ""},
		{"mod+3", "plugins", ""},
		{"mod+4", "audit", ""},
		{"mod+shift+f", "history", "pinned"},
	} {
		var sequence shortcutkey.Sequence
		if !sequence.Take(shortcutkey.ParseStroke(step.key), defaults) || d.page != step.page ||
			(step.library != "" && d.live.Browse.Scope.Value != step.library) {
			t.Fatalf("default shortcut %s opened page %q and library %q, expected %q and %q", step.key, d.page, d.live.Browse.Scope.Value, step.page, step.library)
		}
	}
	checks = append(checks, "default Command/Ctrl+1/2/3/4 navigates History, Devices, Plugins, and Audit; Command/Ctrl+Shift+F opens Favorites")
	cfg := fixtureSession(d.live).Settings.Current().Config
	cfg.Desktop.Shortcuts = map[string][]string{
		desktopkeys.Search:       {"mod+shift+j mod+s"},
		desktopkeys.Tags:         {},
		desktopkeys.PanelActions: {"mod+k"},
		"quickPanel.copy":        {"mod+j mod+c"},
		"quickPanel.preview":     {},
		desktopkeys.ShowMain:     {"ctrl+alt+j ctrl+alt+h"},
		desktopkeys.TogglePanel:  {"ctrl+alt+u ctrl+alt+p", "hold:alt:2s", "hold:f8:750ms"},
	}
	var exported []string
	screen.SetWaylandExport(func(cfg preferences.Desktop, _ wayland.Compositor) wayland.Export {
		exported = slices.Clone(cfg.Shortcuts[desktopkeys.Search])
		return wayland.Export{}
	})
	d.openSettingsSection("shortcuts")
	d.editSettings(settings.Editor{}.Shortcuts(cfg.Desktop.Shortcuts))
	wait("saved shortcut configuration", func() bool {
		return !d.live.Busy && len(fixtureSession(d.live).Settings.Current().Config.Desktop.Shortcuts) == len(cfg.Desktop.Shortcuts)
	})
	if !slices.Equal(exported, cfg.Desktop.Shortcuts[desktopkeys.Search]) {
		t.Fatal("saved shortcuts did not reach the Wayland host")
	}
	exported = nil
	d.applyWindowMetadata(window.Metadata{Fields: refresh.Config})
	if !slices.Equal(exported, cfg.Desktop.Shortcuts[desktopkeys.Search]) {
		t.Fatal("configuration refresh did not reach the Wayland host")
	}
	d.switchWorkspace("history")
	exported = nil
	d.applyWindowMetadata(window.Metadata{Fields: refresh.Config})
	if exported != nil {
		t.Fatal("hidden shortcut controls requested a Wayland export")
	}
	checks = append(checks, "saved and refreshed shortcuts reach the Wayland host only during the shortcut visit")
	reopened := fixtureDesktopWithAudit(ctx, client, true)
	defer reopened.Close()
	wait("reopened shortcut configuration", func() bool {
		reopened.d.live.advance(reopened.d)
		return reopened.d.live.Browse.Loaded && !reopened.d.live.Browse.Loading
	})
	saved := fixtureSession(reopened.d.live).Settings.Current().Config.Desktop.Shortcuts
	if !slices.Equal(saved[desktopkeys.TogglePanel], cfg.Desktop.Shortcuts[desktopkeys.TogglePanel]) {
		t.Fatal("global sequence and hold alternatives did not survive reopening")
	}
	wantHint := "Ctrl+Alt+J Ctrl+Alt+H"
	if runtime.GOOS == "darwin" {
		wantHint = "⌃+⌥+J ⌃+⌥+H"
	}
	if got := shortcutkey.Hint(saved, desktopkeys.ShowMain); got != wantHint {
		t.Fatalf("reopened shortcut hint = %q, want %q", got, wantHint)
	}
	checks = append(checks, "reopened shortcut hint uses "+wantHint)
	if bindings, ok := saved[desktopkeys.Tags]; !ok || len(bindings) != 0 {
		t.Fatal("disabled shortcut did not survive reopening the binding")
	}
	if keys, ok := saved["quickPanel.preview"]; !ok || len(keys) != 0 || strings.Join(saved["quickPanel.copy"], " ") != "mod+j mod+c" {
		t.Fatal("reopened panel lost disabled preview or two-step copy")
	}
	checks = append(checks, "reopened panel retains two-step copy and disabled preview")
	var ran int
	bindings := shortcutkey.Commands(saved, map[string]func(){desktopkeys.Search: func() { ran++ }})
	var sequence shortcutkey.Sequence
	if !sequence.Take(shortcutkey.ParseStroke("mod+shift+j"), bindings) || ran != 0 ||
		!sequence.Take(shortcutkey.ParseStroke("mod+s"), bindings) || ran != 1 {
		t.Fatal("persisted two-step shortcut did not dispatch exactly once")
	}
	conflict := *fixtureSession(reopened.d.live).Settings.Current()
	conflict.Config.Desktop.Shortcuts = maps.Clone(conflict.Config.Desktop.Shortcuts)
	conflict.Config.Desktop.Shortcuts[desktopkeys.Tags] = []string{"mod+shift+j"}
	raw, err := toml.Marshal(conflict.Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SaveConfig(ctx, conflict.Revision, raw); err == nil {
		t.Fatal("service accepted an overlapping shortcut")
	}
	state, err := client.Config(ctx)
	if err != nil || state.Revision != conflict.Revision {
		t.Fatalf("rejected collision changed the configuration: %v", err)
	}
	checks = append(checks, "real service persists two-step, disabled, and separate-scope shortcuts, and rejects a prefix collision without a revision change")
	for _, invalid := range []struct{ action, binding string }{
		{desktopkeys.Search, "hold:k:1s"},
		{desktopkeys.ShowFavorites, "hold:option:1s"},
		{desktopkeys.ShowFavorites, "f8"},
		{desktopkeys.ShowFavorites, "hold:ctrl+v:2s"},
		{desktopkeys.ShowFavorites, "hold:k j:2s"},
		{desktopkeys.ShowFavorites, "hold:k\u00a0j:2s"},
		{desktopkeys.ShowFavorites, "hold::2s"},
		{desktopkeys.ShowFavorites, "hold:unknown:2s"},
		{desktopkeys.ShowFavorites, "hold:shift:0s"},
		{desktopkeys.ShowFavorites, "hold:shift:-1s"},
		{desktopkeys.ShowFavorites, "hold:shift:2"},
		{desktopkeys.ShowFavorites, "hold:shift:999999999999h"},
	} {
		state.Config.Desktop.Shortcuts[invalid.action] = []string{invalid.binding}
		raw, err := toml.Marshal(state.Config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = client.SaveConfig(ctx, state.Revision, raw); err == nil {
			t.Fatalf("service accepted invalid hold %s for %s", invalid.binding, invalid.action)
		}
		state, err = client.Config(ctx)
		if err != nil || state.Revision != conflict.Revision {
			t.Fatalf("rejected hold changed the configuration: %v", err)
		}
	}
	checks = append(checks, "global holds coexist with sequences and survive reopening. Invalid keys, scopes, durations and duplicate holds preserve the revision")
	verifyRevisionWrites(ctx, t, filepath.Join(home, "unic.sock"), state)
	checks = append(checks, "two writers observe a real 409, ignore a superseded reply and preserve a saved revision after an injected application failure")
	// A fast second toggle must be visible immediately. It must use the
	// returned revision, without racing or resubmitting the first write.
	panelClient := api.NewClient(filepath.Join(home, "unic.sock"))
	var panelWrites atomic.Int32
	panelClient.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPut && r.URL.Path == "/v1/config" {
				panelWrites.Add(1)
			}
			return next.RoundTrip(r)
		})
	})
	panel := fixtureLiveQuick(ctx, panelClient, "light")
	defer panel.binding.Events.Close()
	wait("panel configuration", func() bool {
		panel.Poll()
		return panel.session.Settings.Current().Revision != ""
	})
	panel.RunAction("toggle_stack_mode")
	if panel.binding.Settings.StackDisplayMode() != config.StackDisplayCue {
		t.Fatal("first stack toggle was not projected immediately")
	}
	panel.RunAction("toggle_stack_mode")
	if panel.binding.Settings.StackDisplayMode() != config.StackDisplayCursor {
		t.Fatal("second stack toggle was lost while waiting for a reply")
	}
	wait("serial stack writes", func() bool {
		panel.Poll()
		return !panel.binding.Busy
	})
	persisted, err := client.Config(ctx)
	if err != nil || panelWrites.Load() != 2 || panel.binding.Message != "" ||
		panel.session.Settings.Current().Revision != persisted.Revision ||
		persisted.Config.Desktop.Stack.DisplayModeOrDefault() != config.StackDisplayCursor {
		t.Fatal("stack toggles did not persist in order with the returned revision")
	}
	checks = append(checks, "two rapid stack toggles reflect both intents and persist through two serial writes")
	var opens atomic.Int32
	open := func(context.Context) error { opens.Add(1); return nil }
	for _, status := range []string{"denied", "granted", "unknown", "unsupported"} {
		screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return status, nil }, open)
		d.settings.RefreshPermission()
		wait("permission read "+status, func() bool { return !d.live.ShortcutPermission.Loading })
		if d.live.ShortcutPermission.Status != status || d.live.Toasts.Has("shortcut-perm") || opens.Load() != 0 {
			t.Fatalf("passive status %s incorrectly opened settings or changed state", status)
		}
	}
	checks = append(checks, "passive reads preserve distinct denied/granted/unknown/unsupported states without settings actions")
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "denied", nil }, open)
	d.settings.RefreshPermission()
	wait("denied before guidance", func() bool { return !d.live.ShortcutPermission.Loading })
	d.settings.OpenPermissionSettings()
	wait("explicit guidance", func() bool { return !d.live.ShortcutPermission.Opening })
	if opens.Load() != 1 || d.live.ShortcutPermission.Status != "denied" || !d.live.Toasts.Has("shortcut-perm-open") {
		t.Fatal("settings guidance was counted as permission grant")
	}
	checks = append(checks, "only explicit guidance opens settings and it never grants permission")
	failure := &privateHostError{}
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "granted", failure }, open)
	d.settings.RefreshPermission()
	wait("read failure", func() bool { return !d.live.ShortcutPermission.Loading })
	if d.live.ShortcutPermission.Status != "unknown" || !d.live.Toasts.Has("shortcut-perm") || failure.formatted.Load() {
		t.Fatal("failed read became granted or leaked a raw native error")
	}
	checks = append(checks, "failed native reads become sanitized unknown state")
	started, release, completed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) {
		close(started)
		<-release
		defer close(completed)
		return "denied", nil
	}, open)
	d.settings.RefreshPermission()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	d.settings.OpenPermissionSettings()
	wait("guidance overlaps read", func() bool { return !d.live.ShortcutPermission.Opening })
	if !d.live.ShortcutPermission.Loading || opens.Load() != 2 {
		t.Fatal("blocked status read prevented independent settings guidance")
	}
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "granted", nil }, open)
	d.settings.RefreshPermission()
	wait("replacement permission result", func() bool {
		return !d.live.ShortcutPermission.Loading && d.live.ShortcutPermission.Status == "granted"
	})
	close(release)
	<-completed
	// The old callback completed before returning its result. Drain all returned
	// work while waiting for the production queue to settle, then inspect state.
	until := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(until) {
		d.live.advance(d)
		time.Sleep(5 * time.Millisecond)
	}
	if d.live.ShortcutPermission.Status != "granted" {
		t.Fatal("a replaced callback overwrote the newer permission state")
	}
	checks = append(checks, "settings guidance does not block on reads and replaced callbacks cannot overwrite newer state")
	d.live.Toasts.Dismiss("shortcut-perm-open")
	late := make(chan struct{})
	lateDone := make(chan struct{})
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "denied", nil }, func(context.Context) error {
		<-late
		defer close(lateDone)
		return nil
	})
	d.settings.OpenPermissionSettings()
	screen.Close()
	close(late)
	<-lateDone
	until = time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(until) {
		d.live.advance(d)
		time.Sleep(5 * time.Millisecond)
	}
	if d.live.Toasts.Has("shortcut-perm-open") {
		t.Fatal("cancelled settings action published a late success")
	}
	checks = append(checks, "cancelled Desktop actions cannot publish late settings-open success")
}

// Both windows use the real service. Only the post-save apply failure and
// restart notice are injected into the third successful response.
func verifyRevisionWrites(ctx context.Context, t *testing.T, socket string, initial config.State) {
	t.Helper()
	client := api.NewClient(socket)
	var puts int
	var inject bool
	client.WrapTransport(func(next http.RoundTripper) http.RoundTripper {
		return browsingTransport(func(r *http.Request) (*http.Response, error) {
			response, err := next.RoundTrip(r)
			if r.Method != http.MethodPut || r.URL.Path != "/v1/config" {
				return response, err
			}
			puts++
			if err != nil || !inject || response.StatusCode != http.StatusOK {
				return response, err
			}
			inject = false
			var saved config.State
			err = json.NewDecoder(response.Body).Decode(&saved)
			_ = response.Body.Close()
			if err != nil {
				return nil, err
			}
			saved.ApplyError = "fixture"
			saved.RestartRequired = []string{"plugins.settings"}
			raw, err := json.Marshal(saved)
			if err != nil {
				return nil, err
			}
			response.Body = io.NopCloser(bytes.NewReader(raw))
			response.ContentLength = int64(len(raw))
			return response, nil
		})
	})
	a, b := settings.New(initial), settings.New(initial)
	begin := func(s *settings.Session, mode string) *settings.Write {
		w, err := s.Begin(settings.ColorMode(mode))
		if err != nil {
			t.Fatal("settings write was not admitted")
		}
		return w
	}
	old := a.Read()
	old.Load(ctx, client)
	first := begin(a, "dark")
	if _, err := a.Begin(settings.ColorMode("light")); err == nil || a.Current().Config.Desktop.ColorMode != "dark" {
		t.Fatal("duplicate intent replaced the pending controls")
	}
	held := first.Save(ctx, client)
	conflict := begin(b, "light").Save(ctx, client)
	err := b.Finish(conflict)
	failure, ok := errors.AsType[*api.Error](err)
	if !ok || failure.Status != http.StatusConflict || puts != 2 || b.Current().Revision == initial.Revision || b.Current().Config.Desktop.ColorMode != "dark" {
		t.Fatal("a conflict must reconcile without a second PUT")
	}
	if err := b.Finish(begin(b, "light").Save(ctx, client)); err != nil {
		t.Fatal("reconciled writer did not use latest revision")
	}
	current := *b.Current()
	a.Observe(current)
	if a.Finish(held) == nil || a.Accept(old) || a.Current().Revision != current.Revision || a.Current().Config.Desktop.ColorMode != "light" {
		t.Fatal("held completion or stale refresh replaced newer configuration")
	}
	inject = true
	err = a.Finish(begin(a, "dark").Save(ctx, client))
	persisted, readErr := client.Config(ctx)
	if readErr != nil || api.ReasonOf(err) != "config_apply_failed" || a.Current().Revision == current.Revision || a.Current().Revision != persisted.Revision || a.Current().ApplyError == "" || !slices.Contains(a.Current().RestartRequired, "plugins.settings") {
		t.Fatal("saved but unapplied response lost revision or restart notice")
	}
	if err := a.Finish(begin(a, "system").Save(ctx, client)); err != nil || puts != 5 {
		t.Fatal("next intent failed to use the stored revision exactly once")
	}
}
