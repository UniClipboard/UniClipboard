package desktopkit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// SnappySpring is the shared physical spring used for crisp, responsive size
// and layout morphs (e.g. ActionDock 1D/2D capsule expansion and collapse).
// Using mygo's physical spring preserves momentum across mid-flight target
// changes and automatically jumps to target when Preferences.ReduceMotion is on.
var SnappySpring = ui.Animation{
	Spring: ui.SpringOptions{
		Mass:      0.9,
		Stiffness: 460,
		Damping:   34,
		Precision: 0.25,
	},
}

// SnappyFadeDuration is the standard crossfade duration paired with SnappySpring
// layout morphs.
const SnappyFadeDuration = 200 * time.Millisecond

var (
	snappyFadeEase  = ui.CubicBezier(.22, 1, .36, 1)
	easeDrawerSlide = ui.CubicBezier(.32, .72, 0, 1)
	easeOverlayIn   = ui.CubicBezier(.2, .9, .2, 1)
	easeOverlayOut  = ui.CubicBezier(.4, 0, 1, 1)
	easePopoverOut  = ui.CubicBezier(0, 0, .2, 1)
	easeSegmented   = ui.CubicBezier(.25, .1, .25, 1)
	easeStandard    = ui.CubicBezier(.4, 0, .2, 1)
	easeSearchWidth = ui.CubicBezier(.2, 0, 0, 1)
	snappyPressAnim = ui.Animation{
		Duration: 110 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
	snappyShakeSpring = ui.Animation{
		Spring: ui.SpringOptions{
			Mass:      0.8,
			Stiffness: 780,
			Damping:   22,
			Precision: 0.1,
		},
	}
)

// MorphBox describes a 2D container's animated geometry (width, height, radius).
type MorphBox struct {
	Width  float32
	Height float32
	Radius float32
}

// SnappyMorphBox smoothly animates a container's Width, Height and Radius using
// SnappySpring. On the first frame (when initialized is false) or when
// reduceMotion is true, it jumps directly to target without animating.
func SnappyMorphBox(el ui.Element, keyPrefix string, target MorphBox, reduceMotion bool) MorphBox {
	init := ui.Local(el, keyPrefix+".init", func() bool { return false })
	wKey := keyPrefix + ".w"
	hKey := keyPrefix + ".h"
	rKey := keyPrefix + ".r"
	if !*init || reduceMotion {
		*init = true
		el.Jump(wKey, target.Width)
		el.Jump(hKey, target.Height)
		el.Jump(rKey, target.Radius)
		return target
	}
	return MorphBox{
		Width:  el.AnimateTo(wKey, target.Width, SnappySpring),
		Height: el.AnimateTo(hKey, target.Height, SnappySpring),
		Radius: el.AnimateTo(rKey, target.Radius, SnappySpring),
	}
}

// seedSnappyMorphBox jumps the morph spring channels to from and marks them initialized
// so the next SnappyMorphBox call animates smoothly from that exact geometry.
func seedSnappyMorphBox(el ui.Element, keyPrefix string, from MorphBox) {
	init := ui.Local(el, keyPrefix+".init", func() bool { return false })
	*init = true
	el.Jump(keyPrefix+".w", from.Width)
	el.Jump(keyPrefix+".h", from.Height)
	el.Jump(keyPrefix+".r", from.Radius)
}

// SnappyMorphTransition returns a reusable scale+opacity crossfade transition for
// content swapping inside a morphing container. Under reduceMotion it falls
// back to an instant swap with no spatial transform.
func SnappyMorphTransition(reduceMotion bool) ui.ElementTransition {
	if reduceMotion {
		return ui.ElementTransition{}
	}
	return ui.ElementTransition{
		Duration: SnappyFadeDuration,
		Ease:     snappyFadeEase,
		Enter:    &ui.Motion{Opacity: 0, Scale: .96},
		Exit:     &ui.Motion{Opacity: 0, Scale: .96},
	}
}

// SnappyPressScale applies a tactile spring-like press scale to interactive
// buttons while honoring reduceMotion.
func SnappyPressScale(el ui.Element, pressed, reduceMotion bool) {
	if reduceMotion {
		return
	}
	scale := float32(1)
	if pressed {
		scale = .96
	}
	el.AnimatePose(ui.Pose{Scale: scale}, snappyPressAnim)
}

type errorShakeState struct {
	seq    int
	active bool
}

// SnappyErrorShake returns a dampened horizontal offset (in DIPs) triggered
// whenever seq increments. Under reduceMotion it always returns 0.
func SnappyErrorShake(el ui.Element, key string, seq int, reduceMotion bool) float32 {
	st := ui.Local(el, key+".state", func() errorShakeState { return errorShakeState{seq: seq} })
	if reduceMotion {
		st.seq = seq
		st.active = false
		return 0
	}
	if seq != st.seq {
		st.seq = seq
		st.active = true
		el.Jump(key+".x", 6)
	}
	if !st.active {
		return 0
	}
	x := el.AnimateTo(key+".x", 0, snappyShakeSpring)
	if x == 0 {
		st.active = false
	}
	return x
}
