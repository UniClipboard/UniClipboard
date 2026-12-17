//go:build !unic_helper

package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

func bindStorageActions(screen *desktopui.Desktop, window *mygo.Window, dir string) {
	screen.SetStorageDirectoryOpener(func() error {
		if !filepath.IsAbs(dir) {
			return errors.New("data directory is unavailable")
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return errors.New("data directory is unavailable")
		}
		return mygo.Shell.OpenPath(dir)
	})
	screen.SetReceiveDirectoryPicker(func(title, start string) (string, error) {
		selected, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: title, DefaultPath: start, Directory: true, CreateDirectories: true,
		})
		if err != nil || len(selected) == 0 {
			return "", err
		}
		if _, _, err := paths.ResolveReceiveDirectory(selected[0], dir); err != nil {
			return "", err
		}
		return filepath.Clean(selected[0]), nil
	})
}
