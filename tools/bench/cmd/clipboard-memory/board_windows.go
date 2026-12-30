//go:build unic_e2e

package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/nativeboard"
)

// The process exits after one measurement. Its non-interactive window
// station has its own clipboard, separate from the logged-in desktop.
func call(d, n string, args ...uintptr) uintptr {
	r, _, e := windows.NewLazySystemDLL(d + ".dll").NewProc(n).Call(args...)
	if r == 0 {
		panic(fmt.Sprint(n, e))
	}
	return r
}
func u(n string, a ...uintptr) uintptr { return call("user32", n, a...) }
func k(n string, a ...uintptr) uintptr { return call("kernel32", n, a...) }
func str(s string) *uint16             { p, _ := windows.UTF16PtrFromString(s); return p }
func isolate(name string) {
	orig := u("GetProcessWindowStation")
	station := str(name)
	st := u("CreateWindowStationW", uintptr(unsafe.Pointer(station)), 0, 0xf037f, 0)
	u("SetProcessWindowStation", st)
	desktop := str("Default")
	d := u("CreateDesktopW", uintptr(unsafe.Pointer(desktop)), 0, 0, 0, 0xf01ff, 0)
	u("SetThreadDesktop", d)
	runtime.KeepAlive(station)
	runtime.KeepAlive(desktop)
	if st == orig || u("GetProcessWindowStation") != st {
		panic("isolation")
	}
}
func driverBoard() (*nativeboard.Board, []string, func(), error) {
	name := fmt.Sprint("org.uniclipboard.e2e.memory.", os.Getpid())
	isolate(name)
	return new(nativeboard.Board), []string{"UNIC_E2E_MEMORY_STATION=" + name}, func() {}, nil
}
func ownerWindow() uintptr {
	class := str("STATIC")
	hw := u("CreateWindowExW", 0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	runtime.KeepAlive(class)
	return hw
}

// The driver runs on one locked OS thread. Supply a real owner window and
// prepare the registered PNG before taking the clipboard lock. This models
// an external copying application independently of the service's writer.
var owner uintptr

func copyPNG(_ *nativeboard.Board, data []byte) error {
	if owner == 0 {
		owner = ownerWindow()
	}
	format := str("PNG")
	id := u("RegisterClipboardFormatW", uintptr(unsafe.Pointer(format)))
	runtime.KeepAlive(format)
	mem := k("GlobalAlloc", 2, uintptr(len(data)))
	dst := k("GlobalLock", mem)
	_, _, _ = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory").Call(dst, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalUnlock").Call(mem)
	u("OpenClipboard", owner)
	defer u("CloseClipboard")
	u("EmptyClipboard")
	u("SetClipboardData", id, mem)
	return nil
}

func prepare() (captureFixture, error) {
	isolate(fmt.Sprint("clipbench", os.Getpid()))
	hw := ownerWindow()
	w, h := 5120, 2880
	size := 40 + w*h*3
	mem := k("GlobalAlloc", 2, uintptr(size))
	p := k("GlobalLock", mem)
	b := make([]byte, size)
	for i, v := range []int{40, w, h, 1 + 24<<16, 0, size - 40} {
		binary.LittleEndian.PutUint32(b[4*i:], uint32(v))
	}
	for i := 40; i < size; i++ {
		b[i] = byte(i/31 + i/8192)
	}
	_, _, _ = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory").Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(size))
	_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalUnlock").Call(mem)
	u("OpenClipboard", hw)
	u("EmptyClipboard")
	u("SetClipboardData", 8, mem)
	u("CloseClipboard")

	digest, _ := hex.DecodeString("837e4249715bb0fc1cdd4462f2cd6d95e710f79c0e25f507a30496690c210bc2")
	return captureFixture{new(nativeboard.Board), w, h, [32]byte(digest), func() {}}, nil
}
