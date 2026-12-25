// Package servicelaunch holds process primitives shared by every launcher of unicd.
// It contains no launch policy: the desktop and the CLI decide when to start or stop.
package servicelaunch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/rogpeppe/go-internal/lockedfile"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// ErrBackgroundApproval needs explicit user action before another launch.
var ErrBackgroundApproval = errors.New("background service requires approval")

// DesktopDaemonLogEnv enables daemon-owned output capture for a Desktop launch.
const DesktopDaemonLogEnv = "UNIC_DESKTOP_DAEMON_LOG"

// ExitDesktopLogUnavailable reports that unicd could not start output capture.
const ExitDesktopLogUnavailable = 74

// Sibling resolves unicd from the installation of the running executable.
// It never searches PATH, so a tested pair of programs stays together.
func Sibling() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	executable, err = paths.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	name := "unicd"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(executable), name), nil
}

// CheckExecutable verifies that path is a launchable regular file.
func CheckExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("locate unicd beside this program: %w", err)
	}
	if info.IsDir() || (runtime.GOOS != "windows" && info.Mode()&0111 == 0) {
		return errors.New("unicd is not an executable file")
	}
	return nil
}

// Lock serializes service creation and retirement for one state directory.
// Hold it only for a transition, never for a whole command.
func Lock(dir string) (unlock func(), err error) {
	return lockedfile.MutexAt(filepath.Join(dir, "service-transition.lock")).Lock()
}

// Wait polls check every 50 milliseconds until it succeeds, fails or ctx ends.
func Wait(ctx context.Context, check func() (bool, error)) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if done, err := check(); done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// LockContext permits cancellation while another process owns the profile
// transition. A late acquisition after cancellation immediately releases it.
func LockContext(ctx context.Context, dir string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		unlock func()
		err    error
	}
	done := make(chan result)
	go func() {
		unlock, err := Lock(dir)
		select {
		case done <- result{unlock, err}:
		case <-ctx.Done():
			if unlock != nil {
				unlock()
			}
		}
	}()
	select {
	case r := <-done:
		return r.unlock, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
