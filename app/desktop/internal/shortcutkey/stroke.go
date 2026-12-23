// Package shortcutkey maps desktop shortcut strokes to mygo keyboard events.
package shortcutkey

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

// DisplayLabel uses the macOS name for Alt without changing the stored stroke.
func DisplayLabel(stroke string) string {
	if runtime.GOOS == "darwin" {
		offset := 0
		for part := range strings.SplitSeq(stroke, "+") {
			if strings.EqualFold(part, "alt") {
				return stroke[:offset] + "Option" + stroke[offset+len(part):]
			}
			offset += len(part) + 1
		}
	}
	return stroke
}

var shortcutKeys = map[string]ui.Key{
	"enter": ui.KeyEnter, "escape": ui.KeyEscape, "backspace": ui.KeyBackspace, "tab": ui.KeyTab,
	"space": ui.KeySpace, "delete": ui.KeyDelete, "insert": ui.KeyInsert, "home": ui.KeyHome, "end": ui.KeyEnd,
	"pageup": ui.KeyPageUp, "pagedown": ui.KeyPageDown, "arrowleft": ui.KeyLeft, "arrowright": ui.KeyRight,
	"arrowup": ui.KeyUp, "arrowdown": ui.KeyDown, "minus": ui.KeyMinus, "equal": ui.KeyEqual, "comma": ui.KeyComma,
	"period": ui.KeyPeriod, "slash": ui.KeySlash, "semicolon": ui.KeySemicolon, "quote": ui.KeyQuote,
	"bracketleft": ui.KeyBracketLeft, "bracketright": ui.KeyBracketRight, "backslash": ui.KeyBackslash, "backquote": ui.KeyBackquote,
	"f1": ui.KeyF1, "f2": ui.KeyF2, "f3": ui.KeyF3, "f4": ui.KeyF4, "f5": ui.KeyF5, "f6": ui.KeyF6,
	"f7": ui.KeyF7, "f8": ui.KeyF8, "f9": ui.KeyF9, "f10": ui.KeyF10, "f11": ui.KeyF11, "f12": ui.KeyF12,
}

func init() {
	for i, key := range "abcdefghijklmnopqrstuvwxyz" {
		shortcutKeys[string(key)] = ui.KeyA + ui.Key(i)
	}
	for i, key := range "0123456789" {
		shortcutKeys[string(key)] = ui.Key0 + ui.Key(i)
	}
}

var shortcutMods = map[string]ui.Modifiers{"ctrl": ui.Ctrl, "alt": ui.Alt, "shift": ui.Shift, "super": ui.Super, "mod": ui.Cmd}

func Parse(value string) ui.KeyEvent {
	parts := strings.Split(value, "+")
	last := len(parts) - 1
	stroke := ui.KeyEvent{Key: shortcutKeys[parts[last]]}
	for _, name := range parts[:last] {
		stroke.Mods |= shortcutMods[name]
	}
	return stroke
}

func Record(key ui.InputEvent) string {
	for name, code := range shortcutKeys {
		if key.Key != code {
			continue
		}
		var parts []string
		for _, mod := range []string{"ctrl", "alt", "shift", "super"} {
			if key.Mods&shortcutMods[mod] != 0 {
				parts = append(parts, mod)
			}
		}
		return strings.Join(append(parts, name), "+")
	}
	return ""
}
