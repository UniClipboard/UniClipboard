// Package helper owns the resident Desktop role. Window roles run in the launcher.
package helper

import (
	"errors"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

var run = runTray

// Run starts the same resident session in the installed companion or development launcher.
func Run(background bool, mode string) error {
	settings, err := host.OpenSettings()
	if err != nil {
		return err
	}
	if mode != "" && mode != "normal" && mode != "lightweight" {
		return errors.New("mode must be normal or lightweight")
	}
	return host.RunRole(desktopprocess.Helper, func() error {
		return run(settings, background)
	})
}
