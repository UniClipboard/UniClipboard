//go:build !darwin && !windows

package main

import "os"

func desktopUpdateAllowed() bool { return true }

func desktopUpdateCanPresent() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}
