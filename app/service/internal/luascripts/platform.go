package luascripts

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
)

type startupCoder interface {
	StartupErrorCode() string
}

type platformMismatchError struct {
	id string
}

func (e platformMismatchError) Error() string {
	return fmt.Sprintf("plugin %s was installed for another platform", e.id)
}

func (platformMismatchError) StartupErrorCode() string { return "plugin_platform_mismatch" }

type pluginUnavailableError struct {
	id  string
	err error
}

func (e pluginUnavailableError) Error() string {
	if e.err != nil {
		return fmt.Sprintf("plugin %q is not usable: %v", e.id, e.err)
	}
	return fmt.Sprintf("plugin %q is not installed", e.id)
}

func (e pluginUnavailableError) Unwrap() error { return e.err }

func (e pluginUnavailableError) StartupErrorCode() string {
	var coded startupCoder
	if errors.As(e.err, &coded) {
		return coded.StartupErrorCode()
	}
	return "plugin_unavailable"
}

func sortedErrKeys(errs map[string]error) []string {
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// isPlatformCompatible reports whether a Go plugin built for pinGOOS/pinGOARCH
// can execute as a child process on a host running hostGOOS/hostGOARCH with
// underlying OS architecture nativeGOARCH.
func isPlatformCompatible(hostGOOS, hostGOARCH, nativeGOARCH, pinGOOS, pinGOARCH string) bool {
	if pinGOOS != hostGOOS {
		return false
	}
	if pinGOARCH == hostGOARCH {
		return true
	}
	// Windows on ARM64 natively executes both arm64 and amd64 child processes,
	// regardless of whether the host daemon itself is running as arm64 or under
	// x64 emulation.
	if hostGOOS == "windows" && nativeGOARCH == "arm64" && (pinGOARCH == "arm64" || pinGOARCH == "amd64") {
		return true
	}
	return false
}

func compatiblePlatform(pinGOOS, pinGOARCH string) bool {
	return isPlatformCompatible(runtime.GOOS, runtime.GOARCH, nativeHostArch(), pinGOOS, pinGOARCH)
}
