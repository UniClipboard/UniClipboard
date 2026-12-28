package cloud

import (
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// Host delivers completions to the serial owner. Only OpenBrowser runs on
// a worker. Edit uses the window settings writer.
type Host struct {
	Edit        func(model.Edit)
	Post        func(func())
	OpenBrowser func(string) error
}

type Operation uint8

const (
	Idle Operation = iota
	Login
	Provision
	Logout
)
