//go:build desktop_e2e && !unic_helper

package main

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
)

func init() {
	if os.Getenv("UNIC_DESKTOP_E2E_ACCESSIBILITY_DENIED") != "1" {
		setupAccessibilityCheck = func() bool { return true }
	}
	if size := os.Getenv("UNIC_DESKTOP_E2E_WINDOW"); size != "" {
		var width, height int
		if _, err := fmt.Sscanf(size, "%dx%d", &width, &height); err != nil || width < 600 || height < 480 {
			panic("invalid E2E window geometry")
		}
		mygo.Theme.SetSource(mygo.ThemeSource(os.Getenv("UNIC_DESKTOP_E2E_THEME")))
		desktopWindowWidth, desktopWindowHeight = width, height
	}
}
