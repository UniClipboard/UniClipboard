package cuenative

import (
	"image"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GDI shapes use double-resolution coverage. DirectWrite text uses native pixels.
type bitmap struct {
	dc, handle, previous uintptr
	data                 []uint32
}

var (
	selectObject = gdi.NewProc("SelectObject")
	getStock     = gdi.NewProc("GetStockObject")
	deleteObject = gdi.NewProc("DeleteObject")
	flush        = gdi.NewProc("GdiFlush")
	roundRect    = gdi.NewProc("RoundRect")
	createPen    = gdi.NewProc("CreatePen")
	moveTo       = gdi.NewProc("MoveToEx")
	lineTo       = gdi.NewProc("LineTo")
	arcProc      = gdi.NewProc("Arc")
	createFont   = gdi.NewProc("CreateFontW")
	drawText     = user32.NewProc("DrawTextW")
)

func (b *bitmap) create(size point) bool {
	b.dc, _, _ = gdi.NewProc("CreateCompatibleDC").Call(0)
	if b.dc == 0 {
		return false
	}
	info := [10]uint32{40, uint32(size.x), uint32(-size.y), 1 | 32<<16}
	var bits *uint32
	b.handle, _, _ = gdi.NewProc("CreateDIBSection").Call(b.dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if b.handle == 0 || bits == nil {
		return false
	}
	b.previous, _, _ = selectObject.Call(b.dc, b.handle)
	b.data = unsafe.Slice(bits, int(size.x)*int(size.y))
	return b.previous != 0
}

func (b *bitmap) close() {
	if b.previous != 0 {
		_, _, _ = selectObject.Call(b.dc, b.previous)
	}
	if b.handle != 0 {
		_, _, _ = deleteObject.Call(b.handle)
	}
	if b.dc != 0 {
		_, _, _ = gdi.NewProc("DeleteDC").Call(b.dc)
	}
	*b = bitmap{}
}

type canvas = *painter
type painter struct {
	lang  string
	right int
	left  int
	p     *platform
	base  bool
}

func (g *painter) clipActions(right float64) {
	g.right = int(math.Round(right * g.p.scale))
	_, _, _ = clipRect.Call(g.p.mask.dc, 0, 0, g.px(right), g.px(height))
}
func (g *painter) endClip() {
	g.right = 0
	_, _, _ = selectClip.Call(g.p.mask.dc, 0)
}

func (g *painter) px(dip float64) uintptr {
	return uintptr(int32(math.Round(dip * g.p.scale * 2)))
}

func (g *painter) blend(x, y, width, h float64, c ink) {
	_, _, _ = flush.Call()
	s := g.p.scale
	stride := int(g.p.size.x)
	left := max(g.left, int(x*s)-2)
	right := min(stride, int(math.Ceil((x+width)*s))+2)
	top := max(0, int(y*s)-2)
	bottom := min(int(g.p.size.y), int(math.Ceil((y+h)*s))+2)
	data, mask := g.p.frame.data, g.p.mask.data
	for row := top; row < bottom; row++ {
		for col := left; col < right; col++ {
			i := row*stride + col
			j := 4*row*stride + 2*col
			k := j + 2*stride
			// Four eight-bit coverage samples per output pixel.
			sum := mask[j]&255 + mask[j+1]&255 + mask[k]&255 + mask[k+1]&255
			mask[j], mask[j+1], mask[k], mask[k+1] = 0, 0, 0, 0
			if sum == 0 || (!g.base && data[i] == 0) {
				continue
			}
			a := ((uint32(c)&255)*sum + 510) / 1020
			data[i] = over(data[i], uint32(c)>>8, a)
		}
	}
	g.base = false
}

func over(dst, src, a uint32) uint32 {
	inv := 255 - a
	rb := ((src&0xff00ff)*a + (dst&0xff00ff)*inv + 0x800080)
	rb = (rb + ((rb >> 8) & 0xff00ff)) >> 8 & 0xff00ff
	green := (((src>>8)&255)*a + ((dst>>8)&255)*inv + 127) / 255
	return rb | green<<8 | (a+((dst>>24)*inv+127)/255)<<24
}

func (g *painter) stroke(width float64) func() {
	dc := g.p.mask.dc
	brush, _, _ := getStock.Call(0) // WHITE_BRUSH
	pen, _, _ := getStock.Call(8)   // NULL_PEN
	if width > 0 {
		brush, _, _ = getStock.Call(5) // NULL_BRUSH
		pen, _, _ = createPen.Call(0, max(1, g.px(width)), 0xffffff)
	}
	_, _, _ = selectObject.Call(dc, brush)
	old, _, _ := selectObject.Call(dc, pen)
	return func() {
		_, _, _ = selectObject.Call(dc, old)
		if width > 0 {
			_, _, _ = deleteObject.Call(pen)
		}
	}
}

func (g *painter) box(x, y, width, h, r, stroke float64, c ink) {
	if width <= 0 || h <= 0 {
		return
	}
	restore := g.stroke(stroke)
	_, _, _ = roundRect.Call(g.p.mask.dc, g.px(x), g.px(y), g.px(x+width), g.px(y+h), g.px(2*r), g.px(2*r))
	restore()
	g.blend(x-stroke, y-stroke, width+2*stroke, h+2*stroke, c)
}

func (g *painter) line(x, y, x2, y2 float64, c ink) {
	restore := g.stroke(1.35)
	_, _, _ = moveTo.Call(g.p.mask.dc, g.px(x), g.px(y), 0)
	_, _, _ = lineTo.Call(g.p.mask.dc, g.px(x2), g.px(y2))
	restore()
	g.blend(min(x, x2)-1, min(y, y2)-1, math.Abs(x2-x)+2, math.Abs(y2-y)+2, c)
}

func (g *painter) arc(x, y, r, fraction float64, c ink) {
	if fraction <= 0 {
		return
	}
	if fraction >= .999 {
		g.box(x-r, y-r, r*2, r*2, r, 1.8, c)
		return
	}
	restore := g.stroke(1.8)
	theta := fraction * 2 * math.Pi
	// Use a long direction vector so a small remaining angle never rounds
	// back onto the start and becomes a full circle.
	_, _, _ = arcProc.Call(g.p.mask.dc, g.px(x-r), g.px(y-r), g.px(x+r), g.px(y+r),
		g.px(x), g.px(y-1024), g.px(x+1024*math.Sin(theta)), g.px(y-1024*math.Cos(theta)))
	restore()
	g.blend(x-r-2, y-r-2, r*2+4, r*2+4, c)
}

func (g *painter) label(text string, x, y, width, size float64, c ink, center bool) {
	if width <= 0 || text == "" {
		return
	}
	if g.drawTextMask(text, x, y, width, size, c, center) {
		return
	}
	label, err := windows.UTF16FromString(text)
	if err != nil {
		return
	}
	// Keep labels visible if Direct2D cannot create a target.
	name, _ := windows.UTF16PtrFromString(cueFont(g.lang))
	font, _, _ := createFont.Call(g.px(-size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(name)))
	if font == 0 {
		return
	}
	dc := g.p.mask.dc
	old, _, _ := selectObject.Call(dc, font)
	// DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | DT_NOPREFIX
	flags := uintptr(0x20 | 0x4 | 0x8000 | 0x800)
	if center {
		flags |= 1
	}
	rect := [4]int32{int32(g.px(x)), int32(g.px(y - size)), int32(g.px(x + width)), int32(g.px(y + size))}
	_, _, _ = drawText.Call(dc, uintptr(unsafe.Pointer(&label[0])), ^uintptr(0), uintptr(unsafe.Pointer(&rect)), flags)
	_, _, _ = selectObject.Call(dc, old)
	_, _, _ = deleteObject.Call(font)
	g.blend(x, y-size, width, 2*size, c)
}

func (g *painter) picture(im *image.RGBA, x, y, w, h float64) {
	data := g.p.frame.data
	drawPicture(unsafe.Slice((*byte)(unsafe.Pointer(&data[0])), len(data)*4), int(g.p.size.x)*4, g.p.scale, im, x, y, w, h)
}
