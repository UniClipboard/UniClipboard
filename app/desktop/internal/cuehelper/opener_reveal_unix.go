//go:build !windows

package cuehelper

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func reveal(path string) error {
	return startOpenCommand(revealCommand(path))
}

func revealCommand(path string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", path)
	}
	dir := filepath.Dir(path)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		dir = path + string(os.PathSeparator)
	}
	return exec.Command("xdg-open", dir)
}
