package main

import "golang.org/x/sys/windows"

func detachLoginConsole() {
	// Task Scheduler starts the console-subsystem binary directly.
	// The login service releases that console while it runs.
	_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
}
