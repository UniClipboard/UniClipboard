package cuenative

import (
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

type x11 struct {
	conn         *xgb.Conn
	window       xproto.Window
	gc           xproto.Gcontext
	work         image.Rectangle
	scale        float64
	limit, width int
	mapped       bool
	corner       string
	strip        []byte
}

func openX11(w *surface) display {
	c, err := xgb.NewConn()
	if err != nil {
		return nil
	}
	setup := xproto.Setup(c)
	root := setup.DefaultScreen(c)
	if w.scale == 0 {
		w.scale = 1
		// Xft.dpi is published on the root window in the X resource database.
		prop, err := xproto.GetProperty(c, false, root.Root, xproto.AtomResourceManager, xproto.AtomString, 0, 65536).Reply()
		if err == nil && prop != nil && prop.Format == 8 {
			w.scale = resourceScale(string(prop.Value))
		}
	}
	x := &x11{conn: c, scale: w.scale, limit: int(setup.MaximumRequestLength) - 6}
	if root.RootDepth != 24 || setup.ImageByteOrder != xproto.ImageOrderLSBFirst || shape.Init(c) != nil || !x.create(root) {
		c.Close()
		return nil
	}
	if w.card != nil {
		x.corner = w.card.Position
	}
	x.work = workArea(c, root)
	go x.events(w)
	return x
}

func (x *x11) create(screen *xproto.ScreenInfo) bool {
	c := x.conn
	v, err := shape.QueryVersion(c).Reply()
	if err != nil || v == nil || v.MajorVersion < 1 || v.MajorVersion == 1 && v.MinorVersion < 1 {
		return false
	}
	if x.window, err = xproto.NewWindowId(c); err != nil {
		return false
	}
	if x.gc, err = xproto.NewGcontextId(c); err != nil {
		return false
	}
	const events = xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskPointerMotion | xproto.EventMaskLeaveWindow | xproto.EventMaskEnterWindow | xproto.EventMaskExposure
	if err = xproto.CreateWindowChecked(c, 0, x.window, screen.Root, 0, 0, 1, 1, 0, xproto.WindowClassInputOutput, 0, xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{1, events}).Check(); err != nil {
		return false
	}
	return xproto.CreateGCChecked(c, x.gc, xproto.Drawable(x.window), 0, nil).Check() == nil
}

func workArea(c *xgb.Conn, screen *xproto.ScreenInfo) image.Rectangle {
	work := image.Rect(0, 0, int(screen.WidthInPixels), int(screen.HeightInPixels))
	if randr.Init(c) == nil {
		if reply, err := randr.GetMonitors(c, screen.Root, true).Reply(); err == nil && reply != nil {
			for i, m := range reply.Monitors {
				if i == 0 || m.Primary {
					work = image.Rect(0, 0, int(m.Width), int(m.Height)).Add(image.Pt(int(m.X), int(m.Y)))
				}
			}
		}
	}
	prop := func(name string, offset, n uint32) []byte {
		atom, err := xproto.InternAtom(c, true, uint16(len(name)), name).Reply()
		if err != nil || atom == nil || atom.Atom == 0 {
			return nil
		}
		r, err := xproto.GetProperty(c, false, screen.Root, atom.Atom, xproto.AtomCardinal, offset, n).Reply()
		if err != nil || r == nil || r.Format != 32 || len(r.Value) != int(4*n) {
			return nil
		}
		return r.Value
	}
	desktop := prop("_NET_CURRENT_DESKTOP", 0, 1)
	if desktop == nil {
		return work
	}
	raw := prop("_NET_WORKAREA", 4*xgb.Get32(desktop), 4)
	if raw == nil {
		return work
	}
	origin := image.Pt(int(int32(xgb.Get32(raw))), int(int32(xgb.Get32(raw[4:]))))
	area := image.Rect(0, 0, int(xgb.Get32(raw[8:])), int(xgb.Get32(raw[12:]))).Add(origin)
	if usable := work.Intersect(area); !usable.Empty() {
		return usable
	}
	return work
}

func resourceScale(resources string) float64 {
	for line := range strings.SplitSeq(resources, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(key), "Xft.dpi") {
			dpi, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err == nil && dpi >= 96 && dpi <= 768 {
				return dpi / 96
			}
		}
	}
	return 1
}

