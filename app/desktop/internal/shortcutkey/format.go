package shortcutkey

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

var shortcutModReplacer = newShortcutModReplacer()

func newShortcutModReplacer() *strings.Replacer {
	super := "Super+"
	if ui.Cmd == ui.Super {
		super = "⌘"
	} else if runtime.GOOS == "windows" {
		super = "Win+"
	}
	return strings.NewReplacer("ctrl+", "Ctrl+", "alt+", "Alt+", "shift+", "Shift+", "super+", super)
}

func FormatBindings(values []string) string {
	labels := make([]string, 0, len(values))
	for _, value := range values {
		normalized, err := desktopkeys.Normalize(value)
		if err != nil {
			labels = append(labels, value)
			continue
		}
		strokes := strings.Fields(desktopkeys.Physical(normalized))
		for i, stroke := range strokes {
			stroke = shortcutModReplacer.Replace(desktopkeys.Accelerator(stroke))
			if last := stroke[len(stroke)-1:]; last >= "a" && last <= "z" && (len(stroke) == 1 || strings.HasSuffix(stroke[:len(stroke)-1], "+") || strings.HasSuffix(stroke[:len(stroke)-1], "⌘")) {
				stroke = stroke[:len(stroke)-1] + strings.ToUpper(last)
			}
			strokes[i] = stroke
		}
		labels = append(labels, strings.Join(strokes, " "))
	}
	return strings.Join(labels, " / ")
}
