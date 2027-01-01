// Package waylandbinds generates and syncs Wayland compositor shortcut include files
// for compositors (such as Niri, Sway, and Hyprland) that do not expose
// org.freedesktop.portal.GlobalShortcuts or where compositor-managed binds are preferred.
package waylandbinds

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/preferences"
)

type Compositor = wayland.Compositor

const (
	CompositorNiri     = wayland.CompositorNiri
	CompositorHyprland = wayland.CompositorHyprland
	CompositorSway     = wayland.CompositorSway
	CompositorGeneric  = wayland.CompositorGeneric
)

// AllCompositors lists the selectable compositor formats in UI order.
var AllCompositors = []Compositor{
	CompositorNiri,
	CompositorHyprland,
	CompositorSway,
	CompositorGeneric,
}

// CommandSpec describes how the compositor should invoke unic-desktop.
type CommandSpec struct {
	Executable string
	UnicHome   string
}

type RenderResult = wayland.RenderResult

// IsWaylandSession reports whether the host is running on Linux inside a Wayland session.
// It always returns false on non-Linux operating systems (macOS, Windows, etc.).
func IsWaylandSession(goos string, isWaylandDisplay bool, getenv func(string) string) bool {
	if goos != "linux" {
		return false
	}
	if isWaylandDisplay {
		return true
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	return strings.TrimSpace(getenv("WAYLAND_DISPLAY")) != "" ||
		strings.EqualFold(strings.TrimSpace(getenv("XDG_SESSION_TYPE")), "wayland")
}

// DetectCompositor inspects Wayland session environment variables to identify the active compositor.
func DetectCompositor(getenv func(string) string) Compositor {
	if getenv == nil {
		getenv = os.Getenv
	}
	if strings.TrimSpace(getenv("NIRI_SOCKET")) != "" {
		return CompositorNiri
	}
	if strings.TrimSpace(getenv("HYPRLAND_INSTANCE_SIGNATURE")) != "" {
		return CompositorHyprland
	}
	if strings.TrimSpace(getenv("SWAYSOCK")) != "" {
		return CompositorSway
	}
	desktop := strings.ToLower(strings.TrimSpace(getenv("XDG_CURRENT_DESKTOP")) + ":" + strings.TrimSpace(getenv("XDG_SESSION_DESKTOP")))
	switch {
	case strings.Contains(desktop, "niri"):
		return CompositorNiri
	case strings.Contains(desktop, "hyprland"):
		return CompositorHyprland
	case strings.Contains(desktop, "sway"):
		return CompositorSway
	default:
		return CompositorGeneric
	}
}

// DefaultCommandSpec resolves the running unic-desktop executable path and optional UNIC_HOME.
func DefaultCommandSpec() CommandSpec {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		exe = "unic-desktop"
	} else if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil && resolved != "" {
		exe = resolved
	}
	return CommandSpec{
		Executable: exe,
		UnicHome:   strings.TrimSpace(os.Getenv("UNIC_HOME")),
	}
}

// DefaultConfigDir returns the base user config directory (respecting XDG_CONFIG_HOME).
func DefaultConfigDir() string {
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".config")
	}
	return ""
}

// SupportsInclude reports whether the compositor supports an external managed include file.
func SupportsInclude(c Compositor) bool { return wayland.SupportsInclude(c) }

// ManagedFilePath returns the absolute path of the unic-managed compositor binds file.
func ManagedFilePath(configDir string, c Compositor) string {
	if strings.TrimSpace(configDir) == "" || !SupportsInclude(c) {
		return ""
	}
	var name string
	switch c {
	case CompositorNiri:
		name = "niri-binds.kdl"
	case CompositorHyprland:
		name = "hyprland-binds.conf"
	case CompositorSway:
		name = "sway-binds.conf"
	default:
		return ""
	}
	return filepath.Join(configDir, "unic", name)
}

// TargetConfigHint returns the conventional user config file path for the compositor.
func TargetConfigHint(c Compositor) string {
	switch c {
	case CompositorNiri:
		return "~/.config/niri/config.kdl"
	case CompositorHyprland:
		return "~/.config/hypr/hyprland.conf"
	case CompositorSway:
		return "~/.config/sway/config"
	default:
		return ""
	}
}

