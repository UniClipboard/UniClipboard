package config

import "testing"

func TestSetDottedShortcut(t *testing.T) {
	c := Default()
	for _, key := range []string{"desktop.shortcuts.stack.paste", `desktop.shortcuts."stack.paste"`} {
		raw, err := Set(c, key, `["ctrl+alt+shift+v"]`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		keys := got.Desktop.Shortcuts["stack.paste"]
		if len(keys) != 1 || keys[0] != "ctrl+alt+shift+v" {
			t.Fatalf("missing binding for %s", key)
		}
	}
}
