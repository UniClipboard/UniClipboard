//go:build !windows

package host

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func systemDownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errDownloadsUnavailable
	}
	dir := filepath.Join(home, "Downloads")
	if runtime.GOOS != "linux" {
		return dir, nil
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", errDownloadsUnavailable
	}
	f, err := os.Open(filepath.Join(configDir, "user-dirs.dirs"))
	if errors.Is(err, os.ErrNotExist) {
		return dir, nil
	}
	if err != nil {
		return "", errDownloadsUnavailable
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		value, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), `XDG_DOWNLOAD_DIR="`)
		if !ok {
			continue
		}
		value, ok = strings.CutSuffix(value, `"`)
		if !ok {
			return "", errDownloadsUnavailable
		}
		// XDG uses $HOME/relative or an absolute path. A value equal to
		// $HOME disables the directory. Decode the value without running a shell.
		if rel, ok := strings.CutPrefix(value, "$HOME/"); ok {
			value = filepath.Join(home, rel)
		}
		value = filepath.Clean(strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`, "\\`", "`").Replace(value))
		if !filepath.IsAbs(value) || value == filepath.Clean(home) {
			return "", errDownloadsUnavailable
		}
		return value, nil
	}
	if scanner.Err() != nil {
		return "", errDownloadsUnavailable
	}
	return dir, nil
}
