//go:build unic_split && !unic_helper

package main

import "os"

func init() {
	prepareHelperEnvironment = helperEnvironment
	enterDedicatedHelper = func(background bool, mode string) error {
		args := []string{"--mode", mode}
		if background {
			args = append(args, "--background")
		}
		return execHelper(args, helperEnvironment(os.Environ()))
	}
}
