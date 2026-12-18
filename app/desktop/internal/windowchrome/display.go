// Package windowchrome shares native display detection with the shortcut host.
package windowchrome

import (
	"os"
	"strings"
)

// DisplayServer identifies the host windowing backend.
type DisplayServer string

const (
	DisplayUnknown DisplayServer = "unknown"
	DisplayX11     DisplayServer = "x11"
	DisplayWayland DisplayServer = "wayland"
	DisplayWindows DisplayServer = "windows"
	DisplayDarwin  DisplayServer = "darwin"
)

const defaultCornerRadius = 12

// EdgeFlags identifies which edges of a window are tiled/snapped against a screen or workarea edge.
type EdgeFlags struct {
	Top, Right, Bottom, Left bool
}

// All returns true when all four edges are anchored.
func (e EdgeFlags) All() bool {
	return e.Top && e.Right && e.Bottom && e.Left
}

// Any returns true when any edge is tiled.
func (e EdgeFlags) Any() bool {
	return e.Top || e.Right || e.Bottom || e.Left
}

// DetectDisplay inspects the live GTK/GDK backend first when available, then falls back
// to environment metadata cleanly so conflicting session variables never override the actual display.
func DetectDisplay(platform string) DisplayServer {
	switch platform {
	case "windows":
		return DisplayWindows
	case "darwin":
		return DisplayDarwin
	case "linux":
		if d := detectLinuxDisplayRuntime(); d != DisplayUnknown {
			return d
		}
		return detectLinuxDisplayFromEnv(os.Getenv)
	default:
		return DisplayUnknown
	}
}

func detectLinuxDisplayFromEnv(getenv func(string) string) DisplayServer {
	if backend := strings.TrimSpace(getenv("GDK_BACKEND")); backend != "" {
		for part := range strings.SplitSeq(backend, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "wayland":
				if getenv("WAYLAND_DISPLAY") != "" {
					return DisplayWayland
				}
			case "x11":
				if getenv("DISPLAY") != "" {
					return DisplayX11
				}
			}
		}
	}
	if getenv("WAYLAND_DISPLAY") != "" {
		return DisplayWayland
	}
	if getenv("DISPLAY") != "" {
		return DisplayX11
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "wayland") {
		return DisplayWayland
	}
	if strings.EqualFold(getenv("XDG_SESSION_TYPE"), "x11") {
		return DisplayX11
	}
	return DisplayUnknown
}
