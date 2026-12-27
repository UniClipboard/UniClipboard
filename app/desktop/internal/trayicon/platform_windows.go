package trayicon

import (
	"context"
	"image/color"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var smallIcon = windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")

func platformSpec() spec {
	size := 16
	if px, _, _ := smallIcon.Call(49); px > 0 {
		size = int(px)
	} // SM_CXSMICON, as in v1.
	ink := uint8(0x1b)
	if key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		defer func() { _ = key.Close() }()
		if light, _, readErr := key.GetIntegerValue("SystemUsesLightTheme"); readErr == nil && light == 0 {
			ink = 0xff
		}
	}
	return spec{size: size, glyph: size, cat: size, foreground: color.NRGBA{R: ink, G: ink, B: ink, A: 255}, template: true}
}

// The native tray refreshes template contrast on taskbar theme changes.
func watchTheme(context.Context, func()) {}
