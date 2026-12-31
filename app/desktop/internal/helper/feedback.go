package helper

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"time"

	"golang.org/x/image/draw"

	"github.com/uniclipboard/unic/app/desktop/internal/cuenative"
	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/passivewindow"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Native thread owns the surface. A pending callback holds only its generation.
type copyFeedback struct {
	cancel     context.CancelFunc
	card       *cuenative.CopyCard
	display    quickpanel.FeedbackDisplay
	active     *feedbackView
	generation uint64
}

type feedbackView struct {
	window   *passivewindow.Surface
	timer    *time.Timer
	bounds   quickpanel.FeedbackBounds
	start    time.Time
	duration time.Duration
	static   bool
	picture  *image.RGBA
	settled  bool
}

func (f *copyFeedback) close() {
	f.generation++
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	if f.card != nil {
		f.card.Close()
		f.card = nil
	}
	if v := f.active; v != nil {
		f.active = nil
		if v.timer != nil {
			v.timer.Stop()
		}
		if v.window != nil {
			v.window.Close()
		}
	}
}

func (r *trayRuntime) previewCopy(sample desktopmodel.FeedbackSample) error {
	switch sample.Kind {
	case "text", "image", "files":
	default:
		return errors.ErrUnsupported
	}
	var picture *image.RGBA
	if sample.Kind == "image" && sample.Preview {
		picture = samplePicture()
	}
	example := api.CopyFeedback{Kind: sample.Kind, Count: 128}
	if sample.Kind == "files" {
		example.Count = 3
		example.Bytes = 13212058
	}
	if picture != nil {
		example.Width, example.Height = 176, 110
	}
	return r.showCopy(sample.Position, sample.Seconds, picture, example)
}

func (r *trayRuntime) showCopy(position string, seconds int, picture *image.RGBA, content api.CopyFeedback) error {
	f := &r.feedback
	f.close()
	if r.cue.IsSuppressed() || r.cue.Status().Visible || r.ctx.Err() != nil {
		return errors.ErrUnsupported
	}
	switch position {
	case "", "cursor":
		position = "cursor"
	case "left", "right":
	default:
		return errors.ErrUnsupported
	}
	switch seconds {
	case 2, 4, 8:
	default:
		seconds = 2
	}
	duration := time.Duration(seconds) * time.Second
	if picture == nil && position == "cursor" {
		duration = 850 * time.Millisecond
	}
	if position != "cursor" || f.display == nil {
		compact := position == "cursor"
		if compact {
			position = "right"
		}
		desktop := r.settings.Current().Desktop
		lang := i18n.ResolveLanguage(desktop.Language, resident.PreferredLanguages())
		card := &cuenative.CopyCard{Compact: compact, Position: position, Duration: duration, Image: picture, Mode: desktop.ColorMode, Language: lang}
		card.Title, card.Detail = copyLabels(lang, content)
		card.Dismiss = func() {
			if f.card == card {
				f.close()
			}
		}
		f.card = card
		if !card.Open() {
			f.close()
			return errors.ErrUnsupported
		}
		return nil
	}
	f.active = &feedbackView{start: time.Now(), duration: duration, picture: picture, static: f.display.StaticFeedback()}
	r.drawCopy(f.generation)
	if f.active == nil {
		return errors.ErrUnsupported
	}
	return nil
}

func (r *trayRuntime) drawCopy(generation uint64) {
	f := &r.feedback
	v := f.active
	if v == nil || generation != f.generation {
		return
	}
	elapsed := time.Since(v.start)
	if elapsed >= v.duration || r.ctx.Err() != nil || r.cue.IsSuppressed() || r.cue.Status().Visible {
		f.close()
		return
	}
	size := v.windowSize()
	b, ok := f.display.FeedbackBounds(size.X, size.Y)
	if !ok {
		f.close()
		return
	}
	if v.window == nil || b.Width != v.bounds.Width || b.Height != v.bounds.Height || b.Scale != v.bounds.Scale {
		if v.window != nil {
			v.window.Close()
		}
		v.window = f.display.OpenFeedback(b)
		if v.window == nil {
			f.close()
			return
		}
		v.settled = false
	} else if b.X != v.bounds.X || b.Y != v.bounds.Y {
		v.window.Move(b.X, b.Y)
	}
	v.bounds = b
	ms := float64(elapsed) / float64(time.Millisecond)
	remaining := float64(v.duration-elapsed) / float64(time.Millisecond)
	settled := ms >= 270 && remaining > 240
	if v.static {
		settled = true
		ms = 300
		remaining = 300
	}
	if !v.settled || !settled {
		v.paint(ms, remaining)
		v.window.Present()
	}
	v.settled = settled
	delay := time.Second / 60
	if settled {
		delay = 33 * time.Millisecond
	}
	if v.timer == nil {
		v.timer = time.AfterFunc(delay, func() { resident.Post(func() { r.drawCopy(generation) }) })
	} else {
		v.timer.Reset(delay)
	}
}

