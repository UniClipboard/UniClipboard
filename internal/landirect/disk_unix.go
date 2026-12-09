//go:build linux || darwin

package landirect

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func freeBytes(root *os.Root) (uint64, error) {
	handle, err := root.Open(".")
	if err != nil {
		return 0, ErrUnavailable
	}
	defer func() { _ = handle.Close() }()
	var stat unix.Statfs_t
	if err := unix.Fstatfs(int(handle.Fd()), &stat); err != nil || stat.Bsize <= 0 {
		return 0, ErrUnavailable
	}
	blocks, blockSize := stat.Bavail, uint64(stat.Bsize)
	maxBytes := ^uint64(0)
	if blocks > maxBytes/blockSize {
		return maxBytes, nil
	}
	return blocks * blockSize, nil
}

func diskWriteError(err error) error {
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return ErrDiskFull
	}
	return ErrUnavailable
}
