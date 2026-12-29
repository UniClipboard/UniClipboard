package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func sendKeyReady() bool {
	state, err := windows.WaitForSingleObject(windows.Handle(os.Stdin.Fd()), escapeWaitMS)
	return err == nil && state == windows.WAIT_OBJECT_0
}
