package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/egoist/mygo/ui"
)

// SelectionMediaTarget identifies a rendered media thumbnail region (such as a
// Quick Panel image-grid tile or list-row leading thumbnail) to track across a
// selection change.
type SelectionMediaTarget struct {
	Role        string  // "previous_selected" | "new_selected"
	Label       string  // human-readable label for violation reporting
	ControlRect ui.Rect // outer control bounds in DIP (used for Highlight)
	SampleRect  ui.Rect // safe interior thumbnail rect in DIP
}

// SelectionMediaFrame pairs a logical frame label with its captured RGBA pixels.
type SelectionMediaFrame struct {
	Name string
	Img  *image.RGBA
}

// SelectionMediaInput configures pixel-level media continuity evaluation across
// a selection transition.
type SelectionMediaInput struct {
	Contract   SelectionMediaInteractionSpec
	Context    EvalContext
	BeforeImg  *image.RGBA
	Frames     []SelectionMediaFrame
	Targets    []SelectionMediaTarget
	SurfaceRGB color.RGBA
}

// EvaluateSelectionMediaContinuity verifies that already-loaded image
// thumbnails (both the previously selected item and the newly selected item)
// never drop to a blank or shimmer placeholder during selection transitions.
func EvaluateSelectionMediaContinuity(in SelectionMediaInput) []Violation {
	var vs []Violation
	if in.BeforeImg == nil {
		return append(vs, Violation{
			SpecID:  "SPEC-STAB-MEDIA-BASELINE",
			Context: in.Context,
			Summary: in.Contract.ID + " missing baseline frame image",
			Hint:    "Capture a settled baseline frame with loaded thumbnails before switching selection.",
		})
	}
	if len(in.Frames) < in.Contract.MinTransitionFrames {
		return append(vs, Violation{
			SpecID:  "SPEC-STAB-MEDIA-FRAMES",
			Context: in.Context,
			Summary: fmt.Sprintf("%s captured %d transition frames, require >= %d", in.Contract.ID, len(in.Frames), in.Contract.MinTransitionFrames),
			Hint:    "Capture in-flight and settled frames after switching selection.",
		})
	}
	vs = append(vs, validateSelectionMediaTargets(in)...)
	if len(vs) > 0 {
		return vs
	}

	scale := in.Context.Scale
	if scale <= 0 {
		scale = 1
	}
	surface := in.SurfaceRGB
	if surface.A == 0 {
		b := in.BeforeImg.Bounds()
		surface = in.BeforeImg.RGBAAt(b.Min.X, b.Min.Y)
	}

	for _, target := range in.Targets {
		pxRect := dipRectToPhysical(target.SampleRect, scale, in.BeforeImg.Bounds())
		if pxRect.Empty() {
			rect := target.ControlRect
			vs = append(vs, Violation{
				SpecID:    "SPEC-STAB-MEDIA-TARGETS",
				Context:   in.Context,
				Summary:   fmt.Sprintf("%s target %s %q has empty sample rect", in.Contract.ID, target.Role, target.Label),
				Highlight: &rect,
			})
			continue
		}
		if in.Contract.RequireNonBlankBaseline {
			if v, ok := checkMediaBaseline(in.Contract, in.Context, target, in.BeforeImg, pxRect, surface); ok {
				vs = append(vs, v)
				continue
			}
		}
		if v, ok := checkMediaFrames(in.Contract, in.Context, target, in.BeforeImg, in.Frames, pxRect); ok {
			vs = append(vs, v)
		}
	}
	return vs
}

func validateSelectionMediaTargets(in SelectionMediaInput) []Violation {
	if !in.Contract.RequirePreviousAndNext {
		return nil
	}
	var hasPrev, hasNext bool
	for _, t := range in.Targets {
		switch t.Role {
		case "previous_selected":
			hasPrev = true
		case "new_selected":
			hasNext = true
		}
	}
	if hasPrev && hasNext {
		return nil
	}
	return []Violation{{
		SpecID:  "SPEC-STAB-MEDIA-TARGETS",
		Context: in.Context,
		Summary: fmt.Sprintf("%s must track both previous_selected (%v) and new_selected (%v)", in.Contract.ID, hasPrev, hasNext),
		Hint:    "Provide SelectionMediaTarget entries for both the previously selected and newly selected image items.",
	}}
}

