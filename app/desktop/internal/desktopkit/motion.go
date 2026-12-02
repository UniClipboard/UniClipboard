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

// SnappyMorphTransition returns a reusable blur+scale crossfade transition for
// content swapping inside a morphing container. Under reduceMotion it falls
// back to an instant swap with no spatial transform.
func SnappyMorphTransition(reduceMotion bool) ui.ElementTransition {
	if reduceMotion {
		return ui.ElementTransition{}
	}
	return ui.ElementTransition{
		Duration: SnappyFadeDuration,
		Ease:     ui.CubicBezier(.22, 1, .36, 1),
		Enter:    &ui.Motion{Opacity: 0, Scale: .96, Blur: 3},
		Exit:     &ui.Motion{Opacity: 0, Scale: .96, Blur: 3},
	}
}

// SnappyPressScale applies a tactile spring-like press scale to interactive
// buttons while honoring reduceMotion.
func SnappyPressScale(el ui.Element, pressed, reduceMotion bool) {
	scale := float32(1)
	if pressed && !reduceMotion {
		scale = .96
	}
	el.AnimatePose(ui.Pose{Scale: scale}, ui.Animation{
		Duration: 110 * time.Millisecond,
		Ease:     ui.EaseOut,
	})
}

// SnappyErrorShake returns a dampened horizontal offset (in DIPs) triggered
// whenever seq increments. Under reduceMotion it always returns 0.
func SnappyErrorShake(el ui.Element, key string, seq int, reduceMotion bool) float32 {
	last := ui.Local(el, key+".seq", func() int { return seq })
	if reduceMotion {
		*last = seq
		el.Jump(key+".x", 0)
		return 0
	}
	if seq != *last {
		*last = seq
		el.Jump(key+".x", 6)
	}
	return el.AnimateTo(key+".x", 0, ui.Animation{
		Spring: ui.SpringOptions{
			Mass:      0.8,
			Stiffness: 780,
			Damping:   22,
			Precision: 0.1,
		},
	})
}
