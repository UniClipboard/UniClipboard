//go:build !desktop_e2e

package main

import (
	"context"
	"os"

	"github.com/uniclipboard/unic/app/desktop/internal/cliinstall"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/commands"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
)

func bindCLIInstallActions(screen *desktopui.Desktop) {
	executable, _ := os.Executable()
	installer := cliinstall.New(executable)
	bind := func(action func() (commands.Status, error)) commands.Action {
		return func(ctx context.Context) (commands.Status, error) {
			if err := ctx.Err(); err != nil {
				return commands.Status{}, err
			}
			return action()
		}
	}
	screen.SetCLIInstallActions(bind(installer.Status), bind(installer.Install), bind(installer.Remove))
}