// The example uses local pixels so testing never touches the general pasteboard.
func samplePicture() *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, 176, 110))
	for y := range 110 {
		for x := range 176 {
			c := color.RGBA{uint8(72 + y), uint8(145 + y), 241, 255}
			if (x-125)*(x-125)+(y-30)*(y-30) < 196 {
				c = color.RGBA{255, 228, 154, 255}
			}
			if y > 28+int(math.Abs(float64(x-52))*.6) {
				c = color.RGBA{46, 100, 157, 255}
			}
			if y > 52+int(math.Abs(float64(x-139))*.38) {
				c = color.RGBA{29, 130, 132, 255}
			}
			if y > 82 {
				c = color.RGBA{55, 165, uint8(220 - y/5), 255}
			}
			im.SetRGBA(x, y, c)
		}
	}
	return im
}

// X11's opaque visual uses only the border. Transparent windows also
// reserve room for the shadow, badge and 4% entrance overshoot.
func thumbnailInset() int {
	if runtime.GOOS == "linux" {
		return 2
	}
	return 8
}

func (v *feedbackView) windowSize() image.Point {
	if v.picture == nil {
		return image.Pt(26, 26)
	}
	size := cueview.ThumbnailSize(v.picture.Bounds().Size())
	pad := 2 * thumbnailInset()
	return image.Pt(max(18, size.X)+pad, max(18, size.Y)+pad)
}

// Paint into the owned native frame without keeping any resized copies.
func (v *feedbackView) paint(ms, remaining float64) {
	frame := v.window.Frame
	clear(frame.Pix)
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	size := v.windowSize()
	sx, sy := float64(w)/float64(size.X), float64(h)/float64(size.Y)
	scale, opacity := 1., min(1., remaining/240)
	if ms < 150 {
		t := ms / 150
		scale = .32 + .72*(1-(1-t)*(1-t))
		opacity *= min(1., t*2)
	} else if ms < 240 {
		scale = 1 + .04*(240-ms)/90
	}
	cx, cy := float64(w)/2, float64(h)/2
	radius := 11 * sx * scale * min(1., .85+.15*opacity)
	if v.picture != nil {
		content := cueview.ThumbnailSize(v.picture.Bounds().Size())
		// Keep the corner facing the pointer fixed, even on a flipped display.
		dx, dy := 1., 1.
		if v.bounds.Left {
			dx = -1
		}
		if v.bounds.Above {
			dy = -1
		}
		cx += dx * (scale - 1) * sx * float64(content.X) / 2
		cy += dy * (scale - 1) * sy * float64(content.Y) / 2
		a, b := float64(content.X)*sx*scale/2, float64(content.Y)*sy*scale/2
		rect := image.Rect(int(math.Round(cx-a)), int(math.Round(cy-b)), int(math.Round(cx+a)), int(math.Round(cy+b)))
		if !rect.Empty() {
			draw.ApproxBiLinear.Scale(frame, rect, v.picture, v.picture.Bounds(), draw.Src, nil)
		}
		paintFrame(frame, rect, sx*scale)
		radius = 7 * sx * scale
		offset := 3. * sx * scale
		if runtime.GOOS == "linux" {
			offset = radius
		}
		cx += max(0., a-offset)
		cy += max(0., b-offset)
	}
	stroke := min(1., max(0., (ms-80)/190))
	paintBadge(frame, cx, cy, radius, sx*scale, stroke, opacity)
}

// Composite the check mark and apply the platform pixel order in one pass.
func paintBadge(frame *image.RGBA, cx, cy, radius, unit, stroke, opacity float64) {
	w, h := frame.Rect.Dx(), frame.Rect.Dy()
	for y := range h {
		for x := range w {
			c := frame.RGBAAt(x, y)
			u, q := (float64(x)+.5-cx)/radius, (float64(y)+.5-cy)/radius
			dist := math.Sqrt(u*u+q*q)*radius - radius
			if dist < 1.5*unit+.5 {
				c = blendPixel(c, color.RGBA{255, 255, 255, 255}, 1.5*unit+.5-dist)
				if dist < .5 {
					green := color.RGBA{22, 171, 111, 255}
					if mark(u, q, stroke) {
						green = color.RGBA{255, 255, 255, 255}
					}
					c = blendPixel(c, green, .5-dist)
				}
			}
			if runtime.GOOS == "linux" && c.A < 255 {
				c = color.RGBA{c.R + 255 - c.A, c.G + 255 - c.A, c.B + 255 - c.A, 255}
			}
			if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
				c.R, c.B = c.B, c.R
			}
			i := y*frame.Stride + x*4
			dst := frame.Pix[i : i+4]
			dst[0], dst[1], dst[2], dst[3] = byte(float64(c.R)*opacity), byte(float64(c.G)*opacity), byte(float64(c.B)*opacity), byte(float64(c.A)*opacity)
		}
	}
}

