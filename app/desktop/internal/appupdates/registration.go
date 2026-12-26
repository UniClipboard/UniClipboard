package appupdates

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The packager supplies this alongside the updater's production marker.
var production string

// CanRegister checks the same replacement boundary as the installer. A
// signed release in a read-only installation must not wake background updates.
func CanRegister() bool {
	if PublicKey == "" || (production != "1" && os.Getenv("MYGO_ENV") != "production") || os.Getenv("APPIMAGE") != "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, e := filepath.EvalSymlinks(exe); e == nil {
		exe = resolved
	}
	target := filepath.Dir(exe)
	if runtime.GOOS == "darwin" {
		target = filepath.Dir(filepath.Dir(target))
		if !strings.HasSuffix(target, ".app") {
			return false
		}
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".unic-update-")
	if err != nil {
		return false
	}
	return os.Remove(dir) == nil
}
