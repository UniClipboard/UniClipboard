//go:build !linux

package helper

func prepareShortcutPortal() (bool, func()) { return false, nil }

func waylandDisplay() bool { return false }