func blendPixel(bg, fg color.RGBA, coverage float64) color.RGBA {
	if coverage >= 1 {
		return fg
	}
	if coverage <= 0 {
		return bg
	}
	mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-coverage) + float64(b)*coverage + .5) }
	return color.RGBA{mix(bg.R, fg.R), mix(bg.G, fg.G), mix(bg.B, fg.B), mix(bg.A, fg.A)}
}

func paintFrame(frame *image.RGBA, rect image.Rectangle, unit float64) {
	hw, hh := float64(rect.Dx())/2, float64(rect.Dy())/2
	r := min(7*unit, hw, hh)
	border := 1.5 * unit
	white := color.RGBA{255, 255, 255, 255}
	for y := range frame.Rect.Dy() {
		dy := max(0., math.Abs(float64(y-rect.Min.Y)+.5-hh)-hh+r)
		for x := range frame.Rect.Dx() {
			dx := max(0., math.Abs(float64(x-rect.Min.X)+.5-hw)-hw+r)
			if dx == 0 && dy == 0 {
				continue
			}
			dist := math.Sqrt(dx*dx+dy*dy) - r
			if dist <= -.5 {
				continue
			}
			shadow := max(0., 1-(dist-border)/(5*unit))
			c := color.RGBA{A: byte(48 * shadow * shadow)}
			c = blendPixel(c, white, border+.5-dist)
			frame.SetRGBA(x, y, blendPixel(c, frame.RGBAAt(x, y), .5-dist))
		}
	}
}

func mark(x, y, t float64) bool {
	segment := func(ax, ay, dx, dy, progress float64) bool {
		u, v := x-ax, y-ay
		n := min(1., progress, max(0., (u*dx+v*dy)/(dx*dx+dy*dy)))
		u -= dx * n
		v -= dy * n
		return u*u+v*v < .012
	}
	return t > 0 && (segment(-.48, 0, .33, .34, t/.33) || t > .33 && segment(-.15, .34, .66, -.71, (t-.33)/.67))
}

func copyLabels(language string, c api.CopyFeedback) (string, string) {
	tr := func(s string) string { return i18n.Translate(language, s) }
	var title, detail string
	switch c.Kind {
	case "text":
		title = tr("文本已复制")
		if c.Count > 0 {
			detail = fmt.Sprintf(tr("%d 个字符"), c.Count)
		}
	case "files":
		title = tr("文件已复制")
		detail = fmt.Sprintf(tr("%d 个文件"), c.Count)
		if c.Bytes >= 0 {
			detail += fmt.Sprintf(" · %.1f MiB", float64(c.Bytes)/(1<<20))
		}
	case "image":
		title = tr("图片已复制")
		if c.Width > 0 {
			detail = fmt.Sprintf("%d × %d", c.Width, c.Height)
		}
	}
	return title, detail
}

// Only the current native generation may publish. Replacing or suppressing a
// preview cancels the request and prevents a late reply reopening the surface.
func (r *trayRuntime) requestFeedback(id string) {
	f := &r.feedback
	f.close()
	cfg := r.settings.Current().Desktop.CopyFeedback
	if id == "" || !cfg.Enabled || r.ctx.Err() != nil || r.cue.IsSuppressed() || r.cue.Status().Visible {
		return
	}
	generation := f.generation
	ctx, cancel := context.WithTimeout(r.ctx, 1800*time.Millisecond)
	f.cancel = cancel
	go func() {
		defer cancel()
		item, err := r.client().CopyFeedback(ctx, id)
		if err != nil || ctx.Err() != nil || !cfg.Allows(item.Kind) {
			resident.Post(func() {
				if generation == f.generation {
					f.close()
				}
			})
			return
		}
		var preview *image.RGBA
		w, h := item.PreviewWidth, item.PreviewHeight
		if cfg.Preview && item.Kind == "image" && w > 0 && w <= 512 && h > 0 && h <= 512 && len(item.Pixels) == w*h*4 {
			preview = &image.RGBA{Pix: item.Pixels, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
		}
		item.Pixels = nil
		resident.Post(func() {
			if generation == f.generation && r.settings.Current().Desktop.CopyFeedback == cfg {
				_ = r.showCopy(cfg.Position, cfg.Seconds(), preview, item)
			}
		})
	}()
}
