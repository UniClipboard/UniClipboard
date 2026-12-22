package quickpanel

import (
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
)

func openingForeground() uintptr { return uintptr(windows.GetForegroundWindow()) }

// Windows can dispatch the next physical key before WM_HOTKEY. Match only
// successfully registered shortcuts, leaving the actual shortcut to Windows.
func (o *OpeningKeys) Watch(routes []OpeningShortcut) (func(), error) {
	var match [256]bool
	for vk := range match {
		code := panelKeyCode(uint32(vk))
		for _, r := range routes {
			if code != ui.KeyUnknown && (code == r.First.Key || code == r.Second.Key) {
				match[vk] = true
			}
		}
	}
	var leader ui.KeyEvent
	var deadline time.Time

	stop, err := registerKeyHook(nil, func(msg uintptr, ev *keyboardHookEvent) bool {
		if ev.key >= 256 {
			return false
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		if match[ev.key] && (msg == keyDownMessage || msg == sysKeyDownMessage) && !keyIsDown(uintptr(ev.key)) {
			key := panelKeyEvent(ev.key)
			prev := leader
			leader = ui.KeyEvent{}
			for _, r := range routes {
				if r.Second.Key != ui.KeyUnknown && key == r.First && !(r.First == prev && key == r.Second && time.Now().Before(deadline)) {
					leader, deadline = key, time.Now().Add(time.Second)
					return false
				}
				if (r.Second.Key == ui.KeyUnknown && r.First == key) || (r.First == prev && key == r.Second && time.Now().Before(deadline)) {
					if o.target == 0 || time.Now().After(o.until) {
						o.reset()

						o.target = openingForeground()
						o.expireAfter(350 * time.Millisecond)
					}
					return false
				}
			}
		}
		if o.target == 0 || time.Now().After(o.until) {
			return false
		}
		hwnd, _, _ := getForeground.Call()
		if hwnd != o.target {
			o.reset()
			return false
		}
		key, consume := o.held.translate(hwnd, msg, ev)
		if key != (PanelKey{}) {
			o.keys = append(o.keys, key)
		}
		return consume
	})
	if err != nil {
		return nil, err
	}
	return func() {
		stop()
		o.mu.Lock()
		o.reset()
		o.mu.Unlock()
	}, nil
}

var panelKeys = [256]ui.Key{
	windows.VK_BACK: ui.KeyBackspace, windows.VK_TAB: ui.KeyTab, windows.VK_RETURN: ui.KeyEnter,
	windows.VK_ESCAPE: ui.KeyEscape, windows.VK_SPACE: ui.KeySpace, windows.VK_PRIOR: ui.KeyPageUp,
	windows.VK_NEXT: ui.KeyPageDown, windows.VK_END: ui.KeyEnd, windows.VK_HOME: ui.KeyHome,
	windows.VK_LEFT: ui.KeyLeft, windows.VK_UP: ui.KeyUp, windows.VK_RIGHT: ui.KeyRight, windows.VK_DOWN: ui.KeyDown,
	windows.VK_INSERT: ui.KeyInsert, windows.VK_DELETE: ui.KeyDelete,
	windows.VK_OEM_1: ui.KeySemicolon, windows.VK_OEM_PLUS: ui.KeyEqual, windows.VK_OEM_COMMA: ui.KeyComma,
	windows.VK_OEM_MINUS: ui.KeyMinus, windows.VK_OEM_PERIOD: ui.KeyPeriod, windows.VK_OEM_2: ui.KeySlash,
	windows.VK_OEM_3: ui.KeyBackquote, windows.VK_OEM_4: ui.KeyBracketLeft, windows.VK_OEM_5: ui.KeyBackslash,
	windows.VK_OEM_6: ui.KeyBracketRight, windows.VK_OEM_7: ui.KeyQuote,
	windows.VK_OEM_102: ui.KeyBackslash, windows.VK_SEPARATOR: ui.KeyComma,
	windows.VK_DIVIDE: ui.KeySlash, windows.VK_SUBTRACT: ui.KeyMinus, windows.VK_DECIMAL: ui.KeyPeriod,
	windows.VK_ADD: ui.KeyEqual, windows.VK_MULTIPLY: ui.Key8,
}

func panelKeyCode(vk uint32) ui.Key {
	k := panelKeys[vk]
	switch {
	case vk >= 'A' && vk <= 'Z':
		k = ui.KeyA + ui.Key(vk-'A')
	case vk >= '0' && vk <= '9':
		k = ui.Key0 + ui.Key(vk-'0')
	case vk >= windows.VK_NUMPAD0 && vk <= windows.VK_NUMPAD9:
		k = ui.Key0 + ui.Key(vk-windows.VK_NUMPAD0)
	case vk >= windows.VK_F1 && vk <= windows.VK_F12:
		k = ui.KeyF1 + ui.Key(vk-windows.VK_F1)
	}
	return k
}

func panelKeyEvent(vk uint32) ui.KeyEvent {
	k := ui.KeyEvent{Key: panelKeyCode(vk)}
	if keyIsDown(windows.VK_SHIFT) {
		k.Mods |= ui.Shift
	}
	if keyIsDown(windows.VK_CONTROL) {
		k.Mods |= ui.Ctrl
	}
	if keyIsDown(windows.VK_MENU) {
		k.Mods |= ui.Alt
	}
	if keyIsDown(windows.VK_LWIN) || keyIsDown(windows.VK_RWIN) {
		k.Mods |= ui.Super
	}
	return k
}
