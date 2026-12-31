//go:build windows

package quickpanel

import (
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
)

var user32 = windows.NewLazySystemDLL("user32.dll")
var getForeground = user32.NewProc("GetForegroundWindow")
var getWindowPID = user32.NewProc("GetWindowThreadProcessId")
var setForeground = user32.NewProc("SetForegroundWindow")
var showWindow = user32.NewProc("ShowWindow")
var getKeyState = user32.NewProc("GetAsyncKeyState")
var sendInput = user32.NewProc("SendInput")
var isWindow = user32.NewProc("IsWindow")
var isIconic = user32.NewProc("IsIconic")

const (
	keyboardInputKind = 1          // INPUT_KEYBOARD
	keyboardKeyUp     = 2          // KEYEVENTF_KEYUP
	panelPasteTag     = 0x554e4950 // Marks Quick Panel's own SendInput events.
)

type keyboardInput struct {
	kind uint32
	keyboardInputData
}

type keyboardInputData struct {
	key, scanCode uint16
	flags, time   uint32
	extraInfo     uintptr
	_             [2]uint32 // INPUT's union is sized for MOUSEINPUT.
}

func sendKeyboardInputs(inputs []keyboardInput) uintptr {
	sent, _, _ := sendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	return sent
}

type windowsPlatform struct {
	uiaMu  sync.Mutex
	uia    *uiaWorker
	closed bool
}

func NewNative() Platform { return &windowsPlatform{} }
func winIdentity(hwnd uintptr) (int, uint64) {
	valid, _, _ := isWindow.Call(hwnd)
	if valid == 0 {
		return 0, 0
	}
	var pid uint32
	_, _, _ = getWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0, 0
	}
	return int(pid), uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
}
func (*windowsPlatform) Capture() (Target, error) {
	hwnd, _, _ := getForeground.Call()
	pid, born := winIdentity(hwnd)
	if hwnd == 0 || pid == 0 || pid == os.Getpid() || born == 0 {
		return Target{}, ErrTarget
	}
	return Target{ID: hwnd, PID: pid, Born: born}, nil
}
func (*windowsPlatform) Check(t Target) error {
	pid, born := winIdentity(t.ID)
	if pid != t.PID || pid == 0 || pid == os.Getpid() || born != t.Born || born == 0 {
		return ErrTarget
	}
	return nil
}
func (p *windowsPlatform) Activate(t Target) error {
	if err := p.Check(t); err != nil {
		return err
	}
	foreground, _, _ := getForeground.Call()
	if foreground == t.ID {
		return nil
	}
	pid, _ := winIdentity(foreground)
	if pid != os.Getpid() {
		return ErrFocus
	}
	// SW_RESTORE also unmaximizes a window. Use it only to recover a minimized target.
	if minimized, _, _ := isIconic.Call(t.ID); minimized != 0 {
		_, _, _ = showWindow.Call(t.ID, windows.SW_RESTORE)
	}
	ok, _, _ := setForeground.Call(t.ID)
	if ok == 0 {
		if current, _, _ := getForeground.Call(); current != t.ID {
			return ErrFocus
		}
	}
	return nil
}
func (*windowsPlatform) ActivateBeforeHide() bool { return true }

func (*windowsPlatform) OwnsForeground() bool {
	h, _, _ := getForeground.Call()
	pid, _ := winIdentity(h)
	return pid == os.Getpid()
}
func (p *windowsPlatform) Ready(t Target) (bool, error) {
	if err := p.Check(t); err != nil {
		return false, err
	}
	h, _, _ := getForeground.Call()
	if h == 0 {
		return false, nil
	}
	if h != t.ID {
		pid, _ := winIdentity(h)
		if pid != os.Getpid() {
			return false, ErrFocus
		}
		return false, nil
	}
	for _, key := range []uintptr{0x10, 0x11, 0x12, 0x5b, 0x5c, 0x0d, 0x56, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39} {
		state, _, _ := getKeyState.Call(key)
		if state&0x8000 != 0 {
			return false, nil
		}
	}
	return true, nil
}
func (p *windowsPlatform) Paste(t Target) error {
	ready, err := p.Ready(t)
	if err != nil {
		return err
	}
	if !ready {
		return ErrFocus
	}
	var inputs [4]keyboardInput
	for i, key := range [4]uint16{windows.VK_CONTROL, 'V', 'V', windows.VK_CONTROL} {
		inputs[i].kind = keyboardInputKind
		inputs[i].key = key
		inputs[i].extraInfo = panelPasteTag
		if i >= 2 {
			inputs[i].flags = keyboardKeyUp
		}
	}
	if sendKeyboardInputs(inputs[:]) != 4 {
		// Release only keys from the submitted chord. Never repeat key-down input.
		sendKeyboardInputs(inputs[2:])
		return ErrInput
	}
	return nil
}

