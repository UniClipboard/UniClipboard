//go:build unic_split

package main

import (
	"os"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
)

func enterHelper(background bool, mode string) error {
	args := []string{"--mode", mode}
	if background {
		args = append(args, "--background")
	}
	return execHelper(args, host.HelperEnvironment(os.Environ()))
}
