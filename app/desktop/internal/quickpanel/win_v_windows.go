package quickpanel

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var (
	setKeyboardHook    = user32.NewProc("SetWindowsHookExW")
	removeKeyboardHook = user32.NewProc("UnhookWindowsHookEx")
	callNextHook       = user32.NewProc("CallNextHookEx")
	peekHookMessage    = user32.NewProc("PeekMessageW")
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
	winVResumeMessage    = 0x8002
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
	watch     winVWatch
	message   hookMessage
	stopping  atomic.Bool
	threadID  uint32
	vDown     bool
	consumed  bool
}

// The main thread owns the binding. Each pump has its own queue and lifetime.
// A delayed restart or press must never outlive a change of binding.
type winVBinding struct {
	hook            *winVHook
	received, press func()
}

var activeWinV *winVBinding

func RegisterWinV(received, press func()) (func(), error) {
	if activeWinV != nil {
		return nil, windows.ERROR_ALREADY_EXISTS
	}
	b := &winVBinding{received: received, press: press}
	if err := b.start(); err != nil {
		return nil, err
	}
	activeWinV = b
	offResume := mygo.Power.OnResume(b.resume)
	offUnlock := mygo.Power.OnUnlockScreen(b.resume)
	return sync.OnceFunc(func() {
		activeWinV = nil
		offUnlock()
		offResume()
		h := b.hook
		h.stopping.Store(true)
		select {
		case <-h.done:
			return
		default:
		}
		posted, _, _ := postHookMessage.Call(uintptr(h.threadID), quitMessage, 0, 0)
		if posted != 0 {
			<-h.done
		}
	}), nil
}

func (b *winVBinding) resume() {
	if activeWinV != b {
		return
	}
	h := b.hook
	select {
	case <-h.done:
		_ = b.start()
	default:
		_, _, _ = postHookMessage.Call(uintptr(h.threadID), winVResumeMessage, 0, 0)
	}
}

func (b *winVBinding) start() error {
	h := &winVHook{
		pressed:   make(chan struct{}, 1),
		refreshed: make(chan error, 1),
		done:      make(chan struct{}),
	}
	ready := make(chan error, 1)
	go h.run(ready)
	if err := <-ready; err != nil {
		<-h.done
		return err
	}
	b.hook = h
	go b.listen(h)
	return nil
}

func (b *winVBinding) listen(h *winVHook) {
	for {
		select {
		case <-h.done:
			if !h.stopping.Load() {
				b.retry(h, 250*time.Millisecond)
			}
			return
		case <-h.pressed:
			if h.stopping.Load() {
				return
			}
			b.received()
			// SendInput must not block the thread pumping the hook.
			maskWindowsKeyRelease()
			mygo.RunOnMain(func() {
				if activeWinV == b && b.hook == h {
					b.press()
				}
			})
		}
	}
}

func (b *winVBinding) retry(dead *winVHook, delay time.Duration) {
	time.AfterFunc(delay, func() {
		mygo.RunOnMain(func() {
			if activeWinV == b && b.hook == dead {
				if err := b.start(); err != nil && delay < 4*time.Second {
					b.retry(dead, delay*2)
				}
			}
		})
	})
}

// RefreshWinV runs on the main thread. A dead pump needs a new thread,
// whereas a live pump can replace its hook without a gap in coverage.
func RefreshWinV() error {
	b := activeWinV
	if b == nil {
		return windows.ERROR_INVALID_HOOK_HANDLE
	}
	h := b.hook
	select {
	case <-h.done:
		return b.start()
	default:
	}
	posted, _, err := postHookMessage.Call(uintptr(h.threadID), winVRefreshMessage, 0, 0)
	if posted == 0 {
		return err
	}
	select {
	case err := <-h.refreshed:
		return err
	case <-h.done:
		return b.start()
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
	message := &h.message
	_, _, _ = peekHookMessage.Call(uintptr(unsafe.Pointer(message)), 0, 0, 0, 0)
	h.threadID = windows.GetCurrentThreadId()
	var module windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module); err != nil {
		ready <- err
		return
	}
	// Resolve the message pump and callback calls before Windows can deliver
	// input. A slow callback during cold startup can silently lose the hook.
	for _, proc := range []*windows.LazyProc{getHookMessage, callNextHook, postHookMessage} {
		if err := proc.Find(); err != nil {
			ready <- err
			return
		}
	}
	currentWinVHook.Store(h)
	defer currentWinVHook.Store(nil)
	closeWatch := h.watch.open()
	defer closeWatch()
	h.vDown = keyIsDown('V')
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
	// As with the paste interceptor, pump sent hook calls even after idle.
	// A filtered wait for posted messages can strand low-level callbacks.
	for !h.stopping.Load() {
		got, _, _ := getHookMessage.Call(uintptr(unsafe.Pointer(message)), 0, 0, 0)
		if int32(got) <= 0 {
			return
		}
		if message.window != 0 {
			if message.message == 0xff && message.window == h.watch.window { // WM_INPUT
				h.watch.activity(h.threadID)
			}
			_, _, _ = dispatchWinVMessage.Call(uintptr(unsafe.Pointer(message)))
			continue
		}
		switch message.message {
		case winVPressedMessage:
			select {
			case h.pressed <- struct{}{}:
			default:
			}
		case winVRefreshMessage, winVResumeMessage:
			manual := message.message == winVRefreshMessage
			newHandle, err := install()
			if newHandle != 0 {
				removeKeyboardHook.Call(handle)
				handle, err = newHandle, nil
				// A desktop switch or lost hook can hide a V release. Preserve
				// a consumed hold across an ordinary manual chain refresh.
				if !manual || !h.consumed {
					h.vDown, h.consumed = keyIsDown('V'), false
				}
			}
			if manual {
				h.refreshed <- err
			}
		}
	}
}

func winVKeyboardProc(code int32, message uintptr, event *keyboardHookEvent) uintptr {
	if h := currentWinVHook.Load(); code == 0 && h != nil && !h.stopping.Load() {
		h.watch.sawCallback = true
		if event.key == 'V' {
			// The paste controller can send Ctrl+V while a physical V from the
			// consumed shortcut is still down. Keep that separate from repeats.
			panelPaste := event.flags&injectedHookKey != 0 && event.extraInfo == panelPasteTag
			if !panelPaste && h.handleV(message) {
				return 1
			}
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
