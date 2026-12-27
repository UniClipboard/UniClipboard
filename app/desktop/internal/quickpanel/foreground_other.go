//go:build !windows

package quickpanel

func AllowForeground(int)             {}
func AllowHoldForeground(int, Target) {}
