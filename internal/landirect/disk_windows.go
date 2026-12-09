package landirect

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func freeBytes(root *os.Root) (uint64, error) {
	dir, err := windows.UTF16PtrFromString(root.Name())
	if err != nil {
		return 0, ErrUnavailable
	}
	var bytes uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &bytes, nil, nil); err != nil {
		return 0, ErrUnavailable
	}
	return bytes, nil
}

func diskWriteError(err error) error {
	if errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) {
		return ErrDiskFull
	}
	return ErrUnavailable
}

func renameNoReplace(src *os.Root, from string, dst *os.Root, to string) error {
	for _, root := range []*os.Root{src, dst} {
		opened, err := root.Stat(".")
		if err != nil {
			return ErrUnavailable
		}
		original, err := os.Lstat(root.Name())
		if err != nil || !os.SameFile(opened, original) {
			return ErrUnavailable
		}
	}
	old, err := windows.UTF16PtrFromString(filepath.Join(src.Name(), from))
	if err != nil {
		return ErrUnavailable
	}
	newName, err := windows.UTF16PtrFromString(filepath.Join(dst.Name(), to))
	if err != nil {
		return ErrUnavailable
	}
	err = windows.MoveFile(old, newName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return os.ErrExist
	}
	return err
}
