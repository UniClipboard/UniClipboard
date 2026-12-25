package quickpanel

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dispatchWinVMessage  = user32.NewProc("DispatchMessageW")
	registerRawDevices   = user32.NewProc("RegisterRawInputDevices")
	registeredRawDevices = user32.NewProc("GetRegisteredRawInputDevices")
)

// Both input paths run on the hook thread. Only a signal that keyboard input
// occurred is needed. Never read the raw input buffer or retain key data.
type winVWatch struct {
	window                     uintptr
	sawCallback                bool
	missingSince, lastRecovery time.Time
}

// Low-level hooks can be silently removed while their message loop is alive.
// Require sustained independent keyboard activity without callbacks. Batched
// input can deliver several callbacks before their WM_INPUT messages.
func (w *winVWatch) missing(now time.Time) bool {
	if w.sawCallback {
		w.sawCallback = false
		w.missingSince = time.Time{}
		return false
	}
	if w.missingSince.IsZero() {
		w.missingSince = now
		return false
	}
	return now.Sub(w.missingSince) >= 500*time.Millisecond && now.Sub(w.lastRecovery) >= 10*time.Second
}

func (w *winVWatch) activity(threadID uint32) {
	now := time.Now()
	if !w.missing(now) {
		return
	}
	posted, _, _ := postHookMessage.Call(uintptr(threadID), winVResumeMessage, 0, 0)
	if posted != 0 {
		w.lastRecovery, w.missingSince = now, time.Time{}
	}
}

func (w *winVWatch) open() func() {
	// Use a message-only window. Failure must not prevent hook installation.
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if hwnd == 0 {
		return func() {}
	}
	destroy := func() { _, _, _ = user32.NewProc("DestroyWindow").Call(hwnd) }
	w.window = hwnd
	const inputSink = 0x100
	raw := changeWinVReceiver(0, hwnd, inputSink)
	return func() {
		if raw {
			const remove = 1
			changeWinVReceiver(hwnd, 0, remove)
		}
		destroy()
	}
}

// Windows allows only one raw input target per device class in a process.
// Leave any existing registration alone, including a foreground-only one.
func changeWinVReceiver(from, to uintptr, flags uint32) bool {
	type rawDevice struct {
		page, usage uint16
		flags       uint32
		target      uintptr
	}
	keyboard := rawDevice{1, 6, flags, to}
	size := unsafe.Sizeof(keyboard)
	var devices [32]rawDevice
	count := uint32(len(devices))
	n, _, _ := registeredRawDevices.Call(uintptr(unsafe.Pointer(&devices[0])), uintptr(unsafe.Pointer(&count)), size)
	if n > uintptr(len(devices)) {
		return false
	}
	found := false
	for _, d := range devices[:n] {
		if d.page == keyboard.page && (d.usage == keyboard.usage || d.usage == 0) {
			if from == 0 || d.target != from || d.usage == 0 {
				return false
			}
			found = true
		}
	}
	if from != 0 && !found {
		return false
	}
	ok, _, _ := registerRawDevices.Call(uintptr(unsafe.Pointer(&keyboard)), 1, size)
	return ok != 0
}
