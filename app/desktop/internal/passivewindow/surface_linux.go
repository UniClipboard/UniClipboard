package passivewindow

import (
	"image"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

// OpenX11 borrows a Shape-enabled connection with a 24-bit root visual.
// Caller checks the server request limit. Bounds are physical pixels. Optional bounding rows are window-relative.
func OpenX11(c *xgb.Conn, root xproto.Window, bounds image.Rectangle, rows []xproto.Rectangle) *Surface {
	if bounds.Empty() || bounds.Dx() > 65535 || bounds.Dy() > 65535 {
		return nil
	}
	window, err := xproto.NewWindowId(c)
	if err != nil {
		return nil
	}
	gc, err := xproto.NewGcontextId(c)
	if err != nil {
		return nil
	}
	width, height := uint16(bounds.Dx()), uint16(bounds.Dy())
	// Inherit the root window's depth and visual.
	if err := xproto.CreateWindowChecked(c, 0, window, root, int16(bounds.Min.X), int16(bounds.Min.Y), width, height, 0,
		xproto.WindowClassInputOutput, 0, xproto.CwOverrideRedirect, []uint32{1}).Check(); err != nil {
		return nil
	}
	drawable := xproto.Drawable(window)
	if err := xproto.CreateGCChecked(c, gc, drawable, 0, nil).Check(); err != nil {
		xproto.DestroyWindow(c, window)
		return nil
	}
	closeWindow := func() {
		xproto.FreeGC(c, gc)
		xproto.DestroyWindow(c, window)
	}
	setShape := func(kind shape.Kind, rows []xproto.Rectangle) error {
		return shape.RectanglesChecked(c, shape.SoSet, kind, xproto.ClipOrderingUnsorted, window, 0, 0, rows).Check()
	}
	if setShape(shape.SkInput, nil) != nil || (rows != nil && setShape(shape.SkBounding, rows) != nil) {
		closeWindow()
		return nil
	}
	frame := image.NewRGBA(image.Rectangle{Max: bounds.Size()})
	shown := false
	return &Surface{
		Frame: frame,
		Move: func(x, y int) {
			xproto.ConfigureWindow(c, window, xproto.ConfigWindowX|xproto.ConfigWindowY, []uint32{uint32(x), uint32(y)})
		},
		Present: func() {
			if !shown {
				xproto.MapWindow(c, window)
				shown = true
			}
			xproto.PutImage(c, xproto.ImageFormatZPixmap, drawable, gc, width, height, 0, 0, 0, 24, frame.Pix)
		},
		Close: closeWindow,
	}
}