func (x *x11) available() int { return int(float64(x.work.Dx()) / x.scale) }

func (x *x11) resize(width, h int) bool {
	posX := x.work.Min.X + (x.work.Dx()-width)/2
	posY := max(x.work.Min.Y, x.work.Max.Y-h-pixels(48, x.scale))
	if x.corner != "" {
		gap := pixels(20, x.scale)
		posX = max(x.work.Min.X, x.work.Max.X-width-gap)
		if x.corner == "left" {
			posX = min(x.work.Max.X-width, x.work.Min.X+gap)
		}
		posY = max(x.work.Min.Y, x.work.Max.Y-h-gap)
	}
	const geometry = xproto.ConfigWindowX | xproto.ConfigWindowY | xproto.ConfigWindowWidth | xproto.ConfigWindowHeight
	xproto.ConfigureWindow(x.conn, x.window, geometry, []uint32{uint32(posX), uint32(posY), uint32(width), uint32(h)})
	rows := make([]xproto.Rectangle, h)
	r := min(float64(h)/2, radius*x.scale)
	for y := range h {
		dy := max(0, r-float64(y)-.5, float64(y)+.5-float64(h)+r)
		left := int(math.Round(r - math.Sqrt(r*r-dy*dy)))
		rows[y] = xproto.Rectangle{X: int16(left), Y: int16(y), Width: uint16(width - 2*left), Height: 1}
	}
	for _, k := range []shape.Kind{shape.SkBounding, shape.SkInput} {
		if shape.RectanglesChecked(x.conn, shape.SoSet, k, xproto.ClipOrderingUnsorted, x.window, 0, 0, rows).Check() != nil {
			return false
		}
	}
	x.width = width
	return true
}

func (x *x11) submit(data []byte, width, h, left int) bool {
	if x.limit < width || x.width != width && !x.resize(width, h) {
		return false
	}
	if !x.mapped {
		xproto.MapWindow(x.conn, x.window)
	}
	// XGB copies the payload into each request. Pack just the countdown
	// strip so a timer tick never copies or sends the unchanged labels.
	if left > 0 {
		row := (width - left) * 4
		if len(x.strip) != row*h {
			x.strip = make([]byte, row*h)
		}
		for y := range h {
			copy(x.strip[y*row:(y+1)*row], data[(y*width+left)*4:])
		}
		data, width = x.strip, width-left
	}
	// A scaled multi-action pill can exceed the X11 request length.
	stride := width * 4
	for y := 0; y < h; {
		end := min(h, y+x.limit/width)
		xproto.PutImage(x.conn, xproto.ImageFormatZPixmap, xproto.Drawable(x.window), x.gc, uint16(width), uint16(end-y), int16(left), int16(y), 0, 24, data[y*stride:end*stride])
		y = end
	}
	if !x.mapped {
		attrs, err := xproto.GetWindowAttributes(x.conn, x.window).Reply()
		if err != nil || attrs == nil || attrs.MapState != xproto.MapStateViewable {
			return false
		}
		x.mapped = true
	}
	return true
}

func (x *x11) events(w *surface) {
	point := func(kind pointerEvent, px, py int16) {
		w.event(kind, float64(px)/x.scale, float64(py)/x.scale)
	}
	for {
		ev, err := x.conn.WaitForEvent()
		if err != nil || ev == nil {
			w.lost()
			return
		}
		switch e := ev.(type) {
		case xproto.MotionNotifyEvent:
			point(move, e.EventX, e.EventY)
		case xproto.EnterNotifyEvent:
			point(move, e.EventX, e.EventY)
		case xproto.LeaveNotifyEvent:
			point(leave, 0, 0)
		case xproto.ButtonPressEvent:
			if e.Detail == 1 {
				point(down, e.EventX, e.EventY)
			}
		case xproto.ButtonReleaseEvent:
			if e.Detail == 1 {
				point(up, e.EventX, e.EventY)
			}
		case xproto.ExposeEvent:
			if e.Count == 0 {
				resident.Post(w.invalidate)
			}
		}
	}
}

func (x *x11) destroy() {
	xproto.FreeGC(x.conn, x.gc)
	xproto.DestroyWindow(x.conn, x.window)
	x.conn.Close()
}
