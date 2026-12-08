package waylandbinds

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestIsWaylandSession(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		goos             string
		isWaylandDisplay bool
		env              map[string]string
		want             bool
	}{
		{
			name:             "darwin-never-visible",
			goos:             "darwin",
			isWaylandDisplay: true,
			env:              map[string]string{"WAYLAND_DISPLAY": "wayland-0", "XDG_SESSION_TYPE": "wayland"},
			want:             false,
		},
		{
			name:             "windows-never-visible",
			goos:             "windows",
			isWaylandDisplay: true,
			env:              map[string]string{"WAYLAND_DISPLAY": "wayland-0", "XDG_SESSION_TYPE": "wayland"},
			want:             false,
		},
		{
			name:             "linux-pure-x11-hidden",
			goos:             "linux",
			isWaylandDisplay: false,
			env:              map[string]string{"DISPLAY": ":0", "XDG_SESSION_TYPE": "x11"},
			want:             false,
		},
		{
			name:             "linux-wayland-display-visible",
			goos:             "linux",
			isWaylandDisplay: true,
			env:              map[string]string{},
			want:             true,
		},
		{
			name:             "linux-xwayland-env-visible",
			goos:             "linux",
			isWaylandDisplay: false,
			env:              map[string]string{"DISPLAY": ":0", "WAYLAND_DISPLAY": "wayland-1"},
			want:             true,
		},
		{
			name:             "linux-xdg-session-type-wayland-visible",
			goos:             "linux",
			isWaylandDisplay: false,
			env:              map[string]string{"XDG_SESSION_TYPE": "Wayland"},
			want:             true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := IsWaylandSession(tc.goos, tc.isWaylandDisplay, func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("IsWaylandSession(%q, %v) = %v, want %v", tc.goos, tc.isWaylandDisplay, got, tc.want)
			}
		})
	}
}

