// Package display detects the display server for windows and resident shortcuts.
package display

import (
	"os"
	"strings"
)

// LinuxDesktopID is the installed desktop entry name without the .desktop suffix.
const LinuxDesktopID = "app.uniclipboard.Unic"

// Server identifies the host windowing backend.
type Server string

const (
	Unknown Server = "unknown"
	X11     Server = "x11"
	Wayland Server = "wayland"
	Windows Server = "windows"
	Darwin  Server = "darwin"
)

// Detect inspects the live GTK/GDK backend first when available, then falls back
// to environment metadata cleanly so conflicting session variables never override the actual display.
func Detect(platform string) Server {
	switch platform {
	case "windows":
		return Windows
	case "darwin":
		return Darwin
	case "linux":
		if d := LinuxRuntime(); d != Unknown {
			return d
		}
		return detectLinuxDisplayFromEnv(os.Getenv)
	default:
		return Unknown
	}
}

func detectLinuxDisplayFromEnv(getenv func(string) string) Server {
	if backend := strings.TrimSpace(getenv("GDK_BACKEND")); backend != "" {
		for part := range strings.SplitSeq(backend, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "wayland":
				if getenv("WAYLAND_DISPLAY") != "" {
					return Wayland
				}
			case "x11":
				if getenv("DISPLAY") != "" {
					return X11
				}
			}
		}
	}
	if getenv("WAYLAND_DISPLAY") != "" {
		return Wayland
	}
	if getenv("DISPLAY") != "" {
		return X11
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "wayland") {
		return Wayland
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "x11") {
		return X11
	}
	return Unknown
}
