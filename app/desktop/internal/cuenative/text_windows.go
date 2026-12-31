package cuenative

import (
	"math"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

// COM method slots include IUnknown (and ID2D1Resource for the render target).
type comObject struct{ methods *[58]uintptr }

//go:uintptrescapes
func (o *comObject) call(slot int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(o.methods[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(hr) >= 0
}

func (o *comObject) release() {
	if o != nil {
		o.call(2)
	}
}

var (
	createD2D   = windows.NewLazySystemDLL("d2d1.dll").NewProc("D2D1CreateFactory")
	createWrite = windows.NewLazySystemDLL("dwrite.dll").NewProc("DWriteCreateFactory")
)

type textStyle struct {
	pixels float32
	center bool
}

// Keep only the latest coverage per style while visible. A changing byte
// count must not force another layout of the unchanged transfer title.
type textRun struct {
	format        *comObject
	text          string
	width, height int
	coverage      []byte
}

type textRenderer struct {
	mask                 bitmap
	write, target, brush *comObject
	// CreateTextFormat passes a floating point argument in an FP register on ARM64.
	createFormat func(*comObject, *uint16, uintptr, uint32, uint32, uint32, float32, *uint16, **comObject) int32
	lang         string
	formats      map[textStyle]*textRun
	failed       bool
}

func (r *textRenderer) close() {
	for _, f := range r.formats {
		f.format.release()
	}
	r.brush.release()
	r.target.release()
	r.write.release()
	r.mask.close()
	*r = textRenderer{}
}

func (r *textRenderer) init(size point, scale float64) bool {
	if createD2D.Find() != nil || createWrite.Find() != nil {
		return false
	}
	iid := windows.GUID{Data1: 0x06152247, Data2: 0x6f50, Data3: 0x465a, Data4: [8]byte{0x92, 0x45, 0x11, 0x8b, 0xfd, 0x3b, 0x60, 0x07}}
	var factory *comObject
	hr, _, _ := createD2D.Call(0, uintptr(unsafe.Pointer(&iid)), 0, uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return false
	}
	defer factory.release()
	iid = windows.GUID{Data1: 0xb859ee5a, Data2: 0xd838, Data3: 0x4b5b, Data4: [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
	// Use an isolated factory so the system can release font caches on dismissal.
	hr, _, _ = createWrite.Call(1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&r.write)))
	if int32(hr) < 0 {
		return false
	}
	purego.RegisterFunc(&r.createFormat, r.write.methods[15])
	// ID2D1Factory::CreateDCRenderTarget. Software BGRA8, ignore alpha.
	// At 96 DPI the coordinates below are physical pixels, even on HiDPI.
	props := [7]uint32{1, 87, 3, math.Float32bits(96), math.Float32bits(96)}
	if !factory.call(16, uintptr(unsafe.Pointer(&props)), uintptr(unsafe.Pointer(&r.target))) {
		return false
	}

	// Only the top strip of a tall image card contains labels.
	size.y = min(size.y, int32(math.Ceil(height*scale)))
	rect := [4]int32{0, 0, size.x, size.y}
	if !r.mask.create(size) || !r.target.call(57, r.mask.dc, uintptr(unsafe.Pointer(&rect))) {
		return false
	}
	r.target.call(34, 2) // grayscale antialiasing avoids color fringes on transparent surfaces
	white := [4]float32{1, 1, 1, 1}
	return r.target.call(8, uintptr(unsafe.Pointer(&white)), 0, uintptr(unsafe.Pointer(&r.brush)))
}

func cueFont(lang string) string {
	switch lang {
	case "zh-CN":
		return "Microsoft YaHei UI"
	case "zh-TW", "zh-HK", "zh-Hant":
		return "Microsoft JhengHei UI"
	case "ja":
		return "Yu Gothic UI"
	case "ko":
		return "Malgun Gothic"
	default:
		return "Segoe UI"
	}
}

func (r *textRenderer) format(lang string, style textStyle) *textRun {
	if r.lang != lang || r.formats == nil {
		for _, f := range r.formats {
			f.format.release()
		}
		r.formats = make(map[textStyle]*textRun)
		r.lang = lang
	}
	if f := r.formats[style]; f != nil {
		return f
	}
	family, _ := windows.UTF16PtrFromString(cueFont(lang))
	locale, err := windows.UTF16PtrFromString(lang)
	if err != nil {
		return nil
	}
	var f, sign *comObject
	if r.createFormat(r.write, family, 0, 400, 0, 5, style.pixels, locale, &f) < 0 {
		return nil
	}
	if style.center {
		f.call(3, 2)
	}
	f.call(4, 2)         // center paragraph vertically
	f.call(5, 1)         // no wrapping
	trim := [3]uint32{1} // trim at a character boundary
	if !r.write.call(20, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(&sign))) {
		f.release()
		return nil
	}
	defer sign.release()
	if !f.call(9, uintptr(unsafe.Pointer(&trim)), uintptr(unsafe.Pointer(sign))) {
		f.release()
		return nil
	}
	run := &textRun{format: f}
	r.formats[style] = run
	return run
}

func (g *painter) drawTextMask(text string, x, y, width, size float64, c ink, center bool) bool {
	r, s := &g.p.text, g.p.scale
	if r.failed {
		return false
	}
	if r.target == nil && !r.init(g.p.size, s) {
		r.close()
		r.failed = true
		return false
	}
	f := r.format(g.lang, textStyle{float32(size * s), center})
	if f == nil {
		return false
	}
	left, top := int(math.Round(x*s)), int(math.Round((y-size)*s))
	w, h := int(math.Round((x+width)*s))-left, int(math.Round((y+size)*s))-top
	if w <= 0 || h <= 0 {
		return true
	}
	stride := int(g.p.size.x)
	if w > stride || h > len(r.mask.data)/stride {
		return false
	}
	if f.text != text || f.width != w || f.height != h {
		label, err := windows.UTF16FromString(text)
		if err != nil {
			return false
		}
		if !r.rasterize(label, f.format, w, h) {
			r.close()
			return false
		}
		_, _, _ = flush.Call()
		if cap(f.coverage) < w*h {
			f.coverage = make([]byte, w*h)
		}
		f.coverage = f.coverage[:w*h]
		for row := range h {
			for col, v := range r.mask.data[row*stride : row*stride+w] {
				f.coverage[row*w+col] = byte(v)
			}
		}
		f.text, f.width, f.height = text, w, h
	}
	right := min(stride, left+w)
	if g.right > 0 {
		right = min(right, g.right)
	}
	for row := max(0, top); row < min(int(g.p.size.y), top+h); row++ {
		for col := max(g.left, left); col < right; col++ {
			coverage := uint32(f.coverage[(row-top)*w+col-left])
			i := row*stride + col
			if coverage != 0 && g.p.frame.data[i] != 0 {
				a := (coverage*(uint32(c)&255) + 127) / 255
				g.p.frame.data[i] = over(g.p.frame.data[i], uint32(c)>>8, a)
			}
		}
	}
	return true
}

// Draw white on black so a single channel gives coverage independent of the
// current theme and animation opacity. The UTF-16 buffer includes a final NUL.
func (r *textRenderer) rasterize(label []uint16, f *comObject, w, h int) bool {
	rect := [4]float32{0, 0, float32(w), float32(h)}
	black := [4]float32{0, 0, 0, 1}
	r.target.call(48)                                  // BeginDraw
	r.target.call(47, uintptr(unsafe.Pointer(&black))) // Clear
	// DrawText with D2D1_DRAW_TEXT_OPTIONS_CLIP and natural measuring mode.
	r.target.call(27, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)-1),
		uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(&rect)), uintptr(unsafe.Pointer(r.brush)), 2, 0)
	return r.target.call(49, 0, 0) // EndDraw
}
