//go:build !linux

package main

func prepareShortcutPortal() (bool, func()) { return false, nil }

func waylandDisplay() bool { return false }
