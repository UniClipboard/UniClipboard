package quickpanel

import (
	"image"
	"math"
	"sync"

	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

// OpenHoldSurface reuses the reader's X11 connection. An override-redirect window
// with an empty input shape leaves focus and pointer routing to the desktop.
// A circular bounding shape also works without a compositing manager.
func (p *x11Platform) OpenHoldSurface() *HoldSurface {
	if p.holdPixelLimit == nil {
		p.holdPixelLimit = sync.OnceValue(p.initHoldShape)
	}
	x, y, display, ok := holdPosition()
	if !ok {
		return nil
	}
	c := p.conn
	scale := max(1, int(math.Round(display.ScaleFactor)))
	n := HoldRingSize * scale
	if n*n > p.holdPixelLimit() {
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
	edge := uint16(n)
	// Inherit the root window's depth and visual.
	if err := xproto.CreateWindowChecked(c, 0, window, p.root, int16(x*scale), int16(y*scale), edge, edge, 0,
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
	rows := make([]xproto.Rectangle, 0, n)
	radius := float64(n) / 2
	for row := range n {
		dy := float64(row) + 0.5 - radius
		left := int(math.Round(radius - math.Sqrt(radius*radius-dy*dy)))
		rows = append(rows, xproto.Rectangle{X: int16(left), Y: int16(row), Width: uint16(n - 2*left), Height: 1})
	}
	if setShape(shape.SkInput, nil) != nil || setShape(shape.SkBounding, rows) != nil {
		closeWindow()
		return nil
	}
	frame := image.NewRGBA(image.Rect(0, 0, n, n))
	shown := false
	return &HoldSurface{
		Frame: frame,
		Present: func() {
			if !shown {
				xproto.MapWindow(c, window)
				shown = true
			}
			xproto.PutImage(c, xproto.ImageFormatZPixmap, drawable, gc, edge, edge, 0, 0, 0, 24, frame.Pix)
		},
		Close: closeWindow,
	}
}

// Initialize SHAPE only for a display on which the native pixels match the
// shared bitmap. No input shape support means no overlay.
func (p *x11Platform) initHoldShape() int {
	setup := xproto.Setup(p.conn)
	if setup.ImageByteOrder != xproto.ImageOrderLSBFirst || setup.DefaultScreen(p.conn).RootDepth != 24 {
		return 0
	}
	for _, format := range setup.PixmapFormats {
		if format.Depth != 24 || format.BitsPerPixel != 32 {
			continue
		}
		if shape.Init(p.conn) != nil {
			return 0
		}
		v, err := shape.QueryVersion(p.conn).Reply()
		if err != nil || v == nil || v.MajorVersion < 1 || v.MajorVersion == 1 && v.MinorVersion < 1 {
			return 0
		}
		// PutImage uses six 32-bit words followed by one word per pixel.
		return int(setup.MaximumRequestLength) - 6
	}
	return 0
}
