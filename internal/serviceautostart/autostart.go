// Package serviceautostart manages the per-user login entry for unicd.
package serviceautostart

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Registration describes the operating-system entry for a state directory.
type Registration struct {
	Registered bool   `json:"registered"`
	Enabled    bool   `json:"enabled"`
	Target     string `json:"target,omitempty"`
}

func label(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return fmt.Sprintf("app.uniclipboard.unicd.%x", sum[:12])
}

// The process acceptance fixture switches only the OS registration boundary.
var manager = struct {
	install   func(context.Context, string, string) error
	inspect   func(context.Context, string) (Registration, error)
	uninstall func(context.Context, string) error
	disable   func(context.Context, string) error
}{install, inspect, uninstall, disable}

// Install registers the selected installation for a future login.
func Install(ctx context.Context, dir, target string) (Registration, error) {
	previous, err := Inspect(ctx, dir)
	if err != nil {
		return Registration{}, err
	}
	if err := manager.install(ctx, dir, target); err != nil {
		return Registration{}, err
	}
	reg, err := Inspect(ctx, dir)
	if err == nil && (!reg.Enabled || reg.Target != target) {
		err = errors.New("the operating system did not enable the requested unicd login entry")
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if !previous.Registered {
			return reg, errors.Join(err, manager.uninstall(cleanup, dir))
		}
		if restoreErr := manager.install(cleanup, dir, previous.Target); restoreErr != nil {
			return reg, errors.Join(err, fmt.Errorf("restore the previous login entry: %w", restoreErr))
		}
		if !previous.Enabled {
			err = errors.Join(err, manager.disable(cleanup, dir))
		}
	}
	return reg, err
}

// Inspect reads the actual operating-system entry without starting a service.
func Inspect(ctx context.Context, dir string) (Registration, error) {
	return manager.inspect(ctx, dir)
}

// Uninstall removes this directory's login entry.
func Uninstall(ctx context.Context, dir string) error {
	return manager.uninstall(ctx, dir)
}

const reuseFile = "unicd-login-instance"

// RecordReuse acknowledges that the login entry found this Desktop-owned
// generation. Callers serialize this receipt with Desktop exit.
func RecordReuse(dir, instanceID string) error {
	return writeEntry(filepath.Join(dir, reuseFile), []byte(instanceID))
}

// Reused reports whether the login entry acknowledged this exact generation.
func Reused(dir, instanceID string) bool {
	raw, err := readEntry(filepath.Join(dir, reuseFile))
	return err == nil && string(raw) == instanceID
}

// readEntry only reads a regular file at the exact owned path.
func readEntry(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the login entry path is not a regular file")
	}
	return os.ReadFile(path)
}

// command reports OS-command failures without copying untrusted output to logs.
func command(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	output, err := cmd.Output()
	if err != nil {
		return output, fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return output, nil
}

func writeEntry(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".unicd-login-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
