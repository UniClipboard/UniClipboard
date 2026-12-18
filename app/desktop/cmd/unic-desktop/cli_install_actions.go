//go:build !desktop_e2e && !unic_helper

package main

import (
	"context"
	"os"

	"github.com/uniclipboard/unic/app/desktop/internal/cliinstall"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
)

func bindCLIInstallActions(screen *desktopui.Desktop) {
	executable, _ := os.Executable()
	installer := cliinstall.New(executable)
	screen.SetCLIInstallActions(
		func(ctx context.Context) (cliinstall.Status, error) {
			if err := ctx.Err(); err != nil {
				return cliinstall.Status{}, err
			}
			return installer.Status()
		},
		func(ctx context.Context) (cliinstall.Status, error) {
			if err := ctx.Err(); err != nil {
				return cliinstall.Status{}, err
			}
			return installer.Install()
		},
		func(ctx context.Context) (cliinstall.Status, error) {
			if err := ctx.Err(); err != nil {
				return cliinstall.Status{}, err
			}
			return installer.Remove()
		},
	)
}
