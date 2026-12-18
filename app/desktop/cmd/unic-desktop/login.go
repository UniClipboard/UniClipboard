package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
)

const loginCommand = "--apply-desktop-login"

func desktopLoginRegistration(dir string) *lifecycle.LoginRegistration {
	return &lifecycle.LoginRegistration{Path: filepath.Join(dir, "desktop-login.json"), Enabled: mygo.App.OpenAtLogin, SetEnabled: func(enabled bool) error {
		if enabled && os.Getenv("UNIC_DESKTOP_PROFILE_KIND") != "default" {
			return errors.New("login startup requires the default profile")
		}
		return mygo.App.SetOpenAtLogin(enabled)
	}}
}
