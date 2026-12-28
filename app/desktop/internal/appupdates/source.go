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

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// PublicKey is supplied by the production packager. Development builds disable updates.
var PublicKey string

const FeedBase = desktopupdate.FeedBase

const PortableOwner = port.PortableOwner

type Source = desktopupdate.Source

// SelfManaged reports whether the installation allows the native updater to replace its files.
func SelfManaged(owner string) bool {
	return owner == "direct" || (runtime.GOOS == "windows" && owner == PortableOwner)
}

// Owner identifies installations whose files stay under their package manager.
// It returns an empty string if ownership cannot be determined.
func Owner(ctx context.Context, executable string) string {
	resolved, e := paths.EvalSymlinks(executable)
	if e == nil {
		executable = resolved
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
	if b, err := os.ReadFile(filepath.Join(dir, "update-owner")); err == nil {
		v := strings.TrimSpace(string(b))
		if v != "" && v != "direct" {
			return v
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	// Scoop extracts the portable ZIP and adds its own ownership marker.
	if _, err := os.Lstat(filepath.Join(dir, "install.json")); err == nil {
		return "Scoop"
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if info, err := os.Lstat(filepath.Join(dir, "portable.dat")); err == nil {
		if info.Mode().IsRegular() {
			return PortableOwner
		}
		return ""
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if runtime.GOOS == "linux" && (strings.HasPrefix(executable, "/usr/") || strings.HasPrefix(executable, "/nix/store/") || strings.HasPrefix(executable, "/snap/")) {
		return "system package manager"
	}
	if runtime.GOOS == "darwin" {
		return homebrewOwner(ctx, filepath.Dir(filepath.Dir(dir)))
	}
	return "direct"
}

type homebrewPrefix struct {
	caskroom string
	brewPath string
}

const homebrewCaskToken = "uniclipboard"

func homebrewOwner(ctx context.Context, bundle string) string {
	prefixes, ok := discoverHomebrewPrefixes()
	if !ok {
		return ""
	}
	return homebrewOwnerWith(ctx, bundle, prefixes)
}

func discoverHomebrewPrefixes() ([]homebrewPrefix, bool) {
	var raw []homebrewPrefix
	lookedBrew, lookErr := exec.LookPath("brew")
	if lookErr != nil && !errors.Is(lookErr, exec.ErrNotFound) {
		return nil, false
	}

	if envCaskroom := strings.TrimSpace(os.Getenv("HOMEBREW_CASKROOM")); envCaskroom != "" {
		raw = append(raw, homebrewPrefix{caskroom: envCaskroom, brewPath: lookedBrew})
	}
	if envPrefix := strings.TrimSpace(os.Getenv("HOMEBREW_PREFIX")); envPrefix != "" {
		raw = append(raw, homebrewPrefix{
			caskroom: filepath.Join(envPrefix, "Caskroom"),
			brewPath: filepath.Join(envPrefix, "bin", "brew"),
		})
	}
	if lookErr == nil {
		raw = append(raw, homebrewPrefix{
			caskroom: filepath.Join(filepath.Dir(filepath.Dir(lookedBrew)), "Caskroom"),
			brewPath: lookedBrew,
		})
		if realBrew, err := paths.EvalSymlinks(lookedBrew); err == nil && realBrew != lookedBrew {
			raw = append(raw, homebrewPrefix{
				caskroom: filepath.Join(filepath.Dir(filepath.Dir(realBrew)), "Caskroom"),
				brewPath: realBrew,
			})
		}
	}

	// Finder starts with a system PATH that often omits Homebrew. When both
	// standard installations exist, either can own the bundle.
	raw = append(raw,
		homebrewPrefix{caskroom: "/opt/homebrew/Caskroom", brewPath: "/opt/homebrew/bin/brew"},
		homebrewPrefix{caskroom: "/usr/local/Caskroom", brewPath: "/usr/local/bin/brew"},
	)

	seen := make(map[string]int, len(raw))
	prefixes := make([]homebrewPrefix, 0, len(raw))
	for _, p := range raw {
		cleaned := filepath.Clean(p.caskroom)
		if idx, exists := seen[cleaned]; exists {
			if prefixes[idx].brewPath == "" && p.brewPath != "" {
				prefixes[idx].brewPath = p.brewPath
			}
			continue
		}
		seen[cleaned] = len(prefixes)
		prefixes = append(prefixes, homebrewPrefix{caskroom: cleaned, brewPath: p.brewPath})
	}
	return prefixes, true
}

func homebrewOwnerWith(ctx context.Context, bundle string, prefixes []homebrewPrefix) string {
	owner := "direct"
	for _, p := range prefixes {
		caskDir := filepath.Join(p.caskroom, homebrewCaskToken)
		info, err := os.Stat(caskDir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				owner = ""
			}
			continue
		}
		if !info.IsDir() {
			continue
		}
		owned, err := caskDirOwnsBundle(caskDir, bundle)
		if owned {
			return "Homebrew"
		}
		if err != nil {
			owner = ""
		}
		if p.brewPath == "" {
			continue
		}
		if _, err := os.Stat(p.brewPath); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				owner = ""
			}
			continue
		}
		switch probeHomebrew(ctx, p.brewPath, bundle) {
		case "Homebrew":
			return "Homebrew"
		case "":
			owner = ""
		}
	}
	return owner
}

func caskDirOwnsBundle(caskDir, bundle string) (bool, error) {
	entries, err := os.ReadDir(caskDir)
	if err != nil {
		return false, err
	}
	var readErr error
	for _, entry := range entries {
		if entry.Name() == ".metadata" || !entry.IsDir() {
			continue
		}
		owned, err := caskVersionOwnsBundle(filepath.Join(caskDir, entry.Name()), bundle, 0)
		if owned {
			return true, nil
		}
		if err != nil && readErr == nil {
			readErr = err
		}
	}
	return false, readErr
}

func caskVersionOwnsBundle(dir, bundle string, depth int) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	var readErr error
	for _, entry := range entries {
		child := filepath.Join(dir, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 {
			if resolved, err := paths.EvalSymlinks(child); err == nil && bundleContains(bundle, resolved) {
				return true, nil
			}
			continue
		}
		if !entry.IsDir() {
			continue
		}
		if resolved, err := paths.EvalSymlinks(child); err == nil && bundleContains(bundle, resolved) {
			return true, nil
		}
		if depth < 1 && !strings.HasSuffix(entry.Name(), ".app") {
			owned, err := caskVersionOwnsBundle(child, bundle, depth+1)
			if owned {
				return true, nil
			}
			if err != nil && readErr == nil {
				readErr = err
			}
		}
	}
	return false, readErr
}

func bundleContains(bundle, listed string) bool {
	if resolved, err := paths.EvalSymlinks(listed); err == nil {
		listed = resolved
	}
	relative, err := filepath.Rel(bundle, listed)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func probeHomebrew(ctx context.Context, path, bundle string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "list", "--cask", homebrewCaskToken)
	cmd.Env = append(cmd.Environ(),
		"LC_ALL=C",
		"HOMEBREW_NO_AUTO_UPDATE=1",
		"HOMEBREW_NO_COLOR=1",
		"HOMEBREW_NO_INSTALL_FROM_API=1",
	)
	cmd.WaitDelay = 100 * time.Millisecond
	output, err := cmd.Output()
	if probeCtx.Err() != nil {
		return ""
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			for line := range strings.SplitSeq(string(exit.Stderr), "\n") {
				switch strings.TrimSpace(line) {
				case "Error: Cask 'uniclipboard' is not installed.",
					"Error: Cask 'uniclipboard' is unavailable: No Cask with this name exists.":
					return "direct"
				}
			}
		}
		return ""
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		listed := strings.TrimSpace(strings.SplitN(line, " (", 2)[0])
		if listed == "" {
			continue
		}
		if bundleContains(bundle, listed) {
			return "Homebrew"
		}
	}
	return "direct"
}
