// Package cue implements the ephemeral Action Cue Floating Pill controller,
// BoardUI view, non-activating window host, and bounded URL opener.
package cue

import (
	"errors"
	"os/exec"
	"runtime"
	"sync"

	"github.com/uniclipboard/unic/plugin"
)

var (
	openURLMu sync.RWMutex
	openURLFn func(string) error
)

// SetOpenURLForTest overrides the OS browser launcher in tests.
func SetOpenURLForTest(fn func(string) error) (restore func()) {
	openURLMu.Lock()
	prev := openURLFn
	openURLFn = fn
	openURLMu.Unlock()
	return func() {
		openURLMu.Lock()
		openURLFn = prev
		openURLMu.Unlock()
	}
}

// OpenExternalURL validates raw as a strict http(s):// URL and launches the OS
// default browser in the current graphical session.
func OpenExternalURL(raw string) error {
	if err := plugin.ValidateOpenURL(raw); err != nil {
		return errors.New("only valid http and https URLs are supported")
	}
	openURLMu.RLock()
	custom := openURLFn
	openURLMu.RUnlock()
	if custom != nil {
		return custom(raw)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", raw)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	return cmd.Start()
}
