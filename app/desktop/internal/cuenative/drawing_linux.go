package cuenative

import (
	"image"
	"math"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Keep the Helper independent of GTK. Resolve the distribution's Pango and
// Cairo entry points only on first use. A private font map belongs to the
// surface, so no layouts or font caches are kept by a hidden Cue.
var cairo struct {
	image                                                                                 func(int32, int32, int32) uintptr
	status                                                                                func(uintptr) int32
	create                                                                                func(uintptr) uintptr
	destroy, release, dirty, flush, save, restore, fill, stroke, clip, closePath, newPath func(uintptr)
	data                                                                                  func(uintptr) *byte
	scale, move, line                                                                     func(uintptr, float64, float64)
	source, rectangle                                                                     func(uintptr, float64, float64, float64, float64)
	arc                                                                                   func(uintptr, float64, float64, float64, float64, float64)
	lineWidth                                                                             func(uintptr, float64)
	lineCap, operator                                                                     func(uintptr, int32)
	paint                                                                                 func(uintptr)
	fontMap                                                                               func() uintptr
	fontContext, newLayout                                                                func(uintptr) uintptr
	unref, freeFont                                                                       func(uintptr)
	font                                                                                  func(string) uintptr
	family                                                                                func(uintptr, string)
	language                                                                              func(string) uintptr
	layoutContext                                                                         func(uintptr) uintptr
	setLanguage                                                                           func(uintptr, uintptr)
	contextChanged                                                                        func(uintptr)
	fontSize                                                                              func(uintptr, float64)
	layoutFont, showLayout, updateLayout                                                  func(uintptr, uintptr)
	setText                                                                               func(uintptr, string, int32)
	width, ellipsize, alignment, singleParagraph                                          func(uintptr, int32)
	size                                                                                  func(uintptr, *int32, *int32)
}

var loadDrawing = sync.OnceValue(func() bool {
	lib, err := purego.Dlopen("libpangocairo-1.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return false
	}
	ok := true
	bind := func(fn any, name string) {
		addr, err := purego.Dlsym(lib, name)
		if err != nil {
			ok = false
			return
		}
		purego.RegisterFunc(fn, addr)
	}
	bind(&cairo.image, "cairo_image_surface_create")
	bind(&cairo.data, "cairo_image_surface_get_data")
	bind(&cairo.status, "cairo_surface_status")
	bind(&cairo.create, "cairo_create")
	bind(&cairo.destroy, "cairo_destroy")
	bind(&cairo.release, "cairo_surface_destroy")
	bind(&cairo.dirty, "cairo_surface_mark_dirty")
	bind(&cairo.flush, "cairo_surface_flush")
	bind(&cairo.save, "cairo_save")
	bind(&cairo.restore, "cairo_restore")
	bind(&cairo.fill, "cairo_fill")
	bind(&cairo.stroke, "cairo_stroke")
	bind(&cairo.clip, "cairo_clip")
	bind(&cairo.closePath, "cairo_close_path")
	bind(&cairo.newPath, "cairo_new_path")
	bind(&cairo.move, "cairo_move_to")
	bind(&cairo.line, "cairo_line_to")
	bind(&cairo.scale, "cairo_scale")
	bind(&cairo.source, "cairo_set_source_rgba")
	bind(&cairo.rectangle, "cairo_rectangle")
	bind(&cairo.arc, "cairo_arc")
	bind(&cairo.lineWidth, "cairo_set_line_width")
	bind(&cairo.lineCap, "cairo_set_line_cap")
	bind(&cairo.operator, "cairo_set_operator")
	bind(&cairo.paint, "cairo_paint")
	bind(&cairo.fontMap, "pango_cairo_font_map_new")
	bind(&cairo.fontContext, "pango_font_map_create_context")
	bind(&cairo.newLayout, "pango_layout_new")
	bind(&cairo.unref, "g_object_unref")
	bind(&cairo.font, "pango_font_description_from_string")
	bind(&cairo.family, "pango_font_description_set_family")
	bind(&cairo.language, "pango_language_from_string")
	bind(&cairo.layoutContext, "pango_layout_get_context")
	bind(&cairo.setLanguage, "pango_context_set_language")
	bind(&cairo.contextChanged, "pango_layout_context_changed")
	bind(&cairo.freeFont, "pango_font_description_free")
	bind(&cairo.fontSize, "pango_font_description_set_absolute_size")
	bind(&cairo.layoutFont, "pango_layout_set_font_description")
	bind(&cairo.showLayout, "pango_cairo_show_layout")
	bind(&cairo.updateLayout, "pango_cairo_update_layout")
	bind(&cairo.setText, "pango_layout_set_text")
	bind(&cairo.width, "pango_layout_set_width")
	bind(&cairo.ellipsize, "pango_layout_set_ellipsize")
	bind(&cairo.alignment, "pango_layout_set_alignment")
	bind(&cairo.singleParagraph, "pango_layout_set_single_paragraph_mode")
	bind(&cairo.size, "pango_layout_get_pixel_size")
	return ok
})

type canvas struct {
	context, image, layout, font uintptr
	width, height                int
	scale                        float64
	lang                         string
}

func (g *canvas) create() bool {
	if !loadDrawing() {
		return false
	}
	fonts := cairo.fontMap()
	if fonts == 0 {
		return false
	}
	defer cairo.unref(fonts)
	ctx := cairo.fontContext(fonts)
	if ctx == 0 {
		return false
	}
	defer cairo.unref(ctx)
	g.layout = cairo.newLayout(ctx)
	g.font = cairo.font("Sans Regular")
	if g.layout == 0 || g.font == 0 {
		return false
	}
	cairo.singleParagraph(g.layout, 1)
	cairo.ellipsize(g.layout, 3)
	return true
}

// Keep the generic family last so fontconfig can use the distribution's
// installed fonts when Noto is missing or a device name mixes scripts.
func cueFont(lang string) string {
	switch lang {
	case "zh-CN":
		return "Noto Sans CJK SC,Sans"
	case "zh-TW", "zh-HK", "zh-Hant":
		return "Noto Sans CJK TC,Sans"
	case "ja":
		return "Noto Sans CJK JP,Sans"
	case "ko":
		return "Noto Sans CJK KR,Sans"
	default:
		return "Sans"
	}
}

func (g *canvas) resize(width, h int, scale float64) bool {
	if width == g.width && h == g.height && scale == g.scale {
		return true
	}
	g.dropImage()
	g.image = cairo.image(0, int32(width), int32(h)) // CAIRO_FORMAT_ARGB32
	if g.image == 0 || cairo.status(g.image) != 0 {
		return false
	}
	g.context = cairo.create(g.image)
	if g.context == 0 {
		return false
	}
	g.width, g.height, g.scale = width, h, scale
	cairo.scale(g.context, scale, scale)
	cairo.lineCap(g.context, 1)
	cairo.updateLayout(g.context, g.layout)
	return true
}

func (g *canvas) dropImage() {
	if g.context != 0 {
		cairo.destroy(g.context)
		g.context = 0
	}
	if g.image != 0 {
		cairo.release(g.image)
		g.image = 0
	}
}

func (g *canvas) close() {
	g.dropImage()
	if g.layout != 0 {
		cairo.unref(g.layout)
	}
	if g.font != 0 {
		cairo.freeFont(g.font)
	}
	*g = canvas{}
}

func (g *canvas) draw(w *surface) []byte {
	if lang := w.state.Language; lang != g.lang {
		cairo.family(g.font, cueFont(lang))
		cairo.setLanguage(cairo.layoutContext(g.layout), cairo.language(lang))
		cairo.contextChanged(g.layout)
		g.lang = lang
	}
	ctx := g.context
	cairo.save(ctx)
	if w.countdown {
		cairo.rectangle(ctx, w.width-39, 0, 39, height)
		cairo.clip(ctx)
	}
	cairo.operator(ctx, 0)
	cairo.paint(ctx)
	cairo.operator(ctx, 2)
	g.round(0, 0, w.width, float64(w.frameHeight()), min(radius, float64(w.frameHeight())/2))
	cairo.clip(ctx)
	w.paint(*g, w.countdown)
	cairo.restore(ctx)
	cairo.flush(g.image)
	data := cairo.data(g.image)
	if data == nil {
		return nil
	}
	return unsafe.Slice(data, g.width*g.height*4)
}

func (g canvas) clipActions(right float64) {
	cairo.save(g.context)
	cairo.rectangle(g.context, 0, 0, right, height)
	cairo.clip(g.context)
}
func (g canvas) endClip() { cairo.restore(g.context) }

func (g canvas) round(x, y, width, h, r float64) {
	ctx := g.context
	if r <= 0 {
		cairo.rectangle(ctx, x, y, width, h)
		return
	}
	r = min(r, h/2, width/2)
	cairo.arc(ctx, x+width-r, y+r, r, -math.Pi/2, 0)
	cairo.arc(ctx, x+width-r, y+h-r, r, 0, math.Pi/2)
	cairo.arc(ctx, x+r, y+h-r, r, math.Pi/2, math.Pi)
	cairo.arc(ctx, x+r, y+r, r, math.Pi, 3*math.Pi/2)
	cairo.closePath(ctx)
}

func (g canvas) source(c ink) {
	cairo.source(g.context, float64(c>>24)/255, float64(c>>16&255)/255, float64(c>>8&255)/255, float64(c&255)/255)
}

func (g canvas) box(x, y, width, h, r, stroke float64, c ink) {
	if width <= 0 || h <= 0 {
		return
	}
	g.round(x, y, width, h, r)
	g.source(c)
	if stroke > 0 {
		cairo.lineWidth(g.context, stroke)
		cairo.stroke(g.context)
	} else {
		cairo.fill(g.context)
	}
}

func (g canvas) line(x1, y1, x2, y2 float64, c ink) {
	g.source(c)
	cairo.lineWidth(g.context, 1.35)
	cairo.move(g.context, x1, y1)
	cairo.line(g.context, x2, y2)
	cairo.stroke(g.context)
}

func (g canvas) arc(x, y, r, fraction float64, c ink) {
	if fraction <= 0 {
		return
	}
	g.source(c)
	cairo.lineWidth(g.context, 1.8)
	cairo.arc(g.context, x, y, r, -math.Pi/2, 2*math.Pi*fraction-math.Pi/2)
	cairo.stroke(g.context)
}

func (g canvas) label(text string, x, y, width, size float64, c ink, center bool) {
	if text == "" || width <= 0 {
		return
	}
	cairo.fontSize(g.font, size*1024)
	cairo.layoutFont(g.layout, g.font)
	cairo.width(g.layout, int32(width*1024))
	align := int32(0)
	if center {
		align = 1
	}
	cairo.alignment(g.layout, align)
	cairo.setText(g.layout, text, -1)
	var pixels int32
	cairo.size(g.layout, nil, &pixels)
	g.source(c)
	cairo.move(g.context, x, math.Round((y-float64(pixels)/2)*g.scale)/g.scale)
	cairo.showLayout(g.context, g.layout)
	// Pango leaves the text origin as the current point. A later arc would
	// connect that point to the start of the next icon or rounded border.
	cairo.newPath(g.context)
}

func (g canvas) picture(im *image.RGBA, x, y, w, h float64) {
	cairo.flush(g.image)
	if p := cairo.data(g.image); p != nil {
		drawPicture(unsafe.Slice(p, g.width*g.height*4), g.width*4, g.scale, im, x, y, w, h)
		cairo.dirty(g.image)
	}
}
