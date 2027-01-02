package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	consoleDLL       = windows.NewLazySystemDLL("kernel32.dll")
	peekConsoleInput = consoleDLL.NewProc("PeekConsoleInputW")
	readConsoleInput = consoleDLL.NewProc("ReadConsoleInputW")
)

func flushNearbyInput() error {
	return windows.FlushConsoleInputBuffer(windows.Handle(os.Stdin.Fd()))
}

// Console handles also signal on key releases, resize and focus changes.
// ReadConsole would block on those events and suspend discovery until the
// next keystroke. Leave character input for the shared terminal reader.
func nearbyKeyReady() bool {
	if !sendKeyReady() {
		return false
	}
	// Win32 INPUT_RECORD with the KEY_EVENT_RECORD union member.
	var event struct {
		kind                     uint16
		_                        uint16
		down                     int32
		repeat, code, scan, char uint16
		control                  uint32
	}
	var count uint32
	h := os.Stdin.Fd()
	ok, _, _ := peekConsoleInput.Call(h, uintptr(unsafe.Pointer(&event)), 1, uintptr(unsafe.Pointer(&count)))
	if ok == 0 || count == 0 {
		return false
	}
	if event.kind == 1 && event.down != 0 && event.char != 0 {
		return true
	}
	_, _, _ = readConsoleInput.Call(h, uintptr(unsafe.Pointer(&event)), 1, uintptr(unsafe.Pointer(&count)))
	return false
}
