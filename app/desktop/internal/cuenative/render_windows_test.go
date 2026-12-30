package cuenative

import (
	"math"
	"runtime"
	"slices"
	"testing"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
)

func testWindow(t testing.TB, scale float64, width int) *surface {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	w := &surface{hot: outside}
	w.size = point{int32(math.Round(float64(width) * scale)), int32(math.Round(height * scale))}
	w.scale = scale
	t.Cleanup(w.dropBitmap)
	if !w.allocate() {
		t.Fatal("allocate")
	}
	w.state.Receive = &model.ReceiveSnapshot{PeerName: "iPhone", ContentKind: "image", Phase: model.ReceivePhaseReceiving, Fraction: .7, BytesReceived: 291226, TotalBytes: 414413}
	w.layout(float64(width), false)
	return w
}

// Exercise the real Windows bitmap path without activating a desktop window.
func TestWindowsCueLabels(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		w := testWindow(t, scale, 358)
		for _, lang := range []string{"zh-CN", "en", "ja", "de", "pt-BR", "ru"} {
			w.state.Language = lang
			clear(w.frame.data)
			w.paint(&painter{p: &w.platform, base: true, lang: lang}, false)
			if w.text.lang != lang || len(w.text.formats) != 3 {
				t.Fatalf("%s at %gx: expected DirectWrite formats for title, percentage and byte count", lang, scale)
			}
			// Verify that every row of text was composited, not just formatted.
			for _, area := range [][4]int{{45, 3, 260, 25}, {289, 4, 312, 24}, {149, 22, 245, 40}} {
				found := false
				for y := int(float64(area[1]) * scale); y < int(float64(area[3])*scale); y++ {
					for x := int(float64(area[0]) * scale); x < int(float64(area[2])*scale); x++ {
						pixel := w.frame.data[y*int(w.size.x)+x]
						if pixel>>24 != 0 && byte(pixel>>16) < 180 {
							found = true
						}
					}
				}
				if !found {
					t.Errorf("%s at %gx: blank label in %v", lang, scale, area)
				}
			}
		}
		w.dropBitmap()
		if w.text.target != nil || w.text.mask.dc != 0 || w.text.formats != nil {
			t.Fatal("text resources retained after dismissal")
		}
	}
}

func TestWindowsActionClip(t *testing.T) {
	w := testWindow(t, 1, 240)
	for _, fallback := range []bool{false, true} {
		w.text.failed = fallback
		for i := range w.frame.data {
			w.frame.data[i] = 0xffffffff
		}
		g := &painter{p: &w.platform, lang: "en"}
		g.clipActions(164)
		const label = "小林の PC 🖥️ — Receiving image"
		if fallback {
			g.label(label, 100, 22, 200, 12.5, 0x000000ff, false)
		} else if !g.drawTextMask(label, 100, 22, 200, 12.5, 0x000000ff, false) {
			t.Fatal("DirectWrite failed to draw the mixed-script label")
		}
		g.endClip()
		painted := false
		for i, pixel := range w.frame.data {
			if pixel == 0xffffffff {
				continue
			}
			if i%240 < 100 || i%240 >= 164 {
				t.Fatalf("text escaped clip (fallback=%t)", fallback)
			}
			painted = true
		}
		if !painted {
			t.Fatalf("blank action (fallback=%t)", fallback)
		}
	}
}

func TestWindowsCueTextReuse(t *testing.T) {
	w := testWindow(t, 1, 358)
	g := &painter{p: &w.platform, lang: "zh-CN"}
	draw := func(text string, width float64, c ink) []uint32 {
		for i := range w.frame.data {
			w.frame.data[i] = 0xffffffff
		}
		g.label(text, 45, 14, width, 12.5, c, false)
		return slices.Clone(w.frame.data)
	}
	const title = "正在接收来自 iPhone 的图片"
	const black = ink(0x000000ff)
	first := draw(title, 230, black)
	if !slices.Equal(first, draw(title, 230, black)) {
		t.Fatal("reusing coverage changed the frame")
	}
	for change, frame := range map[string][]uint32{
		"opacity": draw(title, 230, black.fade(.5)),
		"width":   draw(title, 80, black),
		"device":  draw("正在接收来自 PC 的图片", 230, black),
	} {
		if slices.Equal(first, frame) {
			t.Errorf("stale label after changing %s", change)
		}
	}
	if len(w.text.formats) != 1 {
		t.Fatal("expected a single text run for the title style")
	}
}

func BenchmarkReceiveWindows(b *testing.B) {
	w := testWindow(b, 1, 358)
	w.state.Language = "zh-CN"
	b.ResetTimer()
	for b.Loop() {
		clear(w.frame.data)
		w.paint(&painter{p: &w.platform, base: true, lang: w.state.Language}, false)
	}
}
