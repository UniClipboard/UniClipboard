//go:build unic_e2e

package main

import (
	"errors"
	"os"
	"os/exec"

	"github.com/uniclipboard/unic/internal/nativeboard"
)

func privateBoard() (*nativeboard.Board, func(), error) {
	// Never accept the parent desktop. The runner starts a disposable X server.
	if os.Getenv("UNIC_MEMORY_XVFB") != "1" || os.Getenv("DISPLAY") == "" || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_RUNTIME_DIR") != "" {
		return nil, nil, errors.New("private X server required")
	}
	if _, err := exec.LookPath("Xvfb"); err != nil {
		return nil, nil, err
	}
	b, err := nativeboard.New()
	return b, func() {}, err
}

func driverBoard() (*nativeboard.Board, []string, func(), error) {
	b, cleanup, err := privateBoard()
	return b, []string{"DISPLAY=" + os.Getenv("DISPLAY"), "XAUTHORITY=" + os.Getenv("XAUTHORITY"), "WAYLAND_DISPLAY=", "XDG_RUNTIME_DIR="}, cleanup, err
}