func TestDetectCompositor(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		env  map[string]string
		want Compositor
	}{
		{
			name: "niri-socket",
			env:  map[string]string{"NIRI_SOCKET": "/run/user/1000/niri.wayland-1.sock"},
			want: CompositorNiri,
		},
		{
			name: "niri-desktop",
			env:  map[string]string{"XDG_CURRENT_DESKTOP": "niri"},
			want: CompositorNiri,
		},
		{
			name: "hyprland-signature",
			env:  map[string]string{"HYPRLAND_INSTANCE_SIGNATURE": "abc123"},
			want: CompositorHyprland,
		},
		{
			name: "sway-socket",
			env:  map[string]string{"SWAYSOCK": "/run/user/1000/sway-ipc.sock"},
			want: CompositorSway,
		},
		{
			name: "unknown-falls-back-generic",
			env:  map[string]string{"XDG_CURRENT_DESKTOP": "GNOME"},
			want: CompositorGeneric,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := DetectCompositor(func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("DetectCompositor() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAllGlobalActionsAreExportable(t *testing.T) {
	t.Parallel()

	shortcuts := map[string][]string{}
	keys := []string{"ctrl+alt+1", "ctrl+alt+2", "ctrl+alt+3", "ctrl+alt+4", "ctrl+alt+5", "ctrl+alt+6"}
	globalCount := 0
	for _, act := range desktopkeys.ActionsForPlatform() {
		if act.Scope != desktopkeys.Global {
			continue
		}
		if _, ok := globalActionSpecs[act.ID]; !ok {
			t.Fatalf("global action %q (%s) is missing from waylandbinds.globalActionSpecs", act.ID, act.Label)
		}
		shortcuts[act.ID] = []string{keys[globalCount%len(keys)]}
		globalCount++
	}
	if globalCount == 0 {
		t.Fatal("expected at least one global action")
	}

	res := Render(config.Desktop{Shortcuts: shortcuts}, CompositorNiri, CommandSpec{Executable: "/usr/bin/unic-desktop"}, "/home/tester/.config")
	if res.BindingCount != globalCount {
		t.Fatalf("BindingCount = %d, want %d (all global actions); content:\n%s", res.BindingCount, globalCount, res.Content)
	}
}

func TestRenderNiriHyprlandSwayAndSkipTwoStep(t *testing.T) {
	t.Parallel()

	desktop := config.Desktop{
		Shortcuts: map[string][]string{
			desktopkeys.TogglePanel:   {"ctrl+alt+v", "ctrl+k v"},
			desktopkeys.ToggleStack:   {"ctrl+alt+c"},
			desktopkeys.ShowMain:      {"super+shift+m"},
			desktopkeys.ShowFavorites: {"ctrl+alt+f"},
		},
	}
	spec := CommandSpec{Executable: "/usr/local/bin/unic-desktop"}
	cfgDir := "/home/tester/.config"

	niri := Render(desktop, CompositorNiri, spec, cfgDir)
	if niri.BindingCount != 4 {
		t.Fatalf("niri BindingCount = %d, want 4 (content:\n%s)", niri.BindingCount, niri.Content)
	}
	if niri.SkippedTwoStep != 1 {
		t.Fatalf("niri SkippedTwoStep = %d, want 1", niri.SkippedTwoStep)
	}
	wantInclude := `include "/home/tester/.config/unic/niri-binds.kdl"`
	if niri.IncludeLine != wantInclude {
		t.Fatalf("niri IncludeLine = %q, want %q", niri.IncludeLine, wantInclude)
	}
	for _, want := range []string{
		`Ctrl+Alt+V hotkey-overlay-title="Open UniClipboard Quick Panel" { spawn "/usr/local/bin/unic-desktop" "--quick-panel"; }`,
		`Ctrl+Alt+C hotkey-overlay-title="Toggle UniClipboard Floating Stack" { spawn "/usr/local/bin/unic-desktop" "--stack"; }`,
		`Shift+Super+M hotkey-overlay-title="Open UniClipboard" { spawn "/usr/local/bin/unic-desktop"; }`,
		`Ctrl+Alt+F hotkey-overlay-title="Open UniClipboard Favorites" { spawn "/usr/local/bin/unic-desktop" "--quick-panel-favorites"; }`,
	} {
		if !strings.Contains(niri.Content, want) {
			t.Fatalf("niri content missing %q:\n%s", want, niri.Content)
		}
	}

	hypr := Render(desktop, CompositorHyprland, spec, cfgDir)
	if !strings.Contains(hypr.Content, "bind = CTRL ALT, V, exec, /usr/local/bin/unic-desktop --quick-panel") {
		t.Fatalf("unexpected hyprland content:\n%s", hypr.Content)
	}
	if hypr.IncludeLine != "source = /home/tester/.config/unic/hyprland-binds.conf" {
		t.Fatalf("unexpected hyprland include line: %q", hypr.IncludeLine)
	}

	sway := Render(desktop, CompositorSway, spec, cfgDir)
	if !strings.Contains(sway.Content, "bindsym Control+Mod1+v exec /usr/local/bin/unic-desktop --quick-panel") {
		t.Fatalf("unexpected sway content:\n%s", sway.Content)
	}
	if sway.IncludeLine != "include /home/tester/.config/unic/sway-binds.conf" {
		t.Fatalf("unexpected sway include line: %q", sway.IncludeLine)
	}
}

func TestRenderIncludesUnicHomeWhenSet(t *testing.T) {
	t.Parallel()

	desktop := config.Desktop{
		Shortcuts: map[string][]string{
			desktopkeys.TogglePanel: {"ctrl+alt+v"},
			desktopkeys.ToggleStack: {},
		},
	}
	spec := CommandSpec{
		Executable: "/home/mark/.local/opt/unic/unic-desktop",
		UnicHome:   "/home/mark/.local/share/unic-test/profile",
	}
	res := Render(desktop, CompositorNiri, spec, "/home/mark/.config")
	want := `spawn "env" "UNIC_HOME=/home/mark/.local/share/unic-test/profile" "/home/mark/.local/opt/unic/unic-desktop" "--quick-panel"`
	if !strings.Contains(res.Content, want) {
		t.Fatalf("expected UNIC_HOME env wrapper %q in:\n%s", want, res.Content)
	}
}

func TestSyncManagedFileAtomicAndIdempotent(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	desktop := config.Desktop{
		Shortcuts: map[string][]string{
			desktopkeys.TogglePanel: {"ctrl+alt+v"},
			desktopkeys.ToggleStack: {"ctrl+alt+c"},
		},
	}
	spec := CommandSpec{Executable: "/usr/bin/unic-desktop"}

	res1, changed1, err := SyncForDesktop(desktop, CompositorNiri, spec, dir)
	if err != nil {
		t.Fatalf("first SyncForDesktop failed: %v", err)
	}
	if !changed1 {
		t.Fatal("expected first SyncForDesktop to report changed=true")
	}
	if res1.ManagedPath != filepath.Join(dir, "unic", "niri-binds.kdl") {
		t.Fatalf("unexpected ManagedPath: %q", res1.ManagedPath)
	}
	raw, err := os.ReadFile(res1.ManagedPath)
	if err != nil {
		t.Fatalf("read managed file: %v", err)
	}
	if string(raw) != res1.Content {
		t.Fatalf("managed file content mismatch")
	}

	// Second sync with identical settings must be a no-op.
	_, changed2, err := SyncForDesktop(desktop, CompositorNiri, spec, dir)
	if err != nil {
		t.Fatalf("second SyncForDesktop failed: %v", err)
	}
	if changed2 {
		t.Fatal("expected identical SyncForDesktop to report changed=false")
	}

	// Changing a binding must update the file atomically.
	desktop.Shortcuts[desktopkeys.TogglePanel] = []string{"super+v"}
	res3, changed3, err := SyncForDesktop(desktop, CompositorNiri, spec, dir)
	if err != nil {
		t.Fatalf("third SyncForDesktop failed: %v", err)
	}
	if !changed3 {
		t.Fatal("expected updated binding SyncForDesktop to report changed=true")
	}
	raw3, err := os.ReadFile(res3.ManagedPath)
	if err != nil {
		t.Fatalf("read updated managed file: %v", err)
	}
	if !strings.Contains(string(raw3), "Super+V ") {
		t.Fatalf("expected updated Super+V binding in:\n%s", string(raw3))
	}
}
