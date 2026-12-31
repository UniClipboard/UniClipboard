//go:build !windows

package windowchrome

import "github.com/egoist/mygo"

func configureWindowsFramelessWindow(*mygo.Window, mygo.WindowOptions) {}

func bindPanelMaterial(*mygo.Window, mygo.Vibrancy, bool) {}
