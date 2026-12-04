// Package quickopen provides host-owned Quick Open target constants and
// security validation helpers (URI scheme allowlist, path existence, and
// executable/script file extension blocking). These belong strictly to the
// host and are never exposed as plugin Action targets.
package quickopen

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

// Target values returned in resolved host-open intents.
const (
	TargetURI    = "uri"    // validated URI to open with OS handler
	TargetFile   = "file"   // validated existing safe regular file to open with OS default app
	TargetReveal = "reveal" // validated existing file or directory path to reveal in file manager
)

// ErrInvalidTarget reports a rejected URI, path, or blocked file type.
var ErrInvalidTarget = errors.New("invalid or disallowed quick open target")

var allowedAppURISchemes = []string{
	"vscode", "vscode-insiders", "cursor", "obsidian", "notion", "figma",
	"linear", "slack", "discord", "tg", "zoommtg", "raycast", "iterm2",
	"warp", "zed", "weixin",
}

// AllowedAppURIScheme reports whether scheme is a recognized safe desktop app deep-link scheme.
func AllowedAppURIScheme(scheme string) bool {
	return slices.Contains(allowedAppURISchemes, strings.ToLower(scheme))
}

// ValidateURI checks that raw is a non-empty, valid UTF-8 URI within
// plugin.MaxOpenValueBytes without control characters or whitespace, using
// http(s), mailto, or an allowlisted app deep-link scheme.
func ValidateURI(raw string) error {
	if err := plugin.ValidatePluginOpenURL(raw); err == nil {
		return nil
	}
	if raw == "" || len(raw) > plugin.MaxOpenValueBytes || !utf8.ValidString(raw) {
		return ErrInvalidTarget
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return ErrInvalidTarget
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrInvalidTarget
	}
	if AllowedAppURIScheme(strings.ToLower(u.Scheme)) {
		if u.Host == "" && u.Opaque == "" && strings.TrimLeft(u.Path, "/") == "" {
			return ErrInvalidTarget
		}
		return nil
	}
	return ErrInvalidTarget
}

var blockedOpenFileExts = map[string]struct{}{
	".exe": {}, ".msi": {}, ".msix": {}, ".bat": {}, ".cmd": {}, ".com": {},
	".ps1": {}, ".vbs": {}, ".vbe": {}, ".js": {}, ".jse": {}, ".wsf": {},
	".wsh": {}, ".scr": {}, ".pif": {}, ".cpl": {}, ".reg": {}, ".lnk": {},
	".inf": {}, ".hta": {}, ".app": {}, ".command": {}, ".dmg": {}, ".pkg": {},
	".mpkg": {}, ".workflow": {}, ".action": {}, ".sh": {}, ".bash": {},
	".zsh": {}, ".ksh": {}, ".csh": {}, ".run": {}, ".appimage": {},
	".deb": {}, ".rpm": {}, ".jar": {}, ".py": {}, ".rb": {}, ".pl": {}, ".php": {},
}

// ValidateRevealPath checks that raw is a cleanable, existing absolute local path.
func ValidateRevealPath(raw string) error {
	if raw == "" || len(raw) > plugin.MaxOpenValueBytes || !utf8.ValidString(raw) {
		return ErrInvalidTarget
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return ErrInvalidTarget
		}
	}
	if !filepath.IsAbs(raw) {
		return ErrInvalidTarget
	}
	if _, err := os.Stat(filepath.Clean(raw)); err != nil {
		return ErrInvalidTarget
	}
	return nil
}

// ValidateFilePath checks that raw is an existing absolute local regular file
// that is not an executable, script, or installer.
func ValidateFilePath(raw string) error {
	if err := ValidateRevealPath(raw); err != nil {
		return err
	}
	cleaned := filepath.Clean(raw)
	info, err := os.Stat(cleaned)
	if err != nil || !info.Mode().IsRegular() {
		return ErrInvalidTarget
	}
	ext := strings.ToLower(filepath.Ext(cleaned))
	if _, blocked := blockedOpenFileExts[ext]; blocked {
		return ErrInvalidTarget
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0111 != 0 {
		return ErrInvalidTarget
	}
	return nil
}
