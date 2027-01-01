package config

import (
	"testing"

	"github.com/uniclipboard/unic/internal/preferences"
)

func TestDesktopDrop(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want preferences.DesktopDrop
	}{
		{"", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500}},
		{"shake_strength='light'", preferences.DesktopDrop{Enabled: true, Key: "alt", HoldMS: 500, ShakeStrength: "light"}},
		{"enabled=false", preferences.DesktopDrop{ShakeStrength: "medium", Key: "alt", HoldMS: 500}},
		{"key='shift'\nhold_ms=750", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "shift", HoldMS: 750}},
	} {
		c, err := Parse([]byte("[desktop.drop]\n" + tc.raw))
		if err != nil || c.Desktop.Drop != tc.want {
			t.Fatalf("%q: got %+v, %v", tc.raw, c.Desktop.Drop, err)
		}
	}
	for _, bad := range []string{"key='a'", "key=''", "hold_ms=0", "hold_ms=505", "shake_strength='invalid'", "shake_strength=''"} {
		if _, err := Parse([]byte("[desktop.drop]\n" + bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, os := range []string{"linux", "darwin", "windows"} {
		if !preferences.DropSupported(os, false) {
			t.Errorf("missing %s", os)
		}
	}
	if preferences.DropSupported("linux", true) || preferences.DropSupported("other", false) {
		t.Error("unsupported session")
	}
}
