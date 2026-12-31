package quickpanel

import (
	"slices"
	"sync"
	"unsafe"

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
