package main

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func setTrayProcessName() {
	name := [12]byte{'u', 'n', 'i', 'c', '-', 'h', 'e', 'l', 'p', 'e', 'r', 0}
	_ = unix.Prctl(unix.PR_SET_NAME, uintptr(unsafe.Pointer(&name[0])), 0, 0, 0)
	runtime.KeepAlive(name)
}
