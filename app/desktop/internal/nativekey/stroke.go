// Package nativekey maps normalized Desktop strokes to OS key positions.
// It is shared by native registration, hold sampling and opening-key capture.
package nativekey

import (
	"errors"
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type Stroke struct {
	Key                     string
	Ctrl, Alt, Shift, Super bool
}

func Parse(value string) (Stroke, error) {
	// The Cue and Stack settings also accept the accelerator arrow names.
	value = strings.ToLower(strings.TrimSpace(value))
	at := strings.LastIndexByte(value, '+') + 1
	switch value[at:] {
	case "left", "right", "up", "down":
		value = value[:at] + "arrow" + value[at:]
	}
	norm, err := desktopkeys.Normalize(value)
	if err != nil || strings.Contains(norm, " ") {
		return Stroke{}, errors.New("invalid global shortcut")
	}
	return Physical(desktopkeys.Physical(norm)), nil
}

// Physical accepts a single normalized stroke whose mod has been resolved.
func Physical(value string) Stroke {
	var s Stroke
	for part := range strings.SplitSeq(value, "+") {
		switch part {
		case "ctrl":
			s.Ctrl = true
		case "shift":
			s.Shift = true
		case "alt":
			s.Alt = true
		case "super":
			s.Super = true
		default:
			s.Key = part
		}
	}
	return s
}

// DisplayLabel uses macOS modifier symbols without changing the stored stroke.
func DisplayLabel(stroke string) string {
	if runtime.GOOS != "darwin" {
		return stroke
	}
	offset := 0
	for part := range strings.SplitSeq(stroke, "+") {
		var symbol string
		switch {
		case strings.EqualFold(part, "ctrl"):
			symbol = "⌃"
		case strings.EqualFold(part, "alt"):
			symbol = "⌥"
		default:
			offset += len(part) + 1
			continue
		}
		stroke = stroke[:offset] + symbol + stroke[offset+len(part):]
		offset += len(symbol) + 1
	}
	return stroke
}
