//go:build unic_split && !unic_helper && !windows

package main

import (
	"syscall"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

func execHelper(args, env []string) error {
	path, err := desktopprocess.Executable(desktopprocess.Helper)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{path, "--role", string(desktopprocess.Helper)}, args...), env)
}
