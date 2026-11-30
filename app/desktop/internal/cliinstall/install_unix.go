//go:build !windows

package cliinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

const executableSuffix = ""

func bundleDir(executable string) string { return filepath.Dir(executable) }

func userBin() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("user home is not an absolute path")
	}
	return filepath.Join(home, ".local", "bin"), nil
}

func commandEntries(cli string) []entry {
	return []entry{{name: "unic", target: cli}, {name: "uniclip", target: cli}}
}

func commandNames() []string { return []string{"unic", "uniclip"} }

func extraSearchDirs() []string {
	dirs := []string{"/usr/local/bin", "/usr/bin", "/bin"}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin")
	}
	return dirs
}

func samePath(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

func fileIdentity(path string) (string, error) {
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", info.Ino, info.Ctim.Sec, info.Ctim.Nsec), nil
}

func createDirectoryLink(target, path string) error { return os.Symlink(target, path) }

func configurePath(string, bool) error { return nil }

func pathReady(string) (bool, error) { return true, nil }
