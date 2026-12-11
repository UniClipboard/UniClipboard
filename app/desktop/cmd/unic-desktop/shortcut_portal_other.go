//go:build !linux

package main

func prepareShortcutPortal() (bool, func()) { return false, nil }
