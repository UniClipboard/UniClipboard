package nativekey

import (
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func XKeysyms(key string) []xproto.Keysym {
	name := desktopkeys.Accelerator(key)
	var symbols []xproto.Keysym
	if len(name) == 1 {
		symbols = []xproto.Keysym{xproto.Keysym(name[0])}
	} else {
		symbols = map[string][]xproto.Keysym{
			"alt": {0xffe9, 0xffea}, "ctrl": {0xffe3, 0xffe4}, "shift": {0xffe1, 0xffe2}, "super": {0xffeb, 0xffec},
			"enter": {0xff0d}, "escape": {0xff1b}, "backspace": {0xff08}, "tab": {0xff09}, "space": {0x20},
			"delete": {0xffff}, "insert": {0xff63}, "home": {0xff50}, "end": {0xff57}, "pageup": {0xff55}, "pagedown": {0xff56},
			"left": {0xff51}, "up": {0xff52}, "right": {0xff53}, "down": {0xff54},
			"f1": {0xffbe}, "f2": {0xffbf}, "f3": {0xffc0}, "f4": {0xffc1}, "f5": {0xffc2}, "f6": {0xffc3},
			"f7": {0xffc4}, "f8": {0xffc5}, "f9": {0xffc6}, "f10": {0xffc7}, "f11": {0xffc8}, "f12": {0xffc9},
		}[name]
	}
	return symbols
}
