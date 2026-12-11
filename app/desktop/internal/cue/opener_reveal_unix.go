//go:build !windows

package cue

import (
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/uniclipboard/unic/internal/quickopen"
)

func revealCommand(path string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", path)
	}
	dir := path
	if err := quickopen.ValidateFilePath(path); err == nil {
		dir = filepath.Dir(path)
	}
	return exec.Command("xdg-open", dir)
}
