package designspec

import (
	"fmt"
	"image"

	"github.com/egoist/mygo/ui"
)

// EvaluateLinkSatellite requires a wrapped URL, a clear gutter and both visible tags.
func EvaluateLinkSatellite(ctx EvalContext, img *image.RGBA, find func(string) (ui.Rect, bool), tr TranslateFunc, url string) []Violation {
	vs := evaluateSatelliteGap(ctx, img)
	b, ok := find(url)
	if !ok || b.H < 20 || b.Y+b.H > float32(ctx.Viewport.Height)-40-16 {
		vs = append(vs, Violation{SpecID: "SPEC-QP-SATELLITE-URL", Context: ctx,
			Summary: fmt.Sprintf("Expected a fully visible multi-line URL above the gutter, got %+v", b), Highlight: &b})
	}
	for _, key := range []string{"链接", "文本"} {
		label := "#" + tr(key)
		tag, found := find(label)
		gap := float32(ctx.Viewport.Height) - tag.Y - tag.H
		if !found || tag.H <= 0 || gap < 8 || tag.Y < float32(ctx.Viewport.Height)-40 {
			vs = append(vs, Violation{SpecID: "SPEC-QP-SATELLITE-TAGS", Context: ctx,
				Summary: fmt.Sprintf("Expected %q inside the tag bar with 8 DIP bottom padding, got %+v", label, tag), Highlight: &tag})
		}
	}
	return vs
}

// evaluateSatelliteGap checks the visible gutter above the single-row tag bar.
// The side inset gives the surface color in either theme.
func evaluateSatelliteGap(ctx EvalContext, img *image.RGBA) []Violation {
	scale := int(ctx.Scale)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	bottom := h - 40*scale // window border, divider, 22 DIP chips and two 8 DIP insets
	gap := 0
	for y := bottom - 1; y >= bottom-16*scale; y-- {
		if img.RGBAAt(w/2, y) != img.RGBAAt(8*scale, y) {
			break
		}
		gap++
	}
	if gap >= 16*scale-1 {
		return nil
	}
	return []Violation{{SpecID: "SPEC-PIX-QP-SATELLITE-GAP", Context: ctx, Summary: fmt.Sprintf("Link card clearance above tags is %d px, want %d px (±1 px)", gap, 16*scale), Highlight: &ui.Rect{X: 16, Y: float32(bottom)/ctx.Scale - 16, W: float32(ctx.Viewport.Width) - 32, H: 16}}}
}
