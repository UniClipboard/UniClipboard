package keycap

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

var shortcutModReplacer = newShortcutModReplacer()

func newShortcutModReplacer() *strings.Replacer {
	super := "Super+"
	if ui.Cmd == ui.Super {
		super = "⌘"
	} else if runtime.GOOS == "windows" {
		super = "Win+"
	}
	return strings.NewReplacer("ctrl+", nativekey.DisplayLabel("Ctrl+"), "alt+", nativekey.DisplayLabel("Alt+"), "shift+", "Shift+", "super+", super)
}

func Bindings(values []string) string {
	labels := make([]string, 0, len(values))
	for _, value := range values {
		normalized, err := desktopkeys.Normalize(value)
		if err != nil {
			labels = append(labels, value)
			continue
		}
		strokes := strings.Fields(desktopkeys.Physical(normalized))
		for i, stroke := range strokes {
			strokes[i] = acceleratorLabel(desktopkeys.Accelerator(stroke))
		}
		labels = append(labels, strings.Join(strokes, " "))
	}
	return strings.Join(labels, " / ")
}

func PanelBindings(desktop *preferences.Desktop) []string {
	if keys, ok := desktop.Shortcuts[desktopkeys.TogglePanel]; ok {
		return keys
	}
	if preset := desktop.QuickPanelShortcutForPlatform(); preset != "" {
		return []string{preset}
	}
	return nil
}

// Preserve all fractional digits of holds loaded from the configuration file.
func Seconds(duration time.Duration) string {
	seconds := fmt.Sprintf("%d.%09d", duration/time.Second, duration%time.Second)
	return strings.TrimSuffix(strings.TrimRight(seconds, "0"), ".")
}

func HoldKey(key string) string {
	switch key {
	case "super":
		switch runtime.GOOS {
		case "darwin":
			return "Cmd"
		case "windows":
			return "Win"
		}
	case "ctrl":
		return nativekey.DisplayLabel("Ctrl")
	case "alt":
		return nativekey.DisplayLabel("Alt")
	case "pageup":
		return "Page Up"
	case "pagedown":
		return "Page Down"
	}
	name := desktopkeys.Accelerator(key)
	return strings.ToUpper(name[:1]) + name[1:]
}

// Compact is for hints embedded in a sentence or another control.
func Compact(label string) string {
	if !Mac {
		return label
	}
	var out strings.Builder
	for key, isKey := range parts(label) {
		if !isKey {
			out.WriteString(" " + key + " ")
		} else {
			out.WriteString(key)
		}
	}
	return out.String()
}

// PanelHint displays the first configured alternative. Explicitly disabled
// bindings stay empty. A hold must retain its duration.
func PanelHint(desktop *preferences.Desktop, tr func(string) string) string {
	keys := PanelBindings(desktop)
	if len(keys) == 0 {
		return ""
	}
	if h, _ := desktopkeys.ParseHold(keys[0]); h.Key != "" {
		return fmt.Sprintf(tr("长按 %s %s 秒"), Compact(HoldKey(h.Key)), Seconds(h.Duration))
	}
	return Compact(Bindings(keys[:1]))
}

// Accelerator formats a physical key already resolved by the session registrar.
func Accelerator(stroke string) string {
	if stroke == "" {
		return ""
	}
	return Compact(acceleratorLabel(stroke))
}
func acceleratorLabel(stroke string) string {
	at := strings.LastIndexByte(stroke, '+') + 1
	key := stroke[at:]
	switch key {
	case "pageup":
		key = "Page Up"
	case "pagedown":
		key = "Page Down"
	case "left":
		key = "←"
	case "right":
		key = "→"
	case "up":
		key = "↑"
	case "down":
		key = "↓"
	default:
		key = strings.ToUpper(key[:1]) + key[1:]
	}
	return shortcutModReplacer.Replace(stroke[:at]) + key

}

// First shows the primary shortcut without inventing a fallback for disabled actions.
func First(overrides map[string][]string, id string) string {
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.ID == id {
			keys := desktopkeys.Bindings(overrides, action)
			if len(keys) > 0 {
				return Compact(Bindings(keys[:1]))
			}
			break
		}
	}
	return ""
}

func Label(binding string, tr func(string) string) string {
	if hold, _ := desktopkeys.ParseHold(binding); hold.Key != "" {
		return fmt.Sprintf(tr("长按 %s %s 秒"), HoldKey(hold.Key), Seconds(hold.Duration))
	}
	return Bindings([]string{binding})
}

func PlatformLabel(mac, other string) string {
	if runtime.GOOS == "darwin" {
		return mac
	}
	return other
}
