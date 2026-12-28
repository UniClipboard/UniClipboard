package settings

import (
	"testing"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

func TestPanelShortcutPrefixes(t *testing.T) {
	const sequence = "alt+control+v ctrl+alt+h"
	for _, keys := range [][]string{{"Ctrl+Alt+V", sequence}, {sequence, "Ctrl+Alt+V"}} {
		if _, err := WithShortcut(preferences.Desktop{}, desktopkeys.TogglePanel, keys); err == nil {
			t.Fatalf("accepted a single shortcut shadowing a sequence: %v", keys)
		}
	}
	if _, err := WithShortcut(preferences.Desktop{}, desktopkeys.TogglePanel, []string{sequence, "ctrl+alt+v ctrl+alt+k", "hold:ctrl:500ms"}); err != nil {
		t.Fatalf("sequences can share a leader: %v", err)
	}
}
