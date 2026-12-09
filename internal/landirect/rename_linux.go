package landirect

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func renameNoReplace(src *os.Root, from string, dst *os.Root, to string) error {
	srcDir, err := src.Open(".")
	if err != nil {
		return ErrUnavailable
	}
	defer func() { _ = srcDir.Close() }()
	dstDir, err := dst.Open(".")
	if err != nil {
		return ErrUnavailable
	}
	defer func() { _ = dstDir.Close() }()
	err = unix.Renameat2(int(srcDir.Fd()), from, int(dstDir.Fd()), to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EEXIST) {
		return os.ErrExist
	}
	return err
}
