//go:build windows

package quickpanel

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getHookMessage   = user32.NewProc("GetMessageW")
	ctrlVCallback    = sync.OnceValue(func() uintptr { return windows.NewCallback(ctrlVKeyboardProc) })
	currentCtrlVHook atomic.Pointer[ctrlVHook]
	currentKeyHook   atomic.Pointer[ctrlVHook]
	keyCallback      = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(code int32, message uintptr, ev *keyboardHookEvent) uintptr {
			return dispatchHook(currentKeyHook.Load(), code, message, ev)
		})
	})
)

type ctrlVHook struct {
	onKey    func(message uintptr, ev *keyboardHookEvent) bool
	pressed  chan struct{}
	done     chan struct{}
	stopping atomic.Bool
	threadID uint32
	vDown    bool
	consumed bool
}

// RegisterPasteIntercept temporarily intercepts physical Ctrl+V via
// WH_KEYBOARD_LL while a Floating Stack session has queued items. Self-injected
// Ctrl+V events (LLKHF_INJECTED) pass through untouched.
func RegisterPasteIntercept(onPaste func()) (func(), error) {
	return registerKeyHook(onPaste, nil)
}

// registerKeyHook routes panel input to onKey or physical Ctrl+V to onPaste.
func registerKeyHook(onPaste func(), onKey func(uintptr, *keyboardHookEvent) bool) (func(), error) {
	hook := &ctrlVHook{
		onKey:   onKey,
		pressed: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	ready := make(chan error, 1)
	go hook.run(ready)
	if err := <-ready; err != nil {
		<-hook.done
		return nil, err
	}
	go func() {
		for {
			select {
			case <-hook.done:
				return
			case <-hook.pressed:
				if hook.stopping.Load() {
					return
				}
				if onPaste != nil {
					onPaste()
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		hook.stopping.Store(true)
		posted, _, _ := postHookMessage.Call(uintptr(hook.threadID), quitMessage, 0, 0)
		if posted != 0 {
			<-hook.done
		}
	}), nil
}

func (h *ctrlVHook) run(ready chan<- error) {
	// Retire the dedicated thread with its private message queue on exit.
	runtime.LockOSThread()
	defer close(h.done)

	h.threadID = windows.GetCurrentThreadId()
	var msg hookMessage
	_, _, _ = peekHookMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)
	var module windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module); err != nil {
		ready <- err
		return
	}
	for _, proc := range []*windows.LazyProc{getHookMessage, callNextHook, postHookMessage} {
		if err := proc.Find(); err != nil {
			ready <- err
			return
		}
	}
	h.vDown = keyIsDown('V')
	// Floating Stack and the opening guard can coexist in the helper.
	slot, callback := &currentCtrlVHook, ctrlVCallback
	if h.onKey != nil {
		slot, callback = &currentKeyHook, keyCallback
	}
	slot.Store(h)
	defer slot.CompareAndSwap(h, nil)

	handle, _, err := setKeyboardHook.Call(keyboardLowLevelHook, callback(), uintptr(module), 0)
	if handle == 0 {
		ready <- err
		return
	}
	ready <- nil

	defer func() {
		removeKeyboardHook.Call(handle)
	}()

	// Windows sends WH_KEYBOARD_LL callbacks to the installing thread. A
	// filtered queue wait can leave them undelivered after idle. GetMessage
	// pumps these calls directly and WM_QUIT wakes it for shutdown.
	for !h.stopping.Load() {
		got, _, _ := getHookMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(got) <= 0 {
			return
		}
	}
}

func ctrlVKeyboardProc(code int32, message uintptr, ev *keyboardHookEvent) uintptr {
	return dispatchHook(currentCtrlVHook.Load(), code, message, ev)
}

func dispatchHook(h *ctrlVHook, code int32, message uintptr, ev *keyboardHookEvent) uintptr {
	if code >= 0 && h != nil && !h.stopping.Load() && ev != nil && h.consume(message, ev) {
		return 1
	}
	ret, _, _ := callNextHook.Call(0, uintptr(code), message, uintptr(unsafe.Pointer(ev)))
	return ret
}

func (h *ctrlVHook) consume(message uintptr, ev *keyboardHookEvent) bool {
	if ev.flags&injectedHookKey != 0 {
		// Remapped keyboards can deliver Enter and navigation as injected
		// events. Only offer named commands to the keep-focus listener. Its
		// foreground and modifier checks still decide whether to consume them.
		const lowerIntegrity = 0x02 // LLKHF_LOWER_IL_INJECTED
		if h.onKey == nil || ev.flags&lowerIntegrity != 0 || ev.extraInfo == panelPasteTag || panelKeyNames[ev.key] == "" {
			return false
		}
	}
	if h.onKey != nil {
		return h.onKey(message, ev)
	}
	if ev.key != 'V' {
		return false
	}
	switch message {
	case keyDownMessage, sysKeyDownMessage:
		ctrl := isAsyncKeyDown(windows.VK_CONTROL) || isAsyncKeyDown(windows.VK_LCONTROL) || isAsyncKeyDown(windows.VK_RCONTROL)
		other := isAsyncKeyDown(windows.VK_MENU) || isAsyncKeyDown(windows.VK_LMENU) || isAsyncKeyDown(windows.VK_RMENU) ||
			isAsyncKeyDown(windows.VK_SHIFT) || isAsyncKeyDown(windows.VK_LSHIFT) || isAsyncKeyDown(windows.VK_RSHIFT) ||
			isAsyncKeyDown(windows.VK_LWIN) || isAsyncKeyDown(windows.VK_RWIN)
		if ctrl && !other {
			if !h.vDown {
				h.vDown = true
				h.consumed = true
				select {
				case h.pressed <- struct{}{}:
				default:
				}
			}
			return true
		}
	case keyUpMessage, sysKeyUpMessage:
		if h.vDown {
			h.vDown = false
			if h.consumed {
				h.consumed = false
				return true
			}
		}
	}
	return false
}
