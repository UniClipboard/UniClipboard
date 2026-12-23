package desktopui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Written before the permission UI and host implementation. Failures: passive
// reads request permission; settings opening implies a grant; blocked reads
// block guidance; unsupported/error states become granted; stale callback or
// cancelled completions overwrite current state. Native permission calls are
// substituted only at the Desktop host boundary, never by granting OS access.
func scenarioSettingsShortcuts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.MkdirTemp("/tmp", "unic-permissions-")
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
	exe := filepath.Join(private, "unicd")
	build := exec.CommandContext(ctx, "go", "build", "-race", "-o", exe, "./app/service/cmd/unicd")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build service: %v\n%s", err, out)
	}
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
	defer func() {
		if err := proc.Process.Signal(os.Interrupt); err != nil {
			t.Error(err)
		}
		if err := proc.Wait(); err != nil {
			t.Error(err)
		}
	}()
	client := api.NewClient(filepath.Join(home, "unic.sock"))
	var screen *Desktop
	wait := func(label string, check func() bool) {
		t.Helper()
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			if screen != nil {
				screen.d.live.poll(screen.d)
			}
			if check() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout: %s", label)
	}
	wait("service", func() bool { _, err := client.Status(ctx); return err == nil })
	screen = NewDesktopWithAudit(ctx, client, true)
	defer screen.Close()
	wait("production binding", func() bool { return screen.d.live.loaded && !screen.d.live.loading })
	d := screen.d
	navigation := map[string]func(){}
	for _, id := range []string{desktopkeys.All, desktopkeys.Devices, desktopkeys.Plugins, desktopkeys.Audit, desktopkeys.Favorites} {
		actionID := id
		if !d.hasKeyboardAction(actionID) {
			t.Fatalf("navigation action %s is unavailable", actionID)
		}
		navigation[actionID] = func() { d.runKeyboardAction(actionID) }
	}
	defaults := shortcutCommands(nil, navigation)
	for _, step := range []struct{ key, page, library string }{
		{"mod+1", "history", "all"},
		{"mod+2", "devices", ""},
		{"mod+3", "plugins", ""},
		{"mod+4", "audit", ""},
		{"mod+shift+f", "history", "pinned"},
	} {
		var sequence shortcutSequence
		if !sequence.take(parseStroke(step.key), defaults) || d.page != step.page ||
			(step.library != "" && d.nav.Value != step.library) {
			t.Fatalf("default shortcut %s opened page %q and library %q, expected %q and %q", step.key, d.page, d.nav.Value, step.page, step.library)
		}
	}
	checks = append(checks, "default Command/Ctrl+1/2/3/4 navigates History, Devices, Plugins, and Audit; Command/Ctrl+Shift+F opens Favorites")
	cfg := d.live.config.Config
	cfg.Desktop.Shortcuts = map[string][]string{
		desktopkeys.Search:       {"mod+shift+j mod+s"},
		desktopkeys.Tags:         {},
		desktopkeys.PanelActions: {"mod+k"},
		"quickPanel.copy":        {"mod+j mod+c"},
		"quickPanel.preview":     {},
		desktopkeys.ShowMain:     {"ctrl+alt+j ctrl+alt+h"},
		desktopkeys.TogglePanel:  {"ctrl+alt+u ctrl+alt+p", "hold:alt:2s", "hold:f8:750ms"},
	}
	d.saveLiveConfig(cfg)
	wait("saved shortcut configuration", func() bool {
		return !d.live.busy && len(d.live.config.Config.Desktop.Shortcuts) == len(cfg.Desktop.Shortcuts)
	})
	reopened := NewDesktopWithAudit(ctx, client, true)
	defer reopened.Close()
	wait("reopened shortcut configuration", func() bool {
		reopened.d.live.poll(reopened.d)
		return reopened.d.live.loaded && !reopened.d.live.loading
	})
	saved := reopened.d.live.config.Config.Desktop.Shortcuts
	if !slices.Equal(saved[desktopkeys.TogglePanel], cfg.Desktop.Shortcuts[desktopkeys.TogglePanel]) {
		t.Fatal("global sequence and hold alternatives did not survive reopening")
	}
	wantHint := "Ctrl+Alt+J Ctrl+Alt+H"
	if runtime.GOOS == "darwin" {
		wantHint = "Ctrl+Option+J Ctrl+Option+H"
	}
	if got := shortcutHint(saved, desktopkeys.ShowMain); got != wantHint {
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
	bindings := shortcutCommands(saved, map[string]func(){desktopkeys.Search: func() { ran++ }})
	var sequence shortcutSequence
	if !sequence.take(parseStroke("mod+shift+j"), bindings) || ran != 0 ||
		!sequence.take(parseStroke("mod+s"), bindings) || ran != 1 {
		t.Fatal("persisted two-step shortcut did not dispatch exactly once")
	}
	conflict := reopened.d.live.config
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
	var opens atomic.Int32
	open := func(context.Context) error { opens.Add(1); return nil }
	for _, status := range []string{"denied", "granted", "unknown", "unsupported"} {
		screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return status, nil }, open)
		d.refreshShortcutPermission()
		wait("permission read "+status, func() bool { return !d.shortcuts.loading })
		if d.shortcuts.status != status || d.shortcuts.err != "" || opens.Load() != 0 {
			t.Fatalf("passive status %s incorrectly opened settings or changed state", status)
		}
	}
	checks = append(checks, "passive reads preserve distinct denied/granted/unknown/unsupported states without settings actions")
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "denied", nil }, open)
	d.refreshShortcutPermission()
	wait("denied before guidance", func() bool { return !d.shortcuts.loading })
	d.openShortcutPermissionSettings()
	wait("explicit guidance", func() bool { return !d.shortcuts.opening })
	if opens.Load() != 1 || d.shortcuts.status != "denied" || d.shortcuts.notice == "" {
		t.Fatal("settings guidance was counted as permission grant")
	}
	checks = append(checks, "only explicit guidance opens settings and it never grants permission")
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "granted", errors.New("private native error") }, open)
	d.refreshShortcutPermission()
	wait("read failure", func() bool { return !d.shortcuts.loading })
	if d.shortcuts.status != "unknown" || d.shortcuts.err == "" || strings.Contains(d.shortcuts.err, "private") {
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
	d.refreshShortcutPermission()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	d.openShortcutPermissionSettings()
	wait("guidance overlaps read", func() bool { return !d.shortcuts.opening })
	if !d.shortcuts.loading || opens.Load() != 2 {
		t.Fatal("blocked status read prevented independent settings guidance")
	}
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "granted", nil }, open)
	d.refreshShortcutPermission()
	wait("replacement permission result", func() bool { return !d.shortcuts.loading && d.shortcuts.status == "granted" })
	close(release)
	<-completed
	// The old callback completed before returning its result. Drain all returned
	// work while waiting for the production queue to settle, then inspect state.
	until := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(until) {
		d.live.poll(d)
		time.Sleep(5 * time.Millisecond)
	}
	if d.shortcuts.status != "granted" {
		t.Fatal("a replaced callback overwrote the newer permission state")
	}
	checks = append(checks, "settings guidance does not block on reads and replaced callbacks cannot overwrite newer state")
	late := make(chan struct{})
	lateDone := make(chan struct{})
	screen.SetShortcutPermissionActions(func(context.Context) (string, error) { return "denied", nil }, func(context.Context) error {
		<-late
		defer close(lateDone)
		return nil
	})
	d.openShortcutPermissionSettings()
	screen.Close()
	close(late)
	<-lateDone
	until = time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(until) {
		d.live.poll(d)
		time.Sleep(5 * time.Millisecond)
	}
	if d.shortcuts.notice != "" {
		t.Fatal("cancelled settings action published a late success")
	}
	checks = append(checks, "cancelled Desktop actions cannot publish late settings-open success")
}
