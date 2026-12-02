// Package appupdates connects the desktop installer to its update source.
package appupdates

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/desktopupdate"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// PublicKey is supplied by the production packager. Development builds disable updates.
var PublicKey string

const FeedBase = desktopupdate.FeedBase

type Source = desktopupdate.Source

// Owner identifies installations whose files stay under their package manager.
// It returns an empty string if ownership cannot be determined.
func Owner(ctx context.Context, executable string) string {
	real, e := paths.EvalSymlinks(executable)
	if e == nil {
		executable = real
	}
	dir := filepath.Dir(executable)
	if os.Getenv("SNAP") != "" {
		return "Snap"
	}
	if os.Getenv("FLATPAK_ID") != "" {
		return "Flatpak"
	}
	if os.Getenv("APPIMAGE") != "" {
		return "AppImage"
	}
	if b, e := os.ReadFile(filepath.Join(dir, "update-owner")); e == nil {
		v := strings.TrimSpace(string(b))
		if v != "" && v != "direct" {
			return v
		}
	}
	if _, e := os.Stat(filepath.Join(dir, "portable.dat")); e == nil {
		return "portable archive"
	}
	if _, e := os.Stat(filepath.Join(dir, "install.json")); e == nil {
		return "Scoop"
	}
	if runtime.GOOS == "linux" && (strings.HasPrefix(executable, "/usr/") || strings.HasPrefix(executable, "/nix/store/") || strings.HasPrefix(executable, "/snap/")) {
		return "system package manager"
	}
	if runtime.GOOS == "darwin" {
		return homebrewOwner(ctx, filepath.Dir(filepath.Dir(dir)))
	}
	return "direct"
}

func homebrewOwner(ctx context.Context, bundle string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if path, err := exec.LookPath("brew"); err == nil {
		return probeHomebrew(ctx, path, bundle)
	} else if !errors.Is(err, exec.ErrNotFound) {
		return ""
	}

	// Finder starts with a system PATH that often omits Homebrew. When both
	// standard installations exist, either can own the bundle.
	owner := "direct"
	for _, path := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				owner = ""
			}
			continue
		}
		switch probeHomebrew(ctx, path, bundle) {
		case "Homebrew":
			return "Homebrew"
		case "":
			owner = ""
		}
	}
	return owner
}

func probeHomebrew(ctx context.Context, path, bundle string) string {
	cmd := exec.CommandContext(ctx, path, "list", "--cask", "uniclipboard")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_COLOR=1")
	cmd.WaitDelay = 100 * time.Millisecond
	output, err := cmd.Output()
	if ctx.Err() != nil {
		return ""
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			for _, line := range strings.Split(string(exit.Stderr), "\n") {
				switch strings.TrimSpace(line) {
				case "Error: Cask 'uniclipboard' is not installed.",
					"Error: Cask 'uniclipboard' is unavailable: No Cask with this name exists.":
					return "direct"
				}
			}
		}
		return ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		listed := strings.TrimSpace(strings.SplitN(line, " (", 2)[0])
		if resolved, err := filepath.EvalSymlinks(listed); err == nil {
			listed = resolved
		}
		relative, err := filepath.Rel(bundle, listed)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "Homebrew"
		}
	}
	return "direct"
}
