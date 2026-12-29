package desktopkeys

import (
	"slices"
	"testing"

	"github.com/uniclipboard/unic/internal/preferences"
)

func TestLayoutIsolation(t *testing.T) {
	d := preferences.Desktop{
		QuickPanelLayout: "personal",
		Shortcuts:        map[string][]string{PanelCopy: {"f7"}},
		QuickPanelLayouts: map[string]preferences.PanelLayout{
			Vim:        {Modes: map[string]map[string][]string{Normal: {PanelCopy: {"b"}}}},
			"personal": {Extends: Vim, Modes: map[string]map[string][]string{Insert: {PanelNext: {"ctrl+j"}}}},
			"plain":    {Extends: Default},
		},
	}
	if err := ValidateLayouts(d); err != nil {
		t.Fatal(err)
	}
	check := func(name, mode, action string, want []string) {
		t.Helper()
		d.QuickPanelLayout = name
		for _, a := range LayoutActions(d, mode) {
			if a.ID == action {
				if !slices.Equal(a.Defaults, want) {
					t.Fatalf("%s.%s %s = %v, want %v", name, mode, action, a.Defaults, want)
				}
				return
			}
		}
		t.Fatalf("missing %s", action)
	}
	check("personal", Normal, PanelCopy, []string{"y"})
	check("personal", Insert, PanelNext, []string{"ctrl+j"})
	check(Vim, Normal, PanelCopy, []string{"b"})
	check("plain", Default, PanelCopy, []string{"mod+c"})
	d.Shortcuts[ShowMain] = []string{"ctrl+j"}
	if ValidateLayouts(d) == nil {
		t.Fatal("accepted a global shortcut in an inactive mode")
	}
}

func TestDefaultLayoutCost(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		if err := ValidateLayouts(preferences.Desktop{}); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("default layout validation allocated %v", n)
	}
}
