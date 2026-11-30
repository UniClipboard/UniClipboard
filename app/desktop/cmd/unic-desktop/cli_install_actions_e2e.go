//go:build desktop_e2e

package main

import "github.com/uniclipboard/unic/app/desktop/internal/desktopui"

// Keep desktop_e2e builds isolated from the user's real bin directory and PATH.
func bindCLIInstallActions(*desktopui.Desktop) {}
