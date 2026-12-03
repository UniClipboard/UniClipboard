// Package cue implements the ephemeral Action Cue Floating Pill controller,
// BoardUI view, non-activating window host, and bounded host-open executor.
package cue

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/uniclipboard/unic/plugin"
)

var (
	openEffectMu sync.RWMutex
	openEffectFn func(target, value string) error
)

// SetOpenEffectForTest overrides the OS host-open executor in tests.
func SetOpenEffectForTest(fn func(target, value string) error) (restore func()) {
	openEffectMu.Lock()
	prev := openEffectFn
	openEffectFn = fn
	openEffectMu.Unlock()
	return func() {
		openEffectMu.Lock()
		openEffectFn = prev
		openEffectMu.Unlock()
	}
}

// ExecuteOpenEffect validates a resolved "open" ActionEffect (uri | file | reveal)
// and launches the appropriate OS handler in the current graphical session.
func ExecuteOpenEffect(target, value string) error {
	switch target {
	case plugin.OpenEffectTargetURI:
		if err := plugin.ValidateOpenURI(value); err != nil {
			return errors.New("unsupported or invalid URI")
		}
	case plugin.OpenEffectTargetFile:
		if err := plugin.ValidateOpenFilePath(value); err != nil {
			return errors.New("file cannot be opened directly")
		}
		value = filepath.Clean(value)
	case plugin.OpenEffectTargetReveal:
		if err := plugin.ValidateRevealPath(value); err != nil {
			return errors.New("path to reveal does not exist or is invalid")
		}
		value = filepath.Clean(value)
	default:
		return errors.New("unknown open effect target")
	}

	openEffectMu.RLock()
	custom := openEffectFn
	openEffectMu.RUnlock()
	if custom != nil {
		return custom(target, value)
	}

	var cmd *exec.Cmd
	switch target {
	case plugin.OpenEffectTargetURI:
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", value)
		case "windows":
			cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", value)
		default:
			cmd = exec.Command("xdg-open", value)
		}
	case plugin.OpenEffectTargetFile:
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", value)
		case "windows":
			cmd = exec.Command("rundll32", "shell32.dll,ShellExec_RunDLL", value)
		default:
			cmd = exec.Command("xdg-open", value)
		}
	case plugin.OpenEffectTargetReveal:
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", "-R", value)
		case "windows":
			cmd = exec.Command("explorer.exe", "/select,"+value)
		default:
			dir := value
			if err := plugin.ValidateOpenFilePath(value); err == nil {
				dir = filepath.Dir(value)
			}
			cmd = exec.Command("xdg-open", dir)
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