// IncludeDirective returns the single-line include statement to add once to the compositor config.
func IncludeDirective(c Compositor, managedPath string) string {
	if strings.TrimSpace(managedPath) == "" || !SupportsInclude(c) {
		return ""
	}
	switch c {
	case CompositorNiri:
		return "include " + kdlString(managedPath)
	case CompositorHyprland:
		return "source = " + managedPath
	case CompositorSway:
		return "include " + shellQuote(managedPath)
	default:
		return ""
	}
}

type actionEntry struct {
	id    string
	title string
	args  []string
}

type resolvedBind struct {
	action actionEntry
	chord  string
}

var globalActionSpecs = map[string]actionEntry{
	desktopkeys.TogglePanel:   {id: desktopkeys.TogglePanel, title: "Open UniClipboard Quick Panel", args: []string{"--quick-panel"}},
	desktopkeys.ShowMain:      {id: desktopkeys.ShowMain, title: "Open UniClipboard", args: nil},
	desktopkeys.ShowFavorites: {id: desktopkeys.ShowFavorites, title: "Open UniClipboard Favorites", args: []string{"--quick-panel-favorites"}},
	desktopkeys.ToggleStack:   {id: desktopkeys.ToggleStack, title: "Toggle UniClipboard Floating Stack", args: []string{"--stack"}},
}

func collectGlobalBinds(desktop config.Desktop) (binds []resolvedBind, skippedTwoStep, skippedUnsupported int) {
	panelPreset := desktop.QuickPanelShortcutForPlatform()
	for _, act := range desktopkeys.ActionsForPlatform() {
		if act.Scope != desktopkeys.Global {
			continue
		}
		entry, ok := globalActionSpecs[act.ID]
		if !ok {
			continue
		}
		values := desktopkeys.Bindings(desktop.Shortcuts, act)
		if _, custom := desktop.Shortcuts[act.ID]; !custom && act.ID == desktopkeys.TogglePanel && panelPreset != "" {
			values = []string{panelPreset}
		}
		for _, raw := range values {
			norm, err := desktopkeys.Normalize(raw)
			if err != nil {
				skippedUnsupported++
				continue
			}
			phys := desktopkeys.Physical(norm)
			if strings.Contains(phys, " ") {
				skippedTwoStep++
				continue
			}
			binds = append(binds, resolvedBind{action: entry, chord: phys})
		}
	}
	return binds, skippedTwoStep, skippedUnsupported
}

func renderNiriBinds(binds []resolvedBind, spec CommandSpec) (content string, count, skipped int) {
	var b strings.Builder
	b.WriteString("// Managed by UniClipboard — edits in Settings > Shortcuts update this file automatically.\n")
	b.WriteString("binds {\n")
	for _, item := range binds {
		combo, ok := formatNiriCombo(item.chord)
		if !ok {
			skipped++
			continue
		}
		count++
		argv := buildArgv(spec, item.action.args)
		b.WriteString("    ")
		b.WriteString(combo)
		b.WriteString(" hotkey-overlay-title=")
		b.WriteString(kdlString(item.action.title))
		b.WriteString(" { spawn")
		for _, arg := range argv {
			b.WriteByte(' ')
			b.WriteString(kdlString(arg))
		}
		b.WriteString("; }\n")
	}
	b.WriteString("}\n")
	return b.String(), count, skipped
}

func renderLineBinds(binds []resolvedBind, c Compositor, spec CommandSpec) (content string, count, skipped int) {
	var b strings.Builder
	switch c {
	case CompositorHyprland:
		b.WriteString("# Managed by UniClipboard — edits in Settings > Shortcuts update this file automatically.\n")
		for _, item := range binds {
			mods, key, ok := formatHyprlandCombo(item.chord)
			if !ok {
				skipped++
				continue
			}
			count++
			fmt.Fprintf(&b, "bind = %s, %s, exec, %s\n", mods, key, shellJoin(buildArgv(spec, item.action.args)))
		}
	case CompositorSway:
		b.WriteString("# Managed by UniClipboard — edits in Settings > Shortcuts update this file automatically.\n")
		for _, item := range binds {
			combo, ok := formatSwayCombo(item.chord)
			if !ok {
				skipped++
				continue
			}
			count++
			fmt.Fprintf(&b, "bindsym %s exec %s\n", combo, shellJoin(buildArgv(spec, item.action.args)))
		}
	default:
		b.WriteString("# UniClipboard global shortcut commands\n")
		for _, item := range binds {
			count++
			fmt.Fprintf(&b, "%s -> %s\n", strings.ToUpper(item.chord), shellJoin(buildArgv(spec, item.action.args)))
		}
	}
	return b.String(), count, skipped
}

