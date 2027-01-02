//go:build unix

package main

func nearbyKeyReady() bool { return sendKeyReady() }
