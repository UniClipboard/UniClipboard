package desktopkit

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MaterialActive checks transparency preferences on a surface that requested
// a material. Native glass can live on a child view inside a transparent window.
func MaterialActive(c *ui.Context) bool {
	if !c.Vibrancy().Get() && !usesGlass(c) {
		return false
	}
	prefs := c.Preferences()
	return !prefs.ReduceTransparency && !prefs.HighContrast
}

// WindowVibrancy selects the native effect for windows that request a material.
func WindowVibrancy(platform string, glassAvailable bool) mygo.Vibrancy {
	switch platform {
	case "windows":
		return mygo.VibrancyAcrylic
	case "darwin":
		if glassAvailable {
			return mygo.VibrancyGlass
		}
	}
	return mygo.VibrancyNone
}

func usesGlass(c *ui.Context) bool {
	return WindowVibrancy(runtime.GOOS, c.NativeGlassSupported()) == mygo.VibrancyGlass
}

// MaterialInk keeps secondary labels readable over the material.
func (k Kit) MaterialInk() s.Color {
	ink := k.ControlInk()
	if usesGlass(ui.Current()) {
		return k.glassInk(ink)
	}
	return ink
}

const MaterialDividerHeight = 1

// MaterialDivider reserves the same space with or without a native material.
func (k Kit) MaterialDivider(el ui.Element, top bool) ui.Element {
	return k.materialDivider(el, top, k.Color("separator-border"))
}

// MaterialSectionDivider marks the top of a section on a material surface.
func (k Kit) MaterialSectionDivider(el ui.Element) ui.Element {
	return k.materialDivider(el, true, k.materialSectionColor())
}

func (k Kit) materialDivider(el ui.Element, top bool, color s.Color) ui.Element {
	width := s.BorderWidth(0, 0, MaterialDividerHeight, 0)
	if top {
		width = s.BorderWidth(MaterialDividerHeight, 0, 0, 0)
	}
	el = el.Style(width)
	if usesGlass(ui.Current()) {
		// Absolute offsets start inside the reserved border. Fill that space.
		edge := s.Bottom(-MaterialDividerHeight)
		if top {
			edge = s.Top(-MaterialDividerHeight)
		}
		return el.Style(s.BorderColor(s.Transparent)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), edge,
				s.Height(MaterialDividerHeight), k.glassDividerFill(color)).
				AccessHidden(true).PassThrough(true)
		})
	}
	return el.Style(s.BorderColor(k.acrylicDivider(color)))
}

// materialSectionColor keeps section boundaries visible against dark backgrounds.
func (k Kit) materialSectionColor() s.Color {
	if k.Dark {
		return k.Color("border-button-default")
	}
	return k.Color("separator-border")
}

// MaterialMenuSeparator fills a single strip on both materials.
func (k Kit) MaterialMenuSeparator() {
	el := ui.Box().Style(s.Width(s.Fill), s.Height(MaterialDividerHeight))
	color := k.materialSectionColor()
	if usesGlass(ui.Current()) {
		el.Style(k.glassDividerFill(color))
		return
	}
	el.Style(s.Background(k.acrylicDivider(color)))
}
