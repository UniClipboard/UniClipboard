package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func desktopUpdateAllowed() bool { return true }

func desktopUpdateCanPresent() bool {
	var session uint32
	return windows.ProcessIdToSessionId(uint32(os.Getpid()), &session) == nil && session != 0
}
