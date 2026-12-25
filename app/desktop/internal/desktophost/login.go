package desktophost

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
)

const LoginCommand = "--apply-desktop-login"

func LoginRegistration(dir string) *lifecycle.LoginRegistration {
	read, write := mygo.App.OpenAtLogin, mygo.App.SetOpenAtLogin
	// A private profile has no installation-wide login item. Isolate reads
	// as well as writes, including a retry of a disabled preference.
	if os.Getenv("UNIC_DESKTOP_PROFILE_KIND") != "default" {
		read = func() bool { return false }
		write = func(enabled bool) error {
			if enabled {
				return errors.New("login startup requires the default profile")
			}
			return nil
		}
	}
	return &lifecycle.LoginRegistration{Path: filepath.Join(dir, "desktop-login.json"), Enabled: read, SetEnabled: write}
}
