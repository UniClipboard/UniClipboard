package cuenative

import (
	"fmt"
	"testing"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
)

func TestLinuxCueScale(t *testing.T) {
	for _, tc := range []struct{ dpi, width, height int }{
		{96, 358, 44}, {120, 448, 55}, {144, 537, 66}, {168, 627, 77}, {192, 716, 88},
	} {
		scale := resourceScale(fmt.Sprintf("Xcursor.size: 24\nXft.dpi:\t%d\n", tc.dpi))
		if pixels(358, scale) != tc.width || pixels(44, scale) != tc.height || parseScale(fmt.Sprint(scale)) != scale {
			t.Errorf("unexpected scale %v for %d dpi", scale, tc.dpi)
		}
	}
	for _, invalid := range []string{"", "NaN", "Inf", "0", "-1", "9", "1,5"} {
		if parseScale(invalid) != 0 {
			t.Errorf("accepted %q", invalid)
		}
	}
	if resourceScale("Xft.dpi: NaN") != 1 {
		t.Fatal("missing safe DPI fallback")
	}
}

func TestWaylandLatePreferredScale(t *testing.T) {
	w := &surface{countdown: true}
	w.scale = 1.25
	old := &layer{owner: w}
	w.display = &layer{owner: w}
	old.applyScale(2)
	w.display = old
	old.applyScale(0)
	old.applyScale(1.25)
	w.closed = true
	old.applyScale(1.5)
	if w.scale != 1.25 || !w.countdown {
		t.Fatal("stale scale changed a replaced or closed cue")
	}
}

func TestLinuxCueRendering(t *testing.T) {
	w := &surface{hot: outside}
	if !w.drawing.create() {
		t.Skip("Pango/Cairo unavailable")
	}
	defer w.drawing.close()
	w.state.Receive = &model.ReceiveSnapshot{ContentKind: "image", PeerName: "小林の PC", Phase: model.ReceivePhaseReceiving, Fraction: .7}
	for _, scale := range []float64{1, 1.25, 1.5, 1.75, 2} {
		for _, width := range []int{240, 358} {
			w.layout(float64(width), false)
			g := &w.drawing
			if !g.resize(pixels(w.width, scale), pixels(height, scale), scale) {
				t.Fatal("resize")
			}
			for _, lang := range []string{"zh-CN", "ja", "en", "de", "pt-BR", "ru"} {
				w.state.Language = lang
				data := g.draw(w)
				if len(data) != g.width*g.height*4 || g.lang != lang {
					t.Fatalf("missing %s frame at %gx", lang, scale)
				}
				visible := false
				for y := pixels(4, scale); y < pixels(24, scale); y++ {
					for x := pixels(45, scale); x < pixels(130, scale); x++ {
						if data[(y*g.width+x)*4+2] < 160 {
							visible = true
						}
					}
				}
				if !visible {
					t.Errorf("missing %s title at %gx", lang, scale)
				}
			}
		}
	}
}