// PasteDirect synthesizes a Ctrl+V chord directly to target without waiting
// for a held Ctrl modifier to be released; WH_KEYBOARD_LL ignores LLKHF_INJECTED.
func (p *windowsPlatform) PasteDirect(t Target) error {
	if err := p.Check(t); err != nil {
		return err
	}
	hwnd, _, _ := getForeground.Call()
	if hwnd == 0 || hwnd != t.ID || p.OwnsForeground() {
		return ErrFocus
	}
	ctrlHeld := isAsyncKeyDown(windows.VK_CONTROL) || isAsyncKeyDown(windows.VK_LCONTROL) || isAsyncKeyDown(windows.VK_RCONTROL)
	if ctrlHeld {
		var inputs [2]keyboardInput
		inputs[0] = keyboardInput{kind: keyboardInputKind, key: 'V', extraInfo: panelPasteTag}
		inputs[1] = keyboardInput{kind: keyboardInputKind, key: 'V', flags: keyboardKeyUp, extraInfo: panelPasteTag}
		if sendKeyboardInputs(inputs[:]) != 2 {
			sendKeyboardInputs(inputs[1:])
			return ErrInput
		}
		return nil
	}
	var inputs [4]keyboardInput
	for i, key := range [4]uint16{windows.VK_CONTROL, 'V', 'V', windows.VK_CONTROL} {
		inputs[i].kind = keyboardInputKind
		inputs[i].key = key
		inputs[i].extraInfo = panelPasteTag
		if i >= 2 {
			inputs[i].flags = keyboardKeyUp
		}
	}
	if sendKeyboardInputs(inputs[:]) != 4 {
		sendKeyboardInputs(inputs[2:])
		return ErrInput
	}
	return nil
}

func isAsyncKeyDown(vk uintptr) bool {
	// LazyProc.Call allocates its argument slice for every key in a scan.
	state, _, _ := syscall.SyscallN(getKeyState.Addr(), vk)
	return state&0x8000 != 0
}

// HoldKey resolves the virtual key once, without installing a keyboard hook.
func (*windowsPlatform) HoldKey(key string) func() (bool, bool) {
	if key == "super" {
		return func() (bool, bool) {
			return isAsyncKeyDown(windows.VK_LWIN) || isAsyncKeyDown(windows.VK_RWIN), true
		}
	}
	vk := map[string]uintptr{"alt": windows.VK_MENU, "ctrl": windows.VK_CONTROL, "shift": windows.VK_SHIFT}[key]
	if vk == 0 {
		vk = nativekey.WindowsCode(key)
	}
	if vk == 0 {
		return nil
	}
	return func() (bool, bool) { return isAsyncKeyDown(vk), true }
}

// Windows reports each modifier under both its generic and side-specific codes.
func windowsModifierKeys(key string) []uintptr {
	switch key {
	case "alt":
		return []uintptr{windows.VK_MENU, windows.VK_LMENU, windows.VK_RMENU}
	case "ctrl":
		return []uintptr{windows.VK_CONTROL, windows.VK_LCONTROL, windows.VK_RCONTROL}
	case "shift":
		return []uintptr{windows.VK_SHIFT, windows.VK_LSHIFT, windows.VK_RSHIFT}
	case "super":
		return []uintptr{windows.VK_LWIN, windows.VK_RWIN}
	}
	return nil
}

func (*windowsPlatform) PanelHoldChord(key string) func(bool) bool {
	return windowsHoldChord(key, isAsyncKeyDown, winVPressCount.Load)
}

func windowsHoldChord(key string, pressed func(uintptr) bool, winVCount func() uint64) func(bool) bool {
	keys := windowsModifierKeys(key)
	if len(keys) == 0 {
		keys = []uintptr{nativekey.WindowsCode(key)}
	}
	var selected [256]bool
	for _, vk := range keys {
		selected[vk] = true
	}
	baseline := winVCount()
	return func(down bool) bool {
		if !down {
			baseline = winVCount()
			return false
		}
		// The Win+V hook can consume V before GetAsyncKeyState sees it.
		if key == "super" && winVCount() != baseline {
			return true
		}
		// Skip mouse buttons and the reserved 0xff foreground mask.
		for vk := uintptr(7); vk <= 0xfe; vk++ {
			if !selected[vk] && pressed(vk) {
				return true
			}
		}
		return false
	}
}

func (*windowsPlatform) modifierSnapshot(modifier string) func() (bool, bool) {
	keys := windowsModifierKeys(map[string]string{"alt": "alt", "control": "ctrl", "meta": "super"}[modifier])
	if len(keys) == 0 {
		return nil
	}
	var selected [256]bool
	for _, key := range keys {
		selected[key] = true
	}
	winVCount := winVPressCount.Load()
	return func() (down, other bool) {
		for key := uintptr(7); key <= 0xfe; key++ {
			state, _, _ := getKeyState.Call(key)
			if state&0x8000 == 0 {
				continue
			}
			if selected[key] {
				down = true
			} else {
				other = true
			}
		}
		if modifier == "meta" {
			// The hook consumes V before Windows updates its key state.
			// Count it as a combination even if the tap falls between samples.
			count := winVPressCount.Load()
			other = other || count != winVCount
			winVCount = count
		}
		return
	}
}
