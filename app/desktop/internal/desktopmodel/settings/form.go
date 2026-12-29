package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

// WithShortcut preserves the distinction between defaults (nil) and a
// disabled action (a non-nil empty list) when checking a proposed binding.
func WithShortcut(desktop preferences.Desktop, id string, keys []string) (map[string][]string, error) {
	next := make(map[string][]string, len(desktop.Shortcuts)+1)
	maps.Copy(next, desktop.Shortcuts)
	if keys == nil {
		delete(next, id)
	} else {
		next[id] = keys
	}
	// A replacement must also respect defaults visible before this edit.
	effective := desktopkeys.ResolvePanelDefaults(desktop.Shortcuts)
	check := maps.Clone(next)
	for key, value := range effective {
		if _, set := desktop.Shortcuts[key]; !set && key != id {
			check[key] = value
		}
	}
	if err := desktopkeys.Validate(check, desktop.QuickPanelShortcutForPlatform()); err != nil {
		return nil, err
	}
	desktop.Shortcuts = next
	if err := desktopkeys.ValidateLayouts(desktop); err != nil {
		return nil, err
	}
	// The global dispatcher consumes the first matching stroke. The shared
	// validator checks different actions, but a preset and a sequence on
	// the same action must not shadow one another either.
	if id == desktopkeys.TogglePanel || id == desktopkeys.ShowFavorites || id == desktopkeys.TogglePanelKeepFocus {
		sequences := make(map[string]bool, len(keys))
		for _, key := range keys {
			stroke, err := desktopkeys.Normalize(key)
			if err != nil {
				continue // Holds have already been validated above.
			}
			first, _, sequence := strings.Cut(desktopkeys.Physical(stroke), " ")
			if prev, ok := sequences[first]; ok && prev != sequence {
				return nil, errors.New("shortcut also starts a sequence")
			}
			sequences[first] = sequence
		}
	}
	return next, nil
}

// TagKey keeps user tag names out of the presentation preferences.
func TagKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func PluginsNeedRestart(keys []string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return k == "plugins" || strings.HasPrefix(k, "plugins.") })
}

const ExternalAPIDefaultPort = "17420"

func SplitExternalListen(listen string) (host, port string) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return "127.0.0.1", ExternalAPIDefaultPort
	}
	if h == "" {
		h = "127.0.0.1"
	}
	if p == "" {
		p = ExternalAPIDefaultPort
	}
	return h, p
}

// ExternalPort returns zero for invalid input and flags privileged ports.
func ExternalPort(raw string) (port uint16, privileged bool) {
	trimmed := strings.TrimSpace(raw)
	n, err := strconv.ParseUint(trimmed, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != trimmed {
		return 0, false
	}
	return uint16(n), n < 1024
}

// WithPanelShortcut replaces only the selected branch of the settings snapshot.
func WithPanelShortcut(d preferences.Desktop, mode, id string, keys []string) (map[string]preferences.PanelLayout, error) {
	name := desktopkeys.LayoutID(d)
	layouts := make(map[string]preferences.PanelLayout, len(d.QuickPanelLayouts)+1)
	maps.Copy(layouts, d.QuickPanelLayouts)
	l := layouts[name]
	modes := make(map[string]map[string][]string, len(l.Modes)+1)
	maps.Copy(modes, l.Modes)
	bindings := make(map[string][]string, len(modes[mode])+1)
	maps.Copy(bindings, modes[mode])
	if keys == nil {
		delete(bindings, id)
	} else {
		bindings[id] = slices.Clone(keys)
	}
	if len(bindings) == 0 {
		delete(modes, mode)
	} else {
		modes[mode] = bindings
	}
	l.Modes = modes
	layouts[name] = l
	d.QuickPanelLayouts = layouts
	return layouts, desktopkeys.ValidateLayouts(d)
}
