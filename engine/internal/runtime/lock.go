package runtime

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

var ErrLocked = errors.New("data directory is locked")

// Lock holds one profile or plugin directory until its final user stops.
// The OS releases a process lock on a crash.
type Lock struct{ f *os.File }

// LockProfile is the first mutating operation of startup. The caller must
// hold the lock while cleaning transient files and opening the database.
func LockProfile(dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errors.Join(ErrDirectory, err)
	}
	return Acquire(filepath.Join(dir, "unic.lock"))
}

// OpenProfileLock acquires the profile directory lock and returns a redacted fault error.
func OpenProfileLock(dir string) (*Lock, *fault.Error) {
	lock, err := LockProfile(dir)
	switch {
	case errors.Is(err, ErrDirectory):
		return nil, fault.New(api.CodeUnavailable, "cannot create the data directory")
	case errors.Is(err, ErrLocked):
		return nil, fault.New(api.CodeInUse, "the data directory is used by another instance")
	case err != nil:
		return nil, fault.New(api.CodeUnavailable, "cannot lock the data directory")
	}
	return lock, nil
}

var ErrDirectory = errors.New("cannot create the data directory")
