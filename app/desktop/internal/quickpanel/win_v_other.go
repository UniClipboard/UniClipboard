//go:build !windows

package quickpanel

import "errors"

func RegisterWinV(func()) (func(), error) {
	return nil, errors.New("Windows clipboard shortcut requires Windows")
}
