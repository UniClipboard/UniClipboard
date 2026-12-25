//go:build !windows

package quickpanel

import "errors"

func RegisterWinV(func(func()), func(), func()) (func(), error) {
	return nil, errors.New("clipboard shortcut requires Windows")
}

func RefreshWinV() error {
	return errors.New("clipboard shortcut requires Windows")
}
