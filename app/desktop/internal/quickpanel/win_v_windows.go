package quickpanel

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var (
	setKeyboardHook    = user32.NewProc("SetWindowsHookExW")
	removeKeyboardHook = user32.NewProc("UnhookWindowsHookEx")
	callNextHook       = user32.NewProc("CallNextHookEx")
	peekHookMessage    = user32.NewProc("PeekMessageW")
	waitHookMessage    = user32.NewProc("MsgWaitForMultipleObjectsEx")
	postHookMessage    = user32.NewProc("PostThreadMessageW")
	winVCallback       = sync.OnceValue(func() uintptr { return windows.NewCallback(winVKeyboardProc) })
	currentWinVHook    atomic.Pointer[winVHook]
	winVPressCount     atomic.Uint64
)

const (
	keyboardLowLevelHook = 13 // WH_KEYBOARD_LL
	quitMessage          = 0x0012
	keyDownMessage       = 0x0100
	keyUpMessage         = 0x0101
	sysKeyDownMessage    = 0x0104
	sysKeyUpMessage      = 0x0105
	winVPressedMessage   = 0x8000 // WM_APP
	winVRefreshMessage   = 0x8001
	postedOrSentMessage  = 0x0048 // QS_POSTMESSAGE | QS_SENDMESSAGE
	queuedInput          = 0x0004 // MWMO_INPUTAVAILABLE
	removeMessage        = 0x0001 // PM_REMOVE
	injectedHookKey      = 0x0010 // LLKHF_INJECTED
)

type hookMessage struct {
	window  uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

// keyboardHookEvent has the Windows KBDLLHOOKSTRUCT layout.
type keyboardHookEvent struct {
	key, scanCode, flags, time uint32
	extraInfo                  uintptr
}

type winVHook struct {
	pressed   chan struct{}
	refreshed chan error
	done      chan struct{}
	stop      windows.Handle
	stopping  atomic.Bool
	threadID  uint32
	vDown     bool
	consumed  bool
}

// RegisterWinV claims the shell's clipboard shortcut for the current Desktop
// session. Call the returned cleanup from the mygo main thread.
func RegisterWinV(received, press func()) (func(), error) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	hook := &winVHook{
		pressed:   make(chan struct{}, 1),
		refreshed: make(chan error, 1),
		done:      make(chan struct{}),
		stop:      stop,
	}
	ready := make(chan error, 1)
	go hook.run(ready)
	if err := <-ready; err != nil {
		<-hook.done
		_ = windows.CloseHandle(stop)
		return nil, err
	}
	go func() {
		for {
			select {
			case <-hook.done:
				return
			case <-hook.pressed:
				// Keep SendInput on the worker so the hook thread can continue
				// processing callbacks while the mask crosses the hook chain.
				if hook.stopping.Load() {
					return
				}
				received()
				maskWindowsKeyRelease()
				mygo.RunOnMain(func() {
					select {
					case <-hook.done:
						return
					default:
					}
					if !hook.stopping.Load() {
						press()
					}
				})
			}
		}
	}()
	return sync.OnceFunc(func() {
		hook.stopping.Store(true)
		if err := windows.SetEvent(stop); err != nil {
			// Fall back to the thread queue if signaling the event fails.
			posted, _, _ := postHookMessage.Call(uintptr(hook.threadID), quitMessage, 0, 0)
			if posted == 0 {
				go func() { <-hook.done; _ = windows.CloseHandle(stop) }()
				return
			}
		}
		<-hook.done
		_ = windows.CloseHandle(stop)
	}), nil
}

// RefreshWinV moves the active hook to the head of the Windows hook chain.
// Call it from the mygo main thread, which owns registration and shutdown.
func RefreshWinV() error {
	hook := currentWinVHook.Load()
	if hook == nil {
		return windows.ERROR_INVALID_HOOK_HANDLE
	}
	posted, _, err := postHookMessage.Call(uintptr(hook.threadID), winVRefreshMessage, 0, 0)
	if posted == 0 {
		return err
	}
	select {
	case err := <-hook.refreshed:
		return err
	case <-hook.done:
		return windows.ERROR_INVALID_HOOK_HANDLE
	}
}

