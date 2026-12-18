//go:build !windows && !unic_helper

package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/egoist/mygo"
)

func (*desktopUpdateWindow) raise()                {}
func updateWindowMainFocused(string, *mygo.Window) {}
func raiseDesktopUpdateWindow(context.Context, string, json.RawMessage) error {
	return errors.ErrUnsupported
}
