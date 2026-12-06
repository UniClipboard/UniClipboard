//go:build ui_preview

package main

import (
	// Register mygo's Unix-socket automation plugin only in ui_preview builds.
	_ "github.com/egoist/mygo/plugins/automation"
)
