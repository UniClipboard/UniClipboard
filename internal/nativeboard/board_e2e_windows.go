//go:build unic_e2e

package nativeboard

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.design/x/clipboard"
	"golang.org/x/sys/windows"
)

// NamedForE2E attaches a dedicated fixture process to a noninteractive
// station. The station and desktop handles live until that process exits.
func NamedForE2E(name string) (*Board, error) {
	if !strings.HasPrefix(name, "org.uniclipboard.e2e.") || strings.ContainsAny(name, "\\/") {
		return nil, errors.New("invalid station name")
	}
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dll := windows.NewLazySystemDLL("user32.dll")
	station, _, err := dll.NewProc("OpenWindowStationW").Call(uintptr(unsafe.Pointer(n)), 0, 0xf037f)
	if station == 0 {
		return nil, err
	}
	var flags [3]uint32
	var needed uint32
	ok, _, _ := dll.NewProc("GetUserObjectInformationW").Call(station, 1, uintptr(unsafe.Pointer(&flags[0])), unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 || flags[2]&1 != 0 {
		return nil, errors.New("private station required")
	}
	if ok, _, e := dll.NewProc("SetProcessWindowStation").Call(station); ok == 0 {
		return nil, e
	}
	d, _ := windows.UTF16PtrFromString("Default")
	desktop, _, err := dll.NewProc("OpenDesktopW").Call(uintptr(unsafe.Pointer(d)), 0, 0, 0xf01ff)
	if desktop == 0 {
		return nil, err
	}
	if ok, _, e := dll.NewProc("SetThreadDesktop").Call(desktop); ok == 0 {
		return nil, e
	}
	if err := clipboard.Init(); err != nil {
		return nil, err
	}
	return &Board{verifiedImageRead: true}, nil
}
