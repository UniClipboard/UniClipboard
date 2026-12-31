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
	changed func(bool)
}

func dropModifierEvent(code int32, message uintptr, event *keyboardHookEvent) uintptr {
	if code == 0 && dropModifier.changed != nil && event.flags&injectedHookKey == 0 && slices.Contains(dropModifier.keys, uintptr(event.key)) {
		dropModifier.changed(message == keyDownMessage || message == sysKeyDownMessage)
	}
	result, _, _ := callNextHook.Call(0, uintptr(code), message, uintptr(unsafe.Pointer(event)))
	return result
}

func (*windowsPlatform) DropButtonDown() bool { return isAsyncKeyDown(1) }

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
	dropModifier.keys, dropModifier.changed = keys, changed
	return func() {
		dropModifier.keys, dropModifier.changed = nil, nil
		_, _, _ = removeKeyboardHook.Call(handle)
	}
}
