package quickpanel

import (
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"

	"golang.org/x/sys/windows"
)

// Install and remove on the existing Helper event thread. Windows dispatches
// the notification on that same thread. Never consume a key or retain events.
var dropKeyCallback = sync.OnceValue(func() uintptr { return windows.NewCallback(dropModifierEvent) })
var dropModifier struct {
	keys    []uintptr
	held    modifierMask
	changed func(bool)
}

type modifierMask uint8

func (m *modifierMask) update(index int, down bool) bool {
	bit := modifierMask(1) << index
	if down {
		*m |= bit
	} else {
		*m &^= bit
	}
	return *m != 0
}

func dropModifierEvent(code int32, message uintptr, event *keyboardHookEvent) uintptr {
	if code == 0 && dropModifier.changed != nil && event.flags&injectedHookKey == 0 {
		if i := slices.Index(dropModifier.keys, uintptr(event.key)); i >= 0 {
			dropModifier.changed(dropModifier.held.update(i, message == keyDownMessage || message == sysKeyDownMessage))
		}
	}
	result, _, _ := callNextHook.Call(0, uintptr(code), message, uintptr(unsafe.Pointer(event)))
	return result
}

var dropMetrics = user32.NewProc("GetSystemMetrics")

func (*windowsPlatform) DropButtonDown() bool {
	const smSwapButton = 23
	swapped, _, _ := dropMetrics.Call(smSwapButton)
	if swapped != 0 {
		return isAsyncKeyDown(windows.VK_RBUTTON)
	}
	return isAsyncKeyDown(windows.VK_LBUTTON)
}

func (*windowsPlatform) WatchDropKey(key string, changed func(bool)) func() {
	keys := windowsModifierKeys(key)
	if len(keys) == 0 || dropModifier.changed != nil || callNextHook.Find() != nil {
		return nil
	}
	var module windows.Handle
	if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) != nil {
		return nil
	}
	handle, _, _ := setKeyboardHook.Call(keyboardLowLevelHook, dropKeyCallback(), uintptr(module), 0)
	if handle == 0 {
		return nil
	}
	// Index zero is the aggregate virtual key for Alt, Ctrl and Shift.
	dropModifier.held = 0
	for i := 1; i < len(keys); i++ {
		dropModifier.held.update(i, isAsyncKeyDown(keys[i]))
	}
	dropModifier.keys, dropModifier.changed = keys, changed
	return func() {
		dropModifier.keys, dropModifier.changed = nil, nil
		_, _, _ = removeKeyboardHook.Call(handle)
	}
}

const (
	captureStart = 0x0008
	captureEnd   = 0x0009
	dragStart    = 0x000e
	dragEnd      = 0x000f
)

// Explorer can enter OLE drag and drop without emitting a drag WinEvent.
// Only its OLE capture qualifies. Ordinary selection also captures the mouse.
type dropDrag struct {
	explicit bool
	capture  uintptr
}

func (d dropDrag) active() bool { return d.explicit || d.capture != 0 }

func (d *dropDrag) observe(event, hwnd uintptr, class string) {
	switch event {
	case dragStart:
		d.explicit = true
	case dragEnd:
		*d = dropDrag{}
	case captureStart:
		if class == "CLIPBRDWNDCLASS" {
			d.capture = hwnd
		}
	case captureEnd:
		if d.capture == hwnd {
			d.capture = 0
		}
	}
}

func (d dropDrag) stillDragging() bool {
	if d.explicit {
		return true
	}
	var info winGUIThreadInfo
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := getGUIThreadInfo.Call(0, uintptr(unsafe.Pointer(&info)))
	return ok != 0 && d.capture != 0 && info.HwndCapture == d.capture
}

// Out-of-context WinEvents run on the registering message loop. Only
// sample while the source advertises an active drag operation.
var dragEvents struct {
	hook   uintptr
	change func(event, hwnd uintptr)
}

var dragEventCallback = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(hook, event, hwnd, _, _, _, _ uintptr) uintptr {
		if dragEvents.hook == hook && dragEvents.change != nil {
			dragEvents.change(event, hwnd)
		}
		return 0
	})
})

func (p *windowsPlatform) WatchDrop(key string, changed func(bool), motion func(int, int, bool)) func() {
	var remove func()
	if changed != nil {
		remove = p.WatchDropKey(key, changed)
	}
	if motion == nil || dragEvents.hook != 0 {
		return remove
	}
	h, _, _ := user32.NewProc("SetWinEventHook").Call(captureStart, dragEnd, 0, dragEventCallback(), 0, 0, 0)
	if h == 0 {
		return remove
	}
	var drag dropDrag
	var timer *time.Timer
	var generation uint64
	stop := func() {
		drag = dropDrag{}
		generation++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		motion(0, 0, false)
	}
	dragEvents.hook = h
	dragEvents.change = func(event, hwnd uintptr) {
		var class string
		if event == captureStart && hwnd != 0 {
			var buf [64]uint16
			n, _, _ := getClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			class = windows.UTF16ToString(buf[:n])
		}
		wasActive := drag.active()
		drag.observe(event, hwnd, class)
		if wasActive == drag.active() {
			return
		}
		if !drag.active() {
			stop()
			return
		}
		// Keep one coordinate system across mixed-DPI monitor boundaries.
		_, _, dpi, ok := pointerWorkArea()
		if !ok || dpi <= 0 {
			stop()
			return
		}
		token := generation
		var tick func()
		tick = func() {
			if token != generation {
				return
			}
			var pt winPoint
			result, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			if result == 0 || !p.DropButtonDown() || !drag.stillDragging() {
				stop()
				return
			}
			motion(scaledInt(int(pt.X), 96, dpi), scaledInt(int(pt.Y), 96, dpi), true)
			timer = time.AfterFunc(20*time.Millisecond, func() { resident.Post(tick) })
		}
		tick()
	}
	return func() {
		dragEvents.hook = 0
		dragEvents.change = nil
		_, _, _ = user32.NewProc("UnhookWinEvent").Call(h)
		stop()
		if remove != nil {
			remove()
		}
	}
}
