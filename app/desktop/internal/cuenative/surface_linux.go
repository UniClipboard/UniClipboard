package cuenative

import (
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

// The connection and its event reader live only while the pill is visible.
type display interface {
	available() int // logical width
	submit(data []byte, width, height, left int) bool
	destroy()
}

type platform struct {
	display display
	drawing canvas
	scale   float64
}

func parseScale(value string) float64 {
	scale, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || !(scale >= 1 && scale <= 8) {
		return 0
	}
	return scale
}

func pixels(dip, scale float64) int { return int(math.Round(dip * scale)) }

func (w *surface) present(width float64, mode string) bool {
	if w.display == nil {
		w.scale = parseScale(os.Getenv("GDK_SCALE"))
		if d := os.Getenv("DISPLAY"); (w.card == nil || os.Getenv("WAYLAND_DISPLAY") == "") && (strings.HasPrefix(d, ":") || strings.HasPrefix(d, "unix:")) {
			w.display = openX11(w)
		}
		if w.display == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
			w.display = openLayer(w)
		}
		if w.display == nil || !w.drawing.create() {
			return false
		}
	}
	width = min(width, float64(w.display.available()))
	if width < 180 && (w.card == nil || !w.card.Compact) {
		return false
	}
	dark := mode == "dark" || mode != "light" && strings.Contains(strings.ToLower(os.Getenv("GTK_THEME")), "dark")
	w.layout(width, dark)
	if _, opaque := w.display.(*x11); opaque {
		w.colors.CueBg |= 255
	}
	return w.renderAtScale()
}

func (w *surface) renderAtScale() bool {
	if !w.drawing.resize(pixels(w.width, w.scale), pixels(float64(w.frameHeight()), w.scale), w.scale) {
		return false
	}
	return w.redraw()
}

func (w *surface) redraw() bool {
	buf := w.drawing.draw(w)
	left := 0
	if w.countdown {
		left = max(0, int(math.Floor((w.width-39)*w.scale)))
	}
	return len(buf) != 0 && w.display.submit(buf, w.drawing.width, w.drawing.height, left)
}

func (w *surface) invalidateProgress() {
	w.countdown = true
	if !w.closed && !w.redraw() {
		w.input.Lost()
	}
}

func (w *surface) invalidate() {
	w.countdown = false
	if !w.closed && !w.redraw() {
		w.input.Lost()
	}
}

func (w *surface) close() {
	if w.display != nil {
		w.display.destroy()
		w.display = nil
	}
	w.drawing.close()
}

func (w *surface) lost() {
	resident.Post(func() {
		if !w.closed {
			w.input.Lost()
		}
	})
}

func (w *surface) event(kind pointerEvent, x, y float64) {
	resident.Post(func() { w.pointer(kind, x, y) })
}
