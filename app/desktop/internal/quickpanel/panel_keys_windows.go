package quickpanel

import (
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getKeyboardLayout = user32.NewProc("GetKeyboardLayout")
	getToggleState    = user32.NewProc("GetKeyState")
	toUnicodeEx       = user32.NewProc("ToUnicodeEx")
)

var panelKeyNames = map[uint32]string{
	windows.VK_RETURN: "enter", windows.VK_ESCAPE: "escape", windows.VK_BACK: "backspace",
	windows.VK_UP: "up", windows.VK_DOWN: "down", windows.VK_LEFT: "left", windows.VK_RIGHT: "right",
}

// ListenKeys sends typing and navigation keys to onKey instead of the target.
// Key combinations with Ctrl, Alt or Win still reach the target.
func (*windowsPlatform) ListenKeys(target Target, onKey func(PanelKey)) (func(), error) {
	if hwnd, _, _ := getForeground.Call(); hwnd == 0 || hwnd != target.ID {
		return nil, ErrFocus
	}
	// The hook callback must return at once, so deliver keys from a goroutine.
	keys, done := make(chan PanelKey, 64), make(chan struct{})
	send := func(key PanelKey) {
		select {
		case keys <- key:
		default:
		}
	}
	var held [256]bool
	stopHook, err := registerKeyHook(nil, func(message uintptr, ev *keyboardHookEvent) bool {
		hwnd, _, _ := getForeground.Call()
		if hwnd != target.ID {
			send(PanelKey{Name: "dismiss"})
			return false
		}
		if ev.key >= uint32(len(held)) {
			return false
		}
		if message == keyUpMessage || message == sysKeyUpMessage {
			consumed := held[ev.key]
			held[ev.key] = false
			return consumed
		}
		if isAsyncKeyDown(windows.VK_CONTROL) || isAsyncKeyDown(windows.VK_MENU) ||
			isAsyncKeyDown(windows.VK_LWIN) || isAsyncKeyDown(windows.VK_RWIN) {
			return false
		}
		key := PanelKey{Name: panelKeyNames[ev.key], Shift: isAsyncKeyDown(windows.VK_SHIFT)}
		if key.Name == "" {
			if key.Text = typedText(hwnd, ev, key.Shift); key.Text == "" {
				return false
			}
		}
		held[ev.key] = true
		send(key)
		return true
	})
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case key := <-keys:
				onKey(key)
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		stopHook()
	}), nil
}

// typedText translates a key with the target's keyboard layout.
func typedText(hwnd uintptr, ev *keyboardHookEvent, shift bool) string {
	thread, _, _ := getWindowPID.Call(hwnd, 0)
	layout, _, _ := getKeyboardLayout.Call(thread)
	var state [256]byte
	if shift {
		state[windows.VK_SHIFT] = 0x80
	}
	caps, _, _ := getToggleState.Call(windows.VK_CAPITAL)
	state[windows.VK_CAPITAL] = byte(caps & 1)
	var text [8]uint16
	// Flag 4 keeps the target's dead-key state unchanged.
	n, _, _ := toUnicodeEx.Call(uintptr(ev.key), uintptr(ev.scanCode), uintptr(unsafe.Pointer(&state[0])),
		uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), 4, layout)
	if n == 0 || n > uintptr(len(text)) || text[0] < ' ' {
		return ""
	}
	return string(utf16.Decode(text[:n]))
}
