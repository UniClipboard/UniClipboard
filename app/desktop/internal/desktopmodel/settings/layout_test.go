package settings

import (
	"testing"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

func TestPanelLayoutEdit(t *testing.T) {
	d := preferences.Desktop{QuickPanelLayout: "vim"}
	edit := func(keys []string) map[string]preferences.PanelLayout {
		t.Helper()
		next, err := WithPanelShortcut(d, "normal", desktopkeys.PanelCopy, keys)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	d.QuickPanelLayouts = edit([]string{})
	cleared := d.QuickPanelLayouts["vim"].Modes["normal"]
	if cleared[desktopkeys.PanelCopy] == nil {
		t.Fatal("disabled binding was omitted")
	}
	reset := edit(nil)
	if len(reset["vim"].Modes) != 0 || cleared[desktopkeys.PanelCopy] == nil {
		t.Fatal("reset must preserve previous snapshot")
	}
	if _, err := WithPanelShortcut(d, "normal", desktopkeys.PanelCopy, []string{"g"}); err == nil {
		t.Fatal("accepted a prefix conflict")
	}
}
