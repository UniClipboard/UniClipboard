package config

import (
	"bytes"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestPanelLayouts(t *testing.T) {
	const raw = `[desktop]
quick_panel_layout="custom"
[desktop.shortcuts]
"quickPanel.copy"=["f9"]
[desktop.quick_panel_layouts.custom]
extends="vim"
[desktop.quick_panel_layouts.custom.modes.normal]
"quickPanel.copy"=["y y"]
"quickPanel.delete"=[]
[desktop.quick_panel_layouts.custom.modes.insert]
"quickPanel.next"=["ctrl+j"]
`
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := toml.NewEncoder(&out).Encode(c); err != nil {
		t.Fatal(err)
	}
	c, err = Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	b := c.Desktop.QuickPanelLayouts["custom"].Modes["normal"]
	if b["quickPanel.delete"] == nil || len(b["quickPanel.delete"]) != 0 || b["quickPanel.copy"][0] != "y y" || c.Desktop.Shortcuts["quickPanel.copy"][0] != "f9" {
		t.Fatal("lost override")
	}
	for from, to := range map[string]string{`["y y"]`: `["y","y y"]`, "y y": "j", "vim": "custom", "modes.normal": "modes.unknown", "quickPanel.delete": "quickPanel.unknown", "ctrl+j": "ctrl+p", "y y\"": "g\"", "layout=\"custom": "layout=\"bad"} {
		if _, err := Parse([]byte(strings.Replace(raw, from, to, 1))); err == nil {
			t.Errorf("accepted %s", to)
		}
	}
}
