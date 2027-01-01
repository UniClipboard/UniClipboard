package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const GlassRadarRadius = 26

func (k Kit) glassFill() s.Color {
	bg := k.Color("background-primary-default")
	if k.Dark {
		return bg.Alpha(.6)
	}
	return bg.Alpha(.4)
}

// Keep timestamps and shortcuts readable over dark backdrops.
func (k Kit) glassInk(ink s.Color) s.Color {
	if k.Dark {
		return ink
	}
	return ink.MixOklab(k.Color("text-primary"), .45)
}

func (k Kit) glassDividerFill(color s.Color) s.Attr {
	c := ui.Current()
	ink := k.Color("text-primary").Alpha(.14)
	transparent := ink.Alpha(0)
	fade := ui.GradientFill(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: transparent, At: 0}, {Color: ink, At: .35},
		{Color: ink, At: .65}, {Color: transparent, At: 1},
	}})
	return s.Dynamic(func() s.Attr {
		if MaterialActive(c) {
			return fade
		}
		return s.Background(color)
	})
}
