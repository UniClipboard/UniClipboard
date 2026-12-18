//go:build !darwin

package helper

import "context"

func watchSystemWake(context.Context, string) func() { return func() {} }
