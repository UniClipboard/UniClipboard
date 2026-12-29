package quickpanel

import (
	"image"
	"math"
	"os"
	"strconv"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/app/desktop/internal/passivewindow"
)

// OpenHoldSurface reuses the reader's X11 connection. An override-redirect window
// with an empty input shape leaves focus and pointer routing to the desktop.
// A circular bounding shape also works without a compositing manager.
func (p *x11Platform) OpenHoldSurface() *HoldSurface {
	scale := p.overlayScale()
	n := HoldRingSize * scale
	if n*n > p.holdPixelLimit() {
		return nil
	}
	x, y, ok := p.holdOrigin(scale)
	if !ok {
		return nil
	}
	rows := make([]xproto.Rectangle, 0, n)
	radius := float64(n) / 2
	for row := range n {
		dy := float64(row) + 0.5 - radius
		left := int(math.Round(radius - math.Sqrt(radius*radius-dy*dy)))
		rows = append(rows, xproto.Rectangle{X: int16(left), Y: int16(row), Width: uint16(n - 2*left), Height: 1})
	}
	return (*HoldSurface)(passivewindow.OpenX11(p.conn, p.root, image.Rect(x, y, x+n, y+n), rows))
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
		p.hasMonitors = randr.Init(p.conn) == nil
		for name, atom := range map[string]*xproto.Atom{"_NET_WORKAREA": &p.workArea, "_NET_CURRENT_DESKTOP": &p.currentDesktop} {
			if r, err := xproto.InternAtom(p.conn, true, uint16(len(name)), name).Reply(); err == nil && r != nil {
				*atom = r.Atom
			}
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

// Resolve geometry only at the start of the gesture. X11 coordinates are
// physical pixels. Preserve the monitor origin when converting logical offsets.
func (p *x11Platform) holdOrigin(scale int) (int, int, bool) {
	pt, work, ok := p.pointerWorkArea()
	if !ok {
		return 0, 0, false
	}
	x, y := holdPosition(Point{(pt.X - work.X) / scale, (pt.Y - work.Y) / scale}, Rect{Width: work.Width / scale, Height: work.Height / scale})
	return work.X + x*scale, work.Y + y*scale, true
}

// Intersect the monitor under the pointer with the active desktop's usable
// area. A window manager without EWMH still gets the monitor bounds.
func (p *x11Platform) holdWorkArea(m Rect) Rect {
	if p.currentDesktop == 0 || p.workArea == 0 {
		return m
	}
	index, err := p.property(p.root, p.currentDesktop)
	if err != nil || index > math.MaxUint32/4 {
		return m
	}
	r, err := xproto.GetProperty(p.conn, false, p.root, p.workArea, xproto.AtomCardinal, 4*index, 4).Reply()
	if err != nil || r == nil || r.Format != 32 || len(r.Value) != 16 {
		return m
	}
	x, y := int(int32(xgb.Get32(r.Value))), int(int32(xgb.Get32(r.Value[4:])))
	w, h := int(xgb.Get32(r.Value[8:])), int(xgb.Get32(r.Value[12:]))
	work := image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height).Intersect(image.Rect(x, y, x+w, y+h))
	if work.Empty() {
		return m
	}
	return Rect{work.Min.X, work.Min.Y, work.Dx(), work.Dy()}
}

func (p *x11Platform) overlayScale() int {
	if p.holdPixelLimit == nil {
		p.holdPixelLimit = sync.OnceValue(p.initHoldShape)
	}
	scale, _ := strconv.Atoi(os.Getenv("GDK_SCALE"))
	if scale <= 0 || scale > 8 {
		scale = 1
	}

	return scale
}

func (p *x11Platform) pointerWorkArea() (Point, Rect, bool) {
	reply, err := xproto.QueryPointer(p.conn, p.root).Reply()
	if err != nil || reply == nil || !reply.SameScreen {
		return Point{}, Rect{}, false
	}
	pt := Point{int(reply.RootX), int(reply.RootY)}
	screen := xproto.Setup(p.conn).DefaultScreen(p.conn)
	work := Rect{Width: int(screen.WidthInPixels), Height: int(screen.HeightInPixels)}
	if p.hasMonitors {
		if monitors, e := randr.GetMonitors(p.conn, p.root, true).Reply(); e == nil && monitors != nil {
			for _, mon := range monitors.Monitors {
				r := Rect{int(mon.X), int(mon.Y), int(mon.Width), int(mon.Height)}
				if pt.X >= r.X && pt.X < r.X+r.Width && pt.Y >= r.Y && pt.Y < r.Y+r.Height {
					work = r
					break
				}
			}
		}
	}
	work = p.holdWorkArea(work)

	return pt, work, true
}

func (p *x11Platform) FeedbackBounds(w, h int) (FeedbackBounds, bool) {
	scale := p.overlayScale()
	if w*h*scale*scale > p.holdPixelLimit() {
		return FeedbackBounds{}, false
	}
	pt, work, ok := p.pointerWorkArea()
	if !ok {
		return FeedbackBounds{}, false
	}
	b, ok := feedbackBounds(Point{(pt.X - work.X) / scale, (pt.Y - work.Y) / scale}, Rect{Width: work.Width / scale, Height: work.Height / scale}, w, h)
	b.Rect = Rect{work.X + b.X*scale, work.Y + b.Y*scale, w * scale, h * scale}
	return b, ok
}

func (p *x11Platform) OpenFeedback(b FeedbackBounds) *passivewindow.Surface {
	radius := float64(b.Height) / 2
	if b.Width != b.Height || b.Height != 26*p.overlayScale() {
		radius = min(float64(min(b.Width, b.Height))/2, 9*float64(p.overlayScale()))
	}
	rows := make([]xproto.Rectangle, b.Height)
	for i := range rows {
		dy := max(0., radius-float64(i)-.5, float64(i)+.5-float64(b.Height)+radius)
		pad := int(math.Round(radius - math.Sqrt(radius*radius-dy*dy)))
		rows[i] = xproto.Rectangle{X: int16(pad), Y: int16(i), Width: uint16(b.Width - 2*pad), Height: 1}
	}
	return passivewindow.OpenX11(p.conn, p.root, image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height), rows)
}

// The X11 hold backend uses an opaque, shaped root visual.
func (*x11Platform) StaticFeedback() bool { return true }
