//go:build windows

package luascripts

import (
	"debug/pe"
	"runtime"

	"golang.org/x/sys/windows"
)

func nativeHostArch() string {
	var processMachine, nativeMachine uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &processMachine, &nativeMachine); err == nil {
		switch nativeMachine {
		case pe.IMAGE_FILE_MACHINE_ARM64:
			return "arm64"
		case pe.IMAGE_FILE_MACHINE_AMD64:
			return "amd64"
		case pe.IMAGE_FILE_MACHINE_I386:
			return "386"
		}
	}
	return runtime.GOARCH
}
