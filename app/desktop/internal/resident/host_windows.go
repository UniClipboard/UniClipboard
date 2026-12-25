package resident

import (
	"errors"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	defWindowProc  = user32.NewProc("DefWindowProcW")
	postMessage    = user32.NewProc("PostMessageW")
	messageWindow  windows.Handle
	threadID       atomic.Uint32
	taskbarCreated uintptr
	hotkeys        = make(map[uintptr]func())
	nextID         uintptr
	sessionResume  func()
)

const (
	wmClose          = 0x10
	wmEndSession     = 0x16
	wmSettingChange  = 0x1a
	wmThemeChanged   = 0x31a
	wmDPIChanged     = 0x2e0
	wmHotkey         = 0x312
	wmPowerBroadcast = 0x0218
	wmSessionChange  = 0x02b1
	resumeAutomatic  = 0x12
	wmWake           = 0x8001
	wmTray           = 0x8002
)

// Win32 WNDCLASSW and MSG. The invisible top-level window also receives
// TaskbarCreated, which message-only windows cannot receive.
type windowClass struct {
	style                         uint32
	proc                          uintptr
	classBytes, windowBytes       int32
	instance, icon, cursor, brush windows.Handle
	menu, name                    *uint16
}

type message struct {
	window         windows.Handle
	id             uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

func runPlatform() error {
	threadID.Store(windows.GetCurrentThreadId())
	defer threadID.Store(0)
	// Per-monitor V2. Coordinates for the ring and target capture are physical.
	if dpi := user32.NewProc("SetProcessDpiAwarenessContext"); dpi.Find() == nil {
		_, _, _ = dpi.Call(^uintptr(3))
	}
	name, _ := windows.UTF16PtrFromString("UnicResident")
	mod, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	class := windowClass{proc: windows.NewCallback(windowProc), name: name, instance: windows.Handle(mod)}
	atom, _, err := user32.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return err
	}
	defer func() { _, _, _ = user32.NewProc("UnregisterClassW").Call(atom, mod) }()
	taskbar, _ := windows.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, _ = user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(taskbar)))
	if taskbarCreated == 0 {
		return errors.New("cannot register Explorer restart message")
	}
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0x08000080, atom, 0, 0x80000000, 0, 0, 0, 0, 0, 0, mod, 0)
	if hwnd == 0 {
		return err
	}
	messageWindow = windows.Handle(hwnd)
	defer func() { _, _, _ = user32.NewProc("DestroyWindow").Call(hwnd) }()
	ready()
	get := user32.NewProc("GetMessageW")
	dispatch := user32.NewProc("DispatchMessageW")
	for {
		var msg message
		r, _, e := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(r) {
		case -1:
			stop()
			return e
		case 0:
			stop()
			return nil
		}
		_, _, _ = dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func windowProc(hwnd, msg, w, l uintptr) uintptr {
	switch msg {
	case wmWake:
		drain()
	case wmHotkey:
		if fn := hotkeys[w]; fn != nil {
			fn()
		}
	case wmTray:
		trayMessage(uint32(w), uint32(l))
	case wmPowerBroadcast:
		if w == resumeAutomatic && sessionResume != nil {
			sessionResume()
		}
		return 1
	case wmSessionChange:
		if w == windows.WTS_SESSION_UNLOCK && sessionResume != nil {
			sessionResume()
		}
	case wmClose:
		Quit()
	case wmEndSession:
		if w != 0 {
			stop()
		}
	case taskbarCreated:
		restoreTray()
	case wmThemeChanged, wmDPIChanged, wmSettingChange:
		if loop.onTheme != nil {
			loop.onTheme()
		}
	default:
		r, _, _ := defWindowProc.Call(hwnd, msg, w, l)
		return r
	}
	return 0
}

// OnSessionResume belongs to the active Win+V binding on the resident
// thread. Power broadcasts still arrive if session registration fails.
func OnSessionResume(fn func()) func() {
	const notifyForThisSession = 0
	hwnd := uintptr(messageWindow)
	wts := windows.NewLazySystemDLL("wtsapi32.dll")
	registered, _, _ := wts.NewProc("WTSRegisterSessionNotification").Call(hwnd, notifyForThisSession)
	sessionResume = fn
	return func() {
		sessionResume = nil
		if registered != 0 {
			_, _, _ = wts.NewProc("WTSUnRegisterSessionNotification").Call(hwnd)
		}
	}
}

func onMainThread() bool { return windows.GetCurrentThreadId() == threadID.Load() }
func wakePlatform()      { _, _, _ = postMessage.Call(uintptr(messageWindow), wmWake, 0, 0) }
func stopPlatform() {
	_, _, _ = user32.NewProc("EndMenu").Call()
	_, _, _ = user32.NewProc("PostQuitMessage").Call(0)
}

func registerKey(s nativekey.Stroke, fn func()) (func(), error) {
	vk := nativekey.WindowsCode(s.Key)
	if vk == 0 {
		return nil, errors.New("unsupported Win32 key")
	}
	mod := uintptr(0x4000) // MOD_NOREPEAT
	if s.Alt {
		mod |= 1
	}
	if s.Ctrl {
		mod |= 2
	}
	if s.Shift {
		mod |= 4
	}
	if s.Super {
		mod |= 8
	}
	// Application IDs occupy 0..0xbfff. Do not immediately reuse a released
	// ID: a WM_HOTKEY for the previous binding may already be queued.
	if len(hotkeys) >= 0xbfff {
		return nil, errors.New("all hotkey IDs are in use")
	}
	for {
		nextID = nextID%0xbfff + 1
		if hotkeys[nextID] == nil {
			break
		}
	}
	id := nextID
	r, _, err := user32.NewProc("RegisterHotKey").Call(uintptr(messageWindow), id, mod, vk)
	if r == 0 {
		return nil, err
	}
	hotkeys[id] = fn
	return func() {
		delete(hotkeys, id)
		_, _, _ = user32.NewProc("UnregisterHotKey").Call(uintptr(messageWindow), id)
	}, nil
}

func PreferredLanguages() []string {
	names, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	return names
}

// Helper has no taskbar button to badge. The localized count is in the tray.
func SetBadge(int)         {}
func SetAppearance(string) {}
