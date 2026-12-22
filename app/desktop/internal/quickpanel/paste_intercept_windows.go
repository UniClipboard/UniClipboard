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
		return windows.NewCallback(func(code int32, w, l uintptr) uintptr { return dispatchHook(currentKeyHook.Load(), code, w, l) })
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

// registerKeyHook passes every physical key to onKey when set, and consumes
// those it accepts. Otherwise it reports Ctrl+V to onPaste.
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

func ctrlVKeyboardProc(code int32, wParam, lParam uintptr) uintptr {
	return dispatchHook(currentCtrlVHook.Load(), code, wParam, lParam)
}
func dispatchHook(h *ctrlVHook, code int32, wParam, lParam uintptr) uintptr {
	if code < 0 || h == nil || h.stopping.Load() || lParam == 0 {
		return callNextHookResult(code, wParam, lParam)
	}
	ev := (*keyboardHookEvent)(unsafe.Pointer(lParam))
	// Always pass through injected events (including our own SendInput Ctrl+V).
	if ev.flags&injectedHookKey != 0 {
		return callNextHookResult(code, wParam, lParam)
	}
	if h.onKey != nil {
		if h.onKey(wParam, ev) {
			return 1
		}
		return callNextHookResult(code, wParam, lParam)
	}
	if ev.key != 'V' {
		return callNextHookResult(code, wParam, lParam)
	}
	switch wParam {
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
			return 1
		}
	case keyUpMessage, sysKeyUpMessage:
		if h.vDown {
			h.vDown = false
			if h.consumed {
				h.consumed = false
				return 1
			}
		}
	}
	return callNextHookResult(code, wParam, lParam)
}

func callNextHookResult(code int32, wParam, lParam uintptr) uintptr {
	ret, _, _ := callNextHook.Call(0, uintptr(code), wParam, lParam)
	return ret
}
