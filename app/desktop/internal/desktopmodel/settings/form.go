package settings

import (
	"crypto/sha256"
	"encoding/hex"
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
