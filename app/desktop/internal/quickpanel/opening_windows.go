package quickpanel

import (
	"time"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

func openingForeground() uintptr { return uintptr(windows.GetForegroundWindow()) }

// Windows can dispatch the next physical key before WM_HOTKEY. Match only
// successfully registered shortcuts, leaving the actual shortcut to Windows.
func (o *OpeningKeys) Watch(routes []OpeningShortcut) (func(), error) {
	var match [256]bool
	for vk := range match {
		code := nativekey.WindowsName(uint32(vk))
		for _, r := range routes {
			if code != "" && (code == r.First.Key || code == r.Second.Key) {
				match[vk] = true
			}
		}
	}
	var leader nativekey.Stroke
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
			leader = nativekey.Stroke{}
			for _, r := range routes {
				completes := r.First == prev && key == r.Second && time.Now().Before(deadline)
				if r.Second.Key != "" && key == r.First && !completes {
					leader, deadline = key, time.Now().Add(time.Second)
					return false
				}
				if (r.Second.Key == "" && r.First == key) || completes {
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

func panelKeyEvent(vk uint32) nativekey.Stroke {
	k := nativekey.Stroke{Key: nativekey.WindowsName(vk)}
	if keyIsDown(windows.VK_SHIFT) {
		k.Shift = true
	}
	if keyIsDown(windows.VK_CONTROL) {
		k.Ctrl = true
	}
	if keyIsDown(windows.VK_MENU) {
		k.Alt = true
	}
	if keyIsDown(windows.VK_LWIN) || keyIsDown(windows.VK_RWIN) {
		k.Super = true
	}
	return k
}
