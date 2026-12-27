package nativekey

import (
	"iter"
	"strings"
	"unicode/utf8"
)

const (
	CapWidth  = 22
	CapHeight = 20
	CapGap    = 3
	CapRadius = 5
	CapFont   = 12
)

// Keycaps yields the key labels of one macOS stroke, keeping named keys intact.
func Keycaps(stroke string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for stroke != "" {
			name, rest, _ := strings.Cut(stroke, "+")
			stroke = rest
			for name != "" {
				r, n := utf8.DecodeRuneInString(name)
				if !strings.ContainsRune("⌃⌥⇧⌘", r) {
					break
				}
				if !yield(name[:n]) {
					return
				}
				name = name[n:]
			}
			switch name {
			case "Command", "Cmd":
				name = "⌘"
			case "Ctrl", "Control":
				name = "⌃"
			case "Option", "Alt":
				name = "⌥"
			case "Shift":
				name = "⇧"
			case "Enter", "↩":
				name = "⏎"
			case "Escape":
				name = "Esc"
			case "Backspace":
				name = "⌫"
			case "Tab":
				name = "⇥"
			}
			if name != "" && !yield(name) {
				return
			}
		}
	}
}