// Render generates the compositor shortcut configuration and include directive for desktop settings.
func Render(desktop config.Desktop, c Compositor, spec CommandSpec, configDir string) RenderResult {
	if strings.TrimSpace(spec.Executable) == "" {
		spec.Executable = "unic-desktop"
	}
	managedPath := ManagedFilePath(configDir, c)
	binds, skippedTwoStep, skippedUnsupported := collectGlobalBinds(desktop)
	var content string
	var count, extraSkipped int
	if c == CompositorNiri {
		content, count, extraSkipped = renderNiriBinds(binds, spec)
	} else {
		content, count, extraSkipped = renderLineBinds(binds, c, spec)
	}
	return RenderResult{
		Compositor:         c,
		TargetConfigHint:   TargetConfigHint(c),
		ManagedPath:        managedPath,
		IncludeLine:        IncludeDirective(c, managedPath),
		Content:            content,
		BindingCount:       count,
		SkippedTwoStep:     skippedTwoStep,
		SkippedUnsupported: skippedUnsupported + extraSkipped,
	}
}

// SyncManagedFile writes content atomically to path when its contents changed.
func SyncManagedFile(path, content string) (changed bool, err error) {
	if strings.TrimSpace(path) == "" {
		return false, errors.New("managed shortcut file path is empty")
	}
	if existing, rerr := os.ReadFile(path); rerr == nil && string(existing) == content {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("create managed shortcut dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".unic-binds-*.tmp")
	if err != nil {
		return false, fmt.Errorf("create temp shortcut file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("write temp shortcut file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("chmod temp shortcut file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("close temp shortcut file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return false, fmt.Errorf("rename managed shortcut file: %w", err)
	}
	cleanup = false
	return true, nil
}

// SyncForDesktop renders and writes the managed include file for the detected compositor when supported.
func SyncForDesktop(desktop config.Desktop, c Compositor, spec CommandSpec, configDir string) (RenderResult, bool, error) {
	res := Render(desktop, c, spec, configDir)
	if !SupportsInclude(c) || res.ManagedPath == "" {
		return res, false, nil
	}
	changed, err := SyncManagedFile(res.ManagedPath, res.Content)
	return res, changed, err
}

func buildArgv(spec CommandSpec, args []string) []string {
	var argv []string
	if spec.UnicHome != "" {
		argv = append(argv, "env", "UNIC_HOME="+spec.UnicHome)
	}
	argv = append(argv, spec.Executable)
	argv = append(argv, args...)
	return argv
}

func kdlString(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + replacer.Replace(s) + `"`
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := range len(s) {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			ch == '/' || ch == '.' || ch == '-' || ch == '_' || ch == '=' || ch == ':' {
			continue
		}
		safe = false
		break
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = shellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

func splitChord(chord string) (mods []string, key string, ok bool) {
	parts := strings.Split(chord, "+")
	if len(parts) == 0 {
		return nil, "", false
	}
	key = parts[len(parts)-1]
	if key == "" {
		return nil, "", false
	}
	return parts[:len(parts)-1], key, true
}

func formatNiriCombo(chord string) (string, bool) {
	mods, key, ok := splitChord(chord)
	if !ok {
		return "", false
	}
	out := make([]string, 0, len(mods)+1)
	for _, m := range mods {
		switch m {
		case "ctrl":
			out = append(out, "Ctrl")
		case "alt":
			out = append(out, "Alt")
		case "shift":
			out = append(out, "Shift")
		case "super":
			out = append(out, "Super")
		default:
			return "", false
		}
	}
	k, ok := xkbKeyName(key, true)
	if !ok {
		return "", false
	}
	out = append(out, k)
	return strings.Join(out, "+"), true
}

func formatHyprlandCombo(chord string) (modsOut, keyOut string, ok bool) {
	mods, key, valid := splitChord(chord)
	if !valid {
		return "", "", false
	}
	mapped := make([]string, 0, len(mods))
	for _, m := range mods {
		switch m {
		case "ctrl":
			mapped = append(mapped, "CTRL")
		case "alt":
			mapped = append(mapped, "ALT")
		case "shift":
			mapped = append(mapped, "SHIFT")
		case "super":
			mapped = append(mapped, "SUPER")
		default:
			return "", "", false
		}
	}
	k, valid := xkbKeyName(key, true)
	if !valid {
		return "", "", false
	}
	return strings.Join(mapped, " "), k, true
}

func formatSwayCombo(chord string) (string, bool) {
	mods, key, ok := splitChord(chord)
	if !ok {
		return "", false
	}
	out := make([]string, 0, len(mods)+1)
	for _, m := range mods {
		switch m {
		case "ctrl":
			out = append(out, "Control")
		case "alt":
			out = append(out, "Mod1")
		case "shift":
			out = append(out, "Shift")
		case "super":
			out = append(out, "Mod4")
		default:
			return "", false
		}
	}
	k, ok := xkbKeyName(key, false)
	if !ok {
		return "", false
	}
	out = append(out, k)
	return strings.Join(out, "+"), true
}

func xkbKeyName(key string, upperLetter bool) (string, bool) {
	if len(key) == 1 {
		ch := key[0]
		if ch >= 'a' && ch <= 'z' {
			if upperLetter {
				return strings.ToUpper(key), true
			}
			return key, true
		}
		if ch >= '0' && ch <= '9' {
			return key, true
		}
	}
	if strings.HasPrefix(key, "f") && len(key) >= 2 && len(key) <= 3 {
		return strings.ToUpper(key), true
	}
	switch key {
	case "space":
		return "Space", true
	case "enter":
		return "Return", true
	case "escape":
		return "Escape", true
	case "tab":
		return "Tab", true
	case "backspace":
		return "BackSpace", true
	case "delete":
		return "Delete", true
	case "arrowup":
		return "Up", true
	case "arrowdown":
		return "Down", true
	case "arrowleft":
		return "Left", true
	case "arrowright":
		return "Right", true
	case "home":
		return "Home", true
	case "end":
		return "End", true
	case "pageup":
		return "Page_Up", true
	case "pagedown":
		return "Page_Down", true
	case "comma":
		return "comma", true
	case "period":
		return "period", true
	case "minus":
		return "minus", true
	case "equal":
		return "equal", true
	case "slash":
		return "slash", true
	case "backslash":
		return "backslash", true
	case "bracketleft":
		return "bracketleft", true
	case "bracketright":
		return "bracketright", true
	case "semicolon":
		return "semicolon", true
	case "quote":
		return "apostrophe", true
	case "backquote":
		return "grave", true
	default:
		return "", false
	}
}

// Exporter runs only on a settings visit, a config change or an explicit
// compositor selection. Never rewrite a file for a repeated projection.
func Exporter(defaultFormat Compositor, spec CommandSpec, dir string) wayland.Sync {
	var published string
	stackShortcuts := sync.OnceValue(func() bool {
		dir := hyprDir()
		return defaultFormat == CompositorHyprland && dir != "" && hyprEval(dir, "assert(hl.bind and hl.dsp.event)")
	})
	return func(desktop config.Desktop, format Compositor) wayland.Export {
		if format == "" {
			format = defaultFormat
		}
		res := Render(desktop, format, spec, dir)
		out := wayland.Export{RenderResult: res, StackShortcuts: stackShortcuts()}
		if !SupportsInclude(format) || res.ManagedPath == "" {
			return out
		}
		key := res.ManagedPath + "\x00" + res.Content
		if key != published {
			if _, err := SyncManagedFile(res.ManagedPath, res.Content); err != nil {
				out.Failed = true
				return out
			}
			published = key
		}
		out.Synced = true
		return out
	}
}