func checkMediaBaseline(contract SelectionMediaInteractionSpec, ctx EvalContext, target SelectionMediaTarget, before *image.RGBA, pxRect image.Rectangle, surface color.RGBA) (Violation, bool) {
	total := pxRect.Dx() * pxRect.Dy()
	if total <= 0 {
		return Violation{}, false
	}
	distinct := 0
	baselineThresh := max(contract.RGBThreshold, 48)
	for y := pxRect.Min.Y; y < pxRect.Max.Y; y++ {
		for x := pxRect.Min.X; x < pxRect.Max.X; x++ {
			if maxRGBDiff(before.RGBAAt(x, y), surface) > baselineThresh {
				distinct++
			}
		}
	}
	ratio := float64(distinct) / float64(total)
	if ratio >= 0.50 {
		return Violation{}, false
	}
	rect := target.ControlRect
	return Violation{
		SpecID:  "SPEC-STAB-MEDIA-BASELINE",
		Context: ctx,
		Summary: fmt.Sprintf("%s baseline thumbnail for %s %q appears blank or unloaded (distinct_from_surface=%.1f%% < 50.0%%)",
			contract.ID, target.Role, target.Label, ratio*100),
		Details: []string{
			fmt.Sprintf("sample_rect={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.SampleRect.X, target.SampleRect.Y, target.SampleRect.W, target.SampleRect.H),
			fmt.Sprintf("surface_rgb=(%d,%d,%d)", surface.R, surface.G, surface.B),
		},
		Hint:      "Ensure the fixture preloads vivid, non-surface thumbnails before switching selection.",
		Highlight: &rect,
	}, true
}

func checkMediaFrames(contract SelectionMediaInteractionSpec, ctx EvalContext, target SelectionMediaTarget, before *image.RGBA, frames []SelectionMediaFrame, pxRect image.Rectangle) (Violation, bool) {
	total := pxRect.Dx() * pxRect.Dy()
	if total <= 0 {
		return Violation{}, false
	}
	for i, frame := range frames {
		if frame.Img == nil {
			rect := target.ControlRect
			return Violation{
				SpecID:    "SPEC-STAB-MEDIA-FLICKER",
				Context:   ctx,
				Summary:   fmt.Sprintf("%s frame %d (%q) has nil image", contract.ID, i, frame.Name),
				Highlight: &rect,
			}, true
		}
		changed := 0
		maxDiff := 0
		for y := pxRect.Min.Y; y < pxRect.Max.Y; y++ {
			for x := pxRect.Min.X; x < pxRect.Max.X; x++ {
				d := maxRGBDiff(before.RGBAAt(x, y), frame.Img.RGBAAt(x, y))
				if d > maxDiff {
					maxDiff = d
				}
				if d > contract.RGBThreshold {
					changed++
				}
			}
		}
		ratio := float64(changed) / float64(total)
		if ratio > contract.MaxChangedPixelRatio {
			rect := target.ControlRect
			return Violation{
				SpecID:  "SPEC-STAB-MEDIA-FLICKER",
				Context: ctx,
				Summary: fmt.Sprintf("%s thumbnail for %s %q flickered on frame %q (changed=%.1f%% > %.1f%%, maxRGBDiff=%d > %d)",
					contract.ID, target.Role, target.Label, frame.Name, ratio*100, contract.MaxChangedPixelRatio*100, maxDiff, contract.RGBThreshold),
				Details: []string{
					fmt.Sprintf("changed_pixels=%d/%d", changed, total),
					fmt.Sprintf("sample_rect={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.SampleRect.X, target.SampleRect.Y, target.SampleRect.W, target.SampleRect.H),
					fmt.Sprintf("control_rect={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.ControlRect.X, target.ControlRect.Y, target.ControlRect.W, target.ControlRect.H),
				},
				Hint:      "Retain cached thumbnail pixels across selection tier upgrades (thumbnail -> original) and downgrades (original -> thumbnail); never clear entry.picture before replacement pixels are ready.",
				Highlight: &rect,
			}, true
		}
	}
	return Violation{}, false
}

func dipRectToPhysical(r ui.Rect, scale float32, bounds image.Rectangle) image.Rectangle {
	x0 := clampInt(int(math.Ceil(float64(r.X*scale))), bounds.Min.X, bounds.Max.X)
	y0 := clampInt(int(math.Ceil(float64(r.Y*scale))), bounds.Min.Y, bounds.Max.Y)
	x1 := clampInt(int(math.Floor(float64((r.X+r.W)*scale))), bounds.Min.X, bounds.Max.X)
	y1 := clampInt(int(math.Floor(float64((r.Y+r.H)*scale))), bounds.Min.Y, bounds.Max.Y)
	if x1 <= x0 || y1 <= y0 {
		return image.Rectangle{}
	}
	return image.Rect(x0, y0, x1, y1)
}
