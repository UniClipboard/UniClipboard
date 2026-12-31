//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func sendKeyReady() bool {
	fds := []unix.PollFd{{Fd: int32(os.Stdin.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, escapeWaitMS)
	return err == nil && n > 0 && fds[0].Revents&unix.POLLIN != 0
}
