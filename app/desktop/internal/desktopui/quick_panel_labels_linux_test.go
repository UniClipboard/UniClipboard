package desktopui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func TestQuickPanelSwappedModifierLabels(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		swapped                                 bool
		second, actions, custom, hold, modifier string
	}{
		{"default", false, "Ctrl+2", "Ctrl+K", "Super+3", "Ctrl", "Ctrl+"},
		{"swapped", true, "⌘2", "⌘K", "⌃3", "⌘", "⌘"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFixtureQuick(t, "dark", "history")
			cfg := &p.live.d.live.config.Config.Desktop
			cfg.QuickPanelSwappedCtrlSuperLabels = tc.swapped
			cfg.Shortcuts = map[string][]string{
				desktopkeys.PanelResult(2, false): {"super+3"},
				desktopkeys.PanelResult(3, false): {},
				desktopkeys.TogglePanel:           {"hold:ctrl:1s"},
			}
			tt := ui.NewTesterWith(p.panel, 380, 366, ui.TesterOptions{Dark: true})
			defer tt.Close()
			tt.Frame()
			for _, label := range []string{tc.second, tc.actions, tc.custom} {
				if !tt.HasText(label) {
					t.Errorf("missing shortcut %q", label)
				}
			}
			if got := p.hint(desktopkeys.PanelResult(3, false)); got != "" {
				t.Errorf("disabled result shortcut shows %q", got)
			}
			if got := p.hint(desktopkeys.TogglePanel); !strings.Contains(got, tc.hold) {
				t.Errorf("hold hint %q missing %q", got, tc.hold)
			}
			if got := p.commandLabel(); got != tc.modifier {
				t.Errorf("multi-select modifier = %q, want %q", got, tc.modifier)
			}
			for stroke, want := range map[shortcutStroke]string{
				{ui.Ctrl, ui.Key2}:  desktopkeys.PanelResult(1, false),
				{ui.Super, ui.Key3}: desktopkeys.PanelResult(2, false),
			} {
				cmd, ok := p.keySequence.match(stroke, p.bindings)
				if !ok || cmd.action != want {
					t.Errorf("stroke %v matched %q, want %q", stroke, cmd.action, want)
				}
			}
			tt.Key(ui.Ctrl, ui.KeyK)
			if p.menu != "main" {
				t.Error("logical Ctrl+K did not open Actions")
			}
		})
	}
}
