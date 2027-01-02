package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	AcrylicPanelRadius  = 8
	acrylicRadarOpacity = .52
)

func (k Kit) acrylicFill(bg s.Color) s.Color {
	if k.Dark {
		return bg.Alpha(.8)
	}
	return bg.Mix(k.Color("accent-500"), .05).Alpha(.68)
}

func (k Kit) acrylicDivider(color s.Color) func() s.Color {
	c := ui.Current()
	opacity := float32(.55)
	if k.Dark {
		opacity = .20
	}
	return func() s.Color {
		if MaterialActive(c) {
			return color.Alpha(opacity)
		}
		return color
	}
}

// AcrylicPanelRim is the inner highlight just inside the DWM outline.
func AcrylicPanelRim(dark bool) s.Color {
	if dark {
		return s.RGBA(255, 255, 255, .075)
	}
	return s.RGBA(255, 255, 255, .46)
}