func (h *winVHook) run(ready chan<- error) {
	// Retire the dedicated OS thread with its message queue on return.
	runtime.LockOSThread()
	defer close(h.done)

	// Unlike RegisterHotKey, a hook does not reject two registrations for the
	// same keys. Keep one handle per Windows session across Unic tray profiles.
	name, _ := windows.UTF16PtrFromString(`Local\UniClipboard.Desktop.WinV`)
	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if err != nil {
		ready <- err
		return
	}

	// Create the thread's queue before installing the hook so the callback
	// can post Win+V presses as soon as Windows starts delivering input.
	var message hookMessage
	_, _, _ = peekHookMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 0)
	h.threadID = windows.GetCurrentThreadId()
	var module windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module); err != nil {
		ready <- err
		return
	}
	// Resolve the message pump and callback calls before Windows can deliver
	// input. A slow callback during cold startup can silently lose the hook.
	for _, proc := range []*windows.LazyProc{waitHookMessage, callNextHook, postHookMessage} {
		if err := proc.Find(); err != nil {
			ready <- err
			return
		}
	}
	h.vDown = keyIsDown('V')
	currentWinVHook.Store(h)
	defer currentWinVHook.Store(nil)
	install := func() (uintptr, error) {
		handle, _, err := setKeyboardHook.Call(keyboardLowLevelHook, winVCallback(), uintptr(module), 0)
		return handle, err
	}
	handle, err := install()
	if handle == 0 {
		ready <- err
		return
	}
	defer func() { removeKeyboardHook.Call(handle) }()
	ready <- nil
	for {
		reason, _, _ := waitHookMessage.Call(1, uintptr(unsafe.Pointer(&h.stop)), windows.INFINITE, postedOrSentMessage, queuedInput)
		if reason != windows.WAIT_OBJECT_0+1 {
			return
		}
		gotMessage, _, _ := peekHookMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, removeMessage)
		if gotMessage == 0 {
			continue
		}
		switch message.message {
		case quitMessage:
			return
		case winVPressedMessage:
			select {
			case h.pressed <- struct{}{}:
			default:
			}
		case winVRefreshMessage:
			newHandle, err := install()
			if newHandle != 0 {
				removeKeyboardHook.Call(handle)
				handle, err = newHandle, nil
				// Continue suppressing repeats of a press we already consumed.
				if !h.consumed {
					h.vDown = keyIsDown('V')
				}
			}
			h.refreshed <- err
		}
	}
}

func winVKeyboardProc(code int32, message uintptr, event *keyboardHookEvent) uintptr {
	if code == 0 && event.key == 'V' {
		// The paste controller can send Ctrl+V while a physical V from the
		// consumed shortcut is still down. Keep that separate from repeats.
		panelPaste := event.flags&injectedHookKey != 0 && event.extraInfo == panelPasteTag
		if hook := currentWinVHook.Load(); hook != nil && !hook.stopping.Load() && !panelPaste && hook.handleV(message) {
			return 1
		}
	}
	result, _, _ := callNextHook.Call(0, uintptr(code), message, uintptr(unsafe.Pointer(event)))
	return result
}

func (h *winVHook) handleV(message uintptr) bool {
	switch message {
	case keyUpMessage, sysKeyUpMessage:
		consumed := h.consumed
		h.vDown, h.consumed = false, false
		return consumed
	case keyDownMessage, sysKeyDownMessage:
		if h.vDown {
			return h.consumed
		}
		h.vDown = true
	default:
		return false
	}
	if (!keyIsDown(windows.VK_LWIN) && !keyIsDown(windows.VK_RWIN)) ||
		keyIsDown(windows.VK_CONTROL) || keyIsDown(windows.VK_MENU) || keyIsDown(windows.VK_SHIFT) {
		return false
	}
	// Leave the hook callback before injecting the mask or dispatching UI work.
	posted, _, _ := postHookMessage.Call(uintptr(h.threadID), winVPressedMessage, 0, 0)
	if posted == 0 {
		return false
	}
	h.consumed = true
	winVPressCount.Add(1)
	return true
}

func keyIsDown(key uintptr) bool {
	state, _, _ := getKeyState.Call(key)
	return state&0x8000 != 0
}

func maskWindowsKeyRelease() {
	// With V suppressed, releasing Win could open Start. Send the same
	// unused virtual-key release that PowerToys uses to mark the chord.
	inputs := [...]keyboardInput{{kind: keyboardInputKind, keyboardInputData: keyboardInputData{key: 0xff, flags: keyboardKeyUp}}}
	sendKeyboardInputs(inputs[:])
}
