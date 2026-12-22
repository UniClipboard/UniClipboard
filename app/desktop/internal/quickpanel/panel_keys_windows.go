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
	var mu sync.Mutex
	var pending []PanelKey
	ready, done := make(chan struct{}, 1), make(chan struct{})
	var held panelKeyboard
	stopHook, err := registerKeyHook(nil, func(message uintptr, ev *keyboardHookEvent) bool {
		hwnd, _, _ := getForeground.Call()
		key, consume := PanelKey{Name: "dismiss"}, false
		if hwnd == target.ID {
			key, consume = held.translate(hwnd, message, ev)
			if key == (PanelKey{}) {
				return consume
			}
		}
		mu.Lock()
		// A permanently stalled UI must not retain an unlimited input history.
		// Abort an overloaded session instead of executing a partial command.
		if len(pending) >= 4096 {
			pending = []PanelKey{{Name: "dismiss"}}
		} else {
			pending = append(pending, key)
		}
		mu.Unlock()
		// Coalesce notifications only. The consumer owns each detached batch.
		select {
		case ready <- struct{}{}:
		default:
		}
		return consume
	})
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ready:
				mu.Lock()
				batch := pending
				pending = nil
				mu.Unlock()
				for _, key := range batch {
					select {
					case <-done:
						return
					default:
					}
					onKey(key)
				}
			}
		}
	}()
	return sync.OnceFunc(func() { close(done); stopHook() }), nil
}

func (held *panelKeyboard) translate(hwnd uintptr, message uintptr, ev *keyboardHookEvent) (PanelKey, bool) {
	if ev.key >= uint32(len(held)) {
		return PanelKey{}, false
	}
	if message == keyUpMessage || message == sysKeyUpMessage {
		consumed := held[ev.key]
		held[ev.key] = false
		return PanelKey{}, consumed
	}
	if isAsyncKeyDown(windows.VK_CONTROL) || isAsyncKeyDown(windows.VK_MENU) ||
		isAsyncKeyDown(windows.VK_LWIN) || isAsyncKeyDown(windows.VK_RWIN) {
		return PanelKey{}, false
	}
	key := PanelKey{Name: panelKeyNames[ev.key], Shift: isAsyncKeyDown(windows.VK_SHIFT)}
	if key.Name == "" {
		if key.Text = typedText(hwnd, ev, key.Shift); key.Text == "" {
			return PanelKey{}, false
		}
	}
	held[ev.key] = true
	return key, true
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
