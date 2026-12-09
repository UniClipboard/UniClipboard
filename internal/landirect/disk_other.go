//go:build !linux && !darwin && !windows

package landirect

import "os"

func freeBytes(*os.Root) (uint64, error) { return 0, ErrUnavailable }

func diskWriteError(error) error { return ErrUnavailable }

func renameNoReplace(*os.Root, string, *os.Root, string) error { return ErrUnavailable }
