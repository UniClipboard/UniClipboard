package desktopkit

import "github.com/egoist/mygo/ui"

func imageElement(src ui.ImageSource) *ui.ImageElement {
	switch img := src.(type) {
	case *ui.Bitmap:
		return ui.Image(img)
	case *ui.SVG:
		return ui.Image(img)
	default:
		return ui.Image(func() ui.ImageSource { return src })
	}
}
