package runtime

import (
	"errors"
	"os"
	"path/filepath"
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

var ErrDirectory = errors.New("cannot create the data directory")
