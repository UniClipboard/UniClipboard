//go:build unix

package main

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// The prompt exclusively owns stdin in raw mode. Drain only readable
// input, without waiting for a keystroke on the new approval screen.
func flushNearbyInput() error {
	fd := int(os.Stdin.Fd())
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	var buf [512]byte
	for range 128 {
		n, err := unix.Poll(fds, 0)
		if err != nil || n == 0 {
			return err
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return io.EOF
		}
		n, err = unix.Read(fd, buf[:])
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
	}
	return io.ErrNoProgress
}

func nearbyKeyReady() bool { return sendKeyReady() }
